// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Retry HTTP requests after transient failures.

package roundtrippers

import (
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

// Retry retries a request after a transient failure: HTTP 429, most 5xx, or a lost connection. See
// [ExponentialBackoff.ShouldRetry] for the default rules.
//
// It returns the last response with its headers and body intact, without sleeping, when the policy declines the
// delay or when the request context would expire before the next attempt. The caller can then use
// [ParseRetryAfter] to schedule a later request.
//
// It replays the body through the GetBody field of [http.Request]. When GetBody is nil, it reads the whole body into
// memory before the first attempt; set GetBody to replay a large body, such as a file section, without buffering it.
type Retry struct {
	Transport http.RoundTripper
	// Policy determines if an HTTP request should be retried and after how much time.
	//
	// If unset, defaults to [DefaultRetryPolicy].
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
	for try := 0; policy.ShouldRetry(req, start, try, err, resp); try++ {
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
	ShouldRetry(req *http.Request, start time.Time, try int, err error, resp *http.Response) bool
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

// ShouldRetry reports whether the retry limits allow another attempt and the failure looks transient.
//
// It retries any request that the server did not process: HTTP 429, 502, 503, 504, 524 and 529, and an internal
// HTTP/2 stream error. After HTTP 500, 520 to 523 or a lost connection, the server may have processed the request.
// It then only retries a request that [http.Transport] considers safe to repeat: GET, HEAD, OPTIONS, TRACE, or one
// with an Idempotency-Key header.
func (e *ExponentialBackoff) ShouldRetry(req *http.Request, start time.Time, try int, err error, resp *http.Response) bool {
	if try >= e.MaxTryCount || time.Since(start) > e.MaxDuration || req.Context().Err() != nil {
		return false
	}
	if resp == nil {
		// Seems to happen often with Google frontend.
		if err != nil && http2StreamError.MatchString(err.Error()) {
			return true
		}
		return isConnectionLost(err) && isRepeatable(req)
	}
	switch resp.StatusCode {
	case http.StatusTooManyRequests, // 429
		http.StatusBadGateway,         // 502
		http.StatusServiceUnavailable, // 503
		http.StatusGatewayTimeout,     // 504
		524,                           // Cloudflare non-standard code. See https://http.dev/524
		529:                           // Qualys non-standard code. See https://http.dev/529
		return true
	case http.StatusInternalServerError, // 500
		520, 521, 522, 523: // Cloudflare non-standard codes. See https://http.dev/520
		return isRepeatable(req)
	default:
		return false
	}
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

// http2StreamError matches the error returned by net/http when a HTTP/2 stream is closed. It is not typed, so
// resort to matching on the error string.
var http2StreamError = regexp.MustCompile(`stream error: stream ID \d+; INTERNAL_ERROR; received from peer`)

// isConnectionLost reports whether an established connection broke before the response.
//
// It excludes a failure to connect or to negotiate TLS, which is likely permanent.
func isConnectionLost(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	op, ok := errors.AsType[*net.OpError](err)
	return ok && (op.Op == "read" || op.Op == "write")
}

// isRepeatable reports whether sending the request twice is safe. It uses the same rule as [http.Transport].
func isRepeatable(req *http.Request) bool {
	switch req.Method {
	case "", http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return req.Header.Get("Idempotency-Key") != "" || req.Header.Get("X-Idempotency-Key") != ""
	}
}
