// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Retry HTTP requests after transient failures.

package roundtrippers

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

// Retry retries a request on HTTP 429 or 5xx.
//
// It returns the last response with its headers and body intact, without sleeping, when the policy declines the
// delay or when the request context would expire before the next attempt. The caller can then use
// [ParseRetryAfter] to schedule a later request.
type Retry struct {
	Transport http.RoundTripper
	// Policy determines if an HTTP request should be retried and after how much time.
	//
	// If unset, defaults to DefaultRetryPolicy.
	Policy RetryPolicy
	// TimeAfter can be hooked for unit tests to disable sleeping. It defaults to [time.After].
	TimeAfter func(d time.Duration) <-chan time.Time
}

// RoundTrip implements [http.RoundTripper].
func (r *Retry) RoundTrip(req *http.Request) (*http.Response, error) {
	policy := r.Policy
	if policy == nil {
		policy = &DefaultRetryPolicy
	}
	start := time.Now()
	var err error
	if req, err = cloneRequestWithBody(req); err != nil {
		return nil, err
	}
	resp, err := r.Transport.RoundTrip(req)
	ctx := req.Context()
	timeAfter := r.TimeAfter
	if timeAfter == nil {
		timeAfter = time.After
	}
	for try := 0; policy.ShouldRetry(ctx, start, try, err, resp); try++ {
		sleep, ok := policy.Backoff(start, try, resp)
		if !ok {
			return resp, err
		}
		// Return now when the context would expire during the sleep.
		if deadline, ok := ctx.Deadline(); ok && sleep >= time.Until(deadline) {
			return resp, err
		}
		// When retrying, close the connect to increases the odds of the retry succeeding.
		r.CloseIdleConnections()
		select {
		case <-ctx.Done():
			// Return the previous try response untouched.
			return resp, err
		case <-timeAfter(sleep):
		}
		if resp != nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		if req.GetBody != nil {
			if req.Body, err = req.GetBody(); err != nil {
				return nil, err
			}
		}
		resp, err = r.Transport.RoundTrip(req)
	}
	return resp, err
}

// Unwrap implements Unwrapper.
func (r *Retry) Unwrap() http.RoundTripper {
	return r.Transport
}

// CloseIdleConnections implements the interface used by [http.Client.CloseIdleConnections].
func (r *Retry) CloseIdleConnections() {
	closeIdleConnections(r.Transport)
}

// RetryPolicy determines when Retry should retry an HTTP request.
type RetryPolicy interface {
	// ShouldRetry reports whether the outcome of the attempt is worth retrying.
	ShouldRetry(ctx context.Context, start time.Time, try int, err error, resp *http.Response) bool
	// Backoff returns the delay before the next attempt, or false to give up because the delay is too long. It
	// is responsible for honoring the Retry-After header; see [ParseRetryAfter]. resp is nil when the attempt
	// failed without a response.
	Backoff(start time.Time, try int, resp *http.Response) (time.Duration, bool)
}

// ExponentialBackoff uses exponential backoff, unless the server specifies a delay with Retry-After.
type ExponentialBackoff struct {
	// MaxTryCount is the maximum number of retries after the first attempt.
	MaxTryCount int
	// MaxDuration is the maximum time from the start of the first attempt to the start of the last one,
	// including the delays requested by the server.
	MaxDuration time.Duration
	// Exp is the base of the exponential delay, in seconds. Retry number n, starting at 0, waits Exp^n seconds.
	Exp float64
	// Jitter is the fraction of the exponential delay, between 0 and 1, that is randomized so that clients that
	// failed together do not retry together. It only shortens the delay. It does not apply to Retry-After.
	Jitter float64
}

// DefaultRetryPolicy is a reasonable default policy.
var DefaultRetryPolicy = ExponentialBackoff{
	MaxTryCount: 3,
	MaxDuration: 10 * time.Second, // 2^0 + 2^1 + 2^2 == 7
	Exp:         2,
	Jitter:      0.25,
}

// ShouldRetry reports whether the context, error, response, and retry limits allow another attempt.
func (e *ExponentialBackoff) ShouldRetry(ctx context.Context, start time.Time, try int, err error, resp *http.Response) bool {
	if try >= e.MaxTryCount || time.Since(start) > e.MaxDuration || ctx.Err() != nil || isNotRetriableError(err) {
		return false
	}
	if resp == nil {
		// Seems to happen often with Google frontend.
		if err != nil && http2StreamError.MatchString(err.Error()) {
			return true
		}
		return false
	}
	code := resp.StatusCode
	return code == http.StatusTooManyRequests || // 429
		code == http.StatusBadGateway || // 502
		code == http.StatusServiceUnavailable || // 503
		code == http.StatusGatewayTimeout || // 504
		code == 524 || // Cloudflare non-standard code. See https://http.dev/524
		code == 529 // Qualys non-standard code. See https://http.dev/529
}

// Backoff returns the delay requested by the server with Retry-After, or the exponential delay for the attempt
// when there is none or it is zero. It returns false when the delay would exceed MaxDuration.
func (e *ExponentialBackoff) Backoff(start time.Time, try int, resp *http.Response) (time.Duration, bool) {
	var d time.Duration
	if resp != nil {
		d, _ = ParseRetryAfter(resp.Header)
	}
	if d == 0 {
		s := math.Pow(e.Exp, float64(try)) * (1 - e.Jitter*rand.Float64()) //nolint:gosec // Not a secret.
		// Saturate instead of overflowing into a negative delay.
		d = time.Duration(min(s, float64(math.MaxInt64/time.Second)) * float64(time.Second))
	}
	return d, d <= e.MaxDuration-time.Since(start)
}

// ParseRetryAfter returns the delay in the Retry-After header, which is either a number of seconds or an HTTP
// date. A date in the past is a delay of zero. It returns false when the header is missing or invalid.
//
// See https://www.rfc-editor.org/rfc/rfc9110.html#name-retry-after
func ParseRetryAfter(h http.Header) (time.Duration, bool) {
	v := h.Get("Retry-After")
	if s, err := strconv.ParseUint(v, 10, 64); err == nil {
		// Saturate so that a huge value does not overflow into a short or negative delay.
		return time.Duration(min(s, uint64(math.MaxInt64/time.Second))) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(time.Until(t), 0), true
	}
	return 0, false
}

//

// List of regexes used to match errors returned by net/http. These are not typed specifically so we resort to
// matching on the error string. This is not ideal.
var (
	// redirectsErrorRe matches the error returned by net/http when the configured number of redirects is
	// exhausted.
	redirectsErrorRe = regexp.MustCompile(`stopped after \d+ redirects\z`)
	// schemeErrorRe matches the error returned by net/http when the scheme specified in the URL is invalid.
	schemeErrorRe = regexp.MustCompile(`unsupported protocol scheme`)
	// invalidHeaderErrorRe matches the error returned by net/http when a request header or value is invalid.
	invalidHeaderErrorRe = regexp.MustCompile(`invalid header`)
	// notTrustedErrorRe matches the error returned by net/http when the TLS certificate is not trusted.
	notTrustedErrorRe = regexp.MustCompile(`certificate is not trusted`)
	// http2StreamError matches the error returned by net/http when a HTTP/2 stream is closed.
	http2StreamError = regexp.MustCompile(`stream error: stream ID \d+; INTERNAL_ERROR; received from peer`)
)

// isNotRetriableError catch untyped errors that must not be retried.
func isNotRetriableError(err error) bool {
	if v, ok := errors.AsType[*url.Error](err); ok {
		if _, ok := errors.AsType[*tls.CertificateVerificationError](v.Err); ok {
			return true
		}
		if s := v.Error(); redirectsErrorRe.MatchString(s) || schemeErrorRe.MatchString(s) || invalidHeaderErrorRe.MatchString(s) || notTrustedErrorRe.MatchString(s) {
			return true
		}
	}
	return false
}
