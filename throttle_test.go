// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Test HTTP request rate throttling.

package roundtrippers_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maruel/roundtrippers"
)

func TestThrottle_Unwrap(t *testing.T) {
	var r http.RoundTripper = &roundtrippers.Throttle{Transport: http.DefaultTransport}
	u, ok := r.(roundtrippers.Unwrapper)
	if !ok || u.Unwrap() != http.DefaultTransport {
		t.Fatal("unexpected")
	}
}

func TestThrottle_RoundTrip(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello"))
	}))
	defer ts.Close()

	var mu sync.Mutex
	var sleeps []time.Duration
	c := http.Client{
		Transport: &roundtrippers.Throttle{
			Transport: http.DefaultTransport,
			QPS:       10,
			TimeAfter: func(d time.Duration) <-chan time.Time {
				mu.Lock()
				defer mu.Unlock()
				sleeps = append(sleeps, d)
				ch := make(chan time.Time, 1)
				ch <- time.Now()
				return ch
			},
		},
	}

	// The first request should not sleep.
	// Subsequent requests should sleep for a bit.
	for i := range 3 {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("req %d: %v", i, err)
		}
		if _, err = io.ReadAll(resp.Body); err != nil {
			t.Fatalf("req %d: %v", i, err)
		}
		_ = resp.Body.Close()
	}

	mu.Lock()
	defer mu.Unlock()
	if len(sleeps) != 2 {
		t.Fatalf("expected 2 sleeps, got %d: %v", len(sleeps), sleeps)
	}
	// The sleeps should be around 100ms.
	// Due to test execution speed, it can vary a bit.
	if sleeps[0] < 90*time.Millisecond {
		t.Errorf("sleep 0 is too short: %s", sleeps[0])
	}
	if sleeps[1] < 90*time.Millisecond {
		t.Errorf("sleep 1 is too short: %s", sleeps[1])
	}
}

func TestThrottle_NoThrottle(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello"))
	}))
	defer ts.Close()

	var slept bool
	c := http.Client{
		Transport: &roundtrippers.Throttle{
			Transport: http.DefaultTransport,
			QPS:       0, // No throttling.
			TimeAfter: func(d time.Duration) <-chan time.Time {
				slept = true
				ch := make(chan time.Time, 1)
				ch <- time.Now()
				return ch
			},
		},
	}

	for i := range 3 {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("req %d: %v", i, err)
		}
		if _, err = io.ReadAll(resp.Body); err != nil {
			t.Fatalf("req %d: %v", i, err)
		}
		_ = resp.Body.Close()
	}

	if slept {
		t.Fatal("should not have slept")
	}
}

func TestThrottle_RoundTrip_ContextCancel(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	var wg sync.WaitGroup
	wg.Add(1)

	c := http.Client{
		Transport: &roundtrippers.Throttle{
			Transport: http.DefaultTransport,
			QPS:       0.1, // 0.1 QPS, so 10 seconds per query.
			TimeAfter: func(d time.Duration) <-chan time.Time {
				// Signal that we are sleeping.
				wg.Done()
				// A channel that will never receive.
				return make(chan time.Time)
			},
		},
	}

	// First request to set the last request time.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err = resp.Body.Close(); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, ts.URL, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}

	errChan := make(chan error)
	go func() {
		resp, err := c.Do(req)
		if resp != nil {
			if err2 := resp.Body.Close(); err2 != nil {
				t.Error(err2)
			}
		}
		errChan <- err
	}()

	// Wait for the goroutine to start sleeping.
	wg.Wait()

	// Cancel the context.
	cancel()

	select {
	case err := <-errChan:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout")
	}
}

func TestThrottle(t *testing.T) {
	t.Run("RoundTrip", func(t *testing.T) {
		send := func(ctx context.Context, rt http.RoundTripper) error {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://example.com", http.NoBody)
			if err != nil {
				return err
			}
			resp, err := rt.RoundTrip(req)
			if err != nil {
				return err
			}
			return resp.Body.Close()
		}

		t.Run("concurrent", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				th := &roundtrippers.Throttle{Transport: &redirects{}, QPS: 1}
				start := time.Now()
				var mu sync.Mutex
				var got []time.Duration
				var wg sync.WaitGroup
				for range 4 {
					wg.Go(func() {
						if err := send(t.Context(), th); err != nil {
							t.Error(err)
						}
						mu.Lock()
						defer mu.Unlock()
						got = append(got, time.Since(start))
					})
				}
				wg.Wait()
				if want := []time.Duration{0, time.Second, 2 * time.Second, 3 * time.Second}; !slices.Equal(got, want) {
					t.Fatalf("sent at %s, want %s", got, want)
				}
			})
		})

		t.Run("canceled requests free their slot", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				th := &roundtrippers.Throttle{Transport: &redirects{}, QPS: 1}
				if err := send(t.Context(), th); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				var wg sync.WaitGroup
				for range 10 {
					wg.Go(func() {
						if err := send(ctx, th); !errors.Is(err, context.Canceled) {
							t.Errorf("got error %v, want %v", err, context.Canceled)
						}
					})
				}
				synctest.Wait()
				cancel()
				wg.Wait()
				start := time.Now()
				if err := send(t.Context(), th); err != nil {
					t.Fatal(err)
				}
				if got := time.Since(start); got != time.Second {
					t.Fatalf("waited %s, want 1s", got)
				}
			})
		})
	})
}
