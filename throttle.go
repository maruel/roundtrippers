// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Throttle HTTP request rates.

package roundtrippers

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// We could implement leaky bucket, token bucket sliding window or better. These are useful as a server but
// this is for a client.

// Throttle implements a minimalistic time based algorithm to smooth out HTTP requests at exactly QPS or less.
//
// This is meant for use as a client to make sure the access is strictly limited to never trigger a rate
// limiter on the server. As such, it doesn't have allowance for bursty requests; this is intentionally not a
// rate limiter.
type Throttle struct {
	Transport http.RoundTripper
	QPS       float64
	// TimeAfter can be hooked for unit tests to disable sleeping. It defaults to [time.After].
	TimeAfter func(d time.Duration) <-chan time.Time

	once sync.Once
	// turn holds one token. The request that takes it owns lastRequest and is the only one sleeping.
	turn        chan struct{}
	lastRequest time.Time
}

// RoundTrip waits for the next request slot, then delegates to Transport.
//
// A request canceled while it waits does not use a slot.
func (t *Throttle) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.QPS > 0 {
		if err := t.wait(req.Context()); err != nil {
			closeBody(req)
			return nil, err
		}
	}
	return t.Transport.RoundTrip(req)
}

func (t *Throttle) Unwrap() http.RoundTripper {
	return t.Transport
}

// CloseIdleConnections implements the interface used by [http.Client.CloseIdleConnections].
func (t *Throttle) CloseIdleConnections() {
	closeIdleConnections(t.Transport)
}

//

// wait blocks until the next request slot and consumes it, unless ctx is done first.
func (t *Throttle) wait(ctx context.Context) error {
	t.once.Do(func() { t.turn = make(chan struct{}, 1) })
	select {
	case t.turn <- struct{}{}:
		defer func() { <-t.turn }()
	case <-ctx.Done():
		return ctx.Err()
	}
	now := time.Now()
	next := now
	if !t.lastRequest.IsZero() {
		next = t.lastRequest.Add(time.Duration(float64(time.Second) / t.QPS))
	}
	if sleep := next.Sub(now); sleep > 0 {
		timeAfter := t.TimeAfter
		if timeAfter == nil {
			timeAfter = time.After
		}
		select {
		case <-timeAfter(sleep):
		case <-ctx.Done():
			return ctx.Err()
		}
		now = next
	}
	t.lastRequest = now
	return nil
}
