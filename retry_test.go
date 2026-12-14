// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Test HTTP retries after transient failures.

package roundtrippers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestRetry(t *testing.T) {
	t.Parallel()
	t.Run("RoundTrip", func(t *testing.T) {
		t.Parallel()
		t.Run("valid", func(t *testing.T) {
			t.Parallel()
			t.Run("get", func(t *testing.T) {
				t.Parallel()
				var count atomic.Int64
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					v := count.Add(1)
					t.Logf("%s: %d", r.Method, v)
					if v == 1 {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					_, _ = w.Write([]byte("hi"))
				}))
				t.Cleanup(ts.Close)
				c := http.Client{Transport: &Retry{
					Transport: http.DefaultTransport,
					TimeAfter: func(time.Duration) <-chan time.Time {
						c := make(chan time.Time, 1)
						c <- time.Now()
						return c
					},
				}}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL, http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := c.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				b, err := io.ReadAll(resp.Body)
				if err != nil {
					t.Fatal(err)
				}
				if err = resp.Body.Close(); err != nil {
					t.Fatal(err)
				}
				if s := string(b); s != "hi" {
					t.Fatalf("want \"hi\", got %q", s)
				}
				if v := count.Load(); v != 2 {
					t.Fatalf("expected 2 tries, got %d", v)
				}
			})

			t.Run("connection closed by the server", func(t *testing.T) {
				t.Parallel()
				var count atomic.Int64
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if count.Add(1) == 1 {
						panic(http.ErrAbortHandler)
					}
					_, _ = w.Write([]byte("hi"))
				}))
				t.Cleanup(ts.Close)
				c := http.Client{Transport: &Retry{
					Transport: http.DefaultTransport,
					TimeAfter: func(time.Duration) <-chan time.Time {
						c := make(chan time.Time, 1)
						c <- time.Now()
						return c
					},
				}}
				for _, method := range []string{http.MethodGet, http.MethodPost} {
					count.Store(0)
					req, err := http.NewRequestWithContext(t.Context(), method, ts.URL, http.NoBody)
					if err != nil {
						t.Fatal(err)
					}
					resp, err := c.Do(req)
					if resp != nil {
						if err2 := resp.Body.Close(); err2 != nil {
							t.Error(err2)
						}
					}
					if method == http.MethodGet && (err != nil || count.Load() != 2) {
						t.Errorf("GET: got error %v after %d tries, want success after 2", err, count.Load())
					}
					if method == http.MethodPost && (err == nil || count.Load() != 1) {
						t.Errorf("POST: got error %v after %d tries, want an error after 1", err, count.Load())
					}
				}
			})

			t.Run("post", func(t *testing.T) {
				t.Parallel()
				data := []struct {
					r    io.Reader
					code int
					hdr  http.Header
				}{
					// This will set GetBody due to type assertion in http.NewRequestWithContext().
					{strings.NewReader("hello"), 503, nil},
					{strings.NewReader("hello"), 429, http.Header{"Retry-After": []string{"1"}}},
					{
						strings.NewReader("hello"),
						429,
						http.Header{"Retry-After": []string{time.Now().Add(time.Second).UTC().Format(http.TimeFormat)}},
					},
					// This will not set GetBody because it's a custom type.
					{&reader{"hello"}, 503, nil},
				}
				for i, line := range data {
					t.Run(fmt.Sprintf("%d-%d", i, line.code), func(t *testing.T) {
						t.Parallel()
						var count atomic.Int64
						ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							_, _ = io.Copy(io.Discard, r.Body)
							_ = r.Body.Close()
							v := count.Add(1)
							t.Logf("%s: %d", r.Method, v)
							if v == 1 {
								for k, values := range line.hdr {
									for _, v := range values {
										t.Logf("%s=%s", k, v)
										w.Header().Set(k, v)
									}
								}
								w.WriteHeader(line.code)
								return
							}
							_, _ = w.Write([]byte("hi"))
						}))
						t.Cleanup(ts.Close)
						c := http.Client{Transport: &Retry{
							Transport: http.DefaultTransport,
							TimeAfter: func(time.Duration) <-chan time.Time {
								c := make(chan time.Time, 1)
								c <- time.Now()
								return c
							},
						}}
						req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, line.r)
						if err != nil {
							t.Fatal(err)
						}
						req.Header.Set("Content-Type", "text/plain")
						resp, err := c.Do(req)
						if err != nil {
							t.Fatal(err)
						}
						b, err := io.ReadAll(resp.Body)
						if err != nil {
							t.Fatal(err)
						}
						if err = resp.Body.Close(); err != nil {
							t.Fatal(err)
						}
						if s := string(b); s != "hi" {
							t.Fatalf("want \"hi\", got %q", s)
						}
						if v := count.Load(); v != 2 {
							t.Fatalf("expected 2 tries, got %d", v)
						}
					})
				}
			})

			data := []struct {
				name       string
				retryAfter string
				timeout    time.Duration
				wantCode   int
				wantTries  int
				wantSleep  time.Duration
			}{
				{"short", "5", 0, http.StatusOK, 2, 5 * time.Second},
				{"exactly MaxDuration", "10", 0, http.StatusOK, 2, 10 * time.Second},
				{"over MaxDuration", "11", 0, http.StatusTooManyRequests, 1, 0},
				{"overflow", "9223372037", 0, http.StatusTooManyRequests, 1, 0},
				{"zero uses backoff", "0", 0, http.StatusOK, 2, time.Second},
				{"before deadline", "2", 3 * time.Second, http.StatusOK, 2, 2 * time.Second},
				{"past deadline", "5", 3 * time.Second, http.StatusTooManyRequests, 1, 0},
				{"backoff past deadline", "", 500 * time.Millisecond, http.StatusTooManyRequests, 1, 0},
			}
			for _, line := range data {
				t.Run(line.name, func(t *testing.T) {
					t.Parallel()
					synctest.Test(t, func(t *testing.T) {
						ctx := t.Context()
						if line.timeout != 0 {
							var cancel context.CancelFunc
							ctx, cancel = context.WithTimeout(ctx, line.timeout)
							t.Cleanup(cancel)
						}
						req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://example.com", http.NoBody)
						if err != nil {
							t.Fatal(err)
						}
						f := &rateLimitOnce{retryAfter: line.retryAfter}
						start := time.Now()
						resp, err := (&Retry{Transport: f, Policy: &ExponentialBackoff{MaxTryCount: 3, MaxDuration: 10 * time.Second, Exp: 2}}).RoundTrip(req)
						if err != nil {
							t.Fatal(err)
						}
						if got := time.Since(start); got != line.wantSleep {
							t.Errorf("slept %s, want %s", got, line.wantSleep)
						}
						if resp.StatusCode != line.wantCode {
							t.Errorf("got status %d, want %d", resp.StatusCode, line.wantCode)
						}
						if f.tries != line.wantTries {
							t.Errorf("got %d tries, want %d", f.tries, line.wantTries)
						}
						// The response must still be readable when giving up.
						b, err := io.ReadAll(resp.Body)
						if err != nil {
							t.Fatal(err)
						}
						if err = resp.Body.Close(); err != nil {
							t.Fatal(err)
						}
						if got, want := string(b), http.StatusText(line.wantCode); got != want {
							t.Errorf("got body %q, want %q", got, want)
						}
					})
				})
			}
		})

		t.Run("error", func(t *testing.T) {
			t.Parallel()
			t.Run("bad URL", func(t *testing.T) {
				t.Parallel()
				c := http.Client{Transport: &Retry{Transport: http.DefaultTransport}}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://127.0.0.1:0", strings.NewReader("hello"))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Content-Type", "text/plain")
				resp, err := c.Do(req)
				if resp != nil {
					if err2 := resp.Body.Close(); err2 != nil {
						t.Error(err2)
					}
					t.Fatal("unexpected response")
				}
				if err == nil {
					t.Fatal("expected error")
				}
			})

			t.Run("infinite redirect", func(t *testing.T) {
				t.Parallel()
				var count atomic.Int64
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					count.Add(1)
					http.Redirect(w, r, "/again", http.StatusTemporaryRedirect)
				}))
				t.Cleanup(ts.Close)
				c := http.Client{Transport: &Retry{
					Transport: http.DefaultTransport,
					TimeAfter: func(time.Duration) <-chan time.Time {
						c := make(chan time.Time, 1)
						c <- time.Now()
						return c
					},
				}}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL, http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := c.Do(req)
				if err == nil {
					t.Fatal("expected error")
				}
				if err = resp.Body.Close(); err != nil {
					t.Fatal(err)
				}
				if v := count.Load(); v != 10 {
					t.Fatalf("expected 10 tries, got %d", v)
				}
			})

			t.Run("invalid scheme", func(t *testing.T) {
				t.Parallel()
				var count atomic.Int64
				var ts *httptest.Server
				ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					count.Add(1)
					// It doesn't trigger the code I want it to trigger.
					http.Redirect(w, r, "foo://"+ts.Listener.Addr().String(), http.StatusTemporaryRedirect)
				}))
				t.Cleanup(ts.Close)
				c := http.Client{Transport: &Retry{
					Transport: http.DefaultTransport,
					TimeAfter: func(time.Duration) <-chan time.Time {
						c := make(chan time.Time, 1)
						c <- time.Now()
						return c
					},
				}}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL, http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := c.Do(req)
				if resp != nil {
					if err2 := resp.Body.Close(); err2 != nil {
						t.Error(err2)
					}
				}
				if resp != nil || err == nil {
					t.Fatal(err)
				}
				if v := count.Load(); v != 1 {
					t.Fatalf("expected 1 tries, got %d", v)
				}
			})

			t.Run("invalid certificate", func(t *testing.T) {
				t.Parallel()
				var count atomic.Int64
				ts2 := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					count.Add(1)
					_, _ = w.Write([]byte("hi"))
				}))
				t.Cleanup(ts2.Close)
				ts2.Config.ErrorLog = log.New(io.Discard, "", 0)
				ts1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					count.Add(1)
					// It doesn't trigger the code I want it to trigger.
					http.Redirect(w, r, ts2.URL, http.StatusTemporaryRedirect)
				}))
				t.Cleanup(ts1.Close)
				c := http.Client{Transport: &Retry{
					Transport: http.DefaultTransport,
					TimeAfter: func(time.Duration) <-chan time.Time {
						c := make(chan time.Time, 1)
						c <- time.Now()
						return c
					},
				}}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts1.URL, http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := c.Do(req)
				if resp != nil {
					if err2 := resp.Body.Close(); err2 != nil {
						t.Error(err2)
					}
				}
				if resp != nil || err == nil {
					t.Fatal(err)
				}
				if v := count.Load(); v != 1 {
					t.Fatalf("expected 1 tries, got %d", v)
				}
			})

			t.Run("invalid protocol", func(t *testing.T) {
				t.Parallel()
				lc := net.ListenConfig{}
				l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
				if err != nil {
					if l, err = lc.Listen(t.Context(), "tcp6", "[::1]:0"); err != nil {
						t.Fatalf("failed to listen on a port: %v", err)
					}
				}
				t.Cleanup(func() {
					if err := l.Close(); err != nil {
						t.Error(err)
					}
				})
				go func() {
					c, err2 := l.Accept()
					if err2 != nil {
						t.Error(err2)
						return
					}
					// It doesn't trigger the code I want it to trigger.
					if _, err := c.Write([]byte("HTTP/0.0 99\r\n")); err != nil {
						t.Error(err)
					}
					if err := c.Close(); err != nil {
						t.Error(err)
					}
				}()
				c := http.Client{Transport: &Retry{
					Transport: http.DefaultTransport,
					TimeAfter: func(time.Duration) <-chan time.Time {
						c := make(chan time.Time, 1)
						c <- time.Now()
						return c
					},
				}}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+l.Addr().String(), http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := c.Do(req)
				if resp != nil {
					if err2 := resp.Body.Close(); err2 != nil {
						t.Error(err2)
					}
				}
				if resp != nil || err == nil {
					t.Fatal(err)
				}
			})
		})
	})

	t.Run("Unwrap", func(t *testing.T) {
		t.Parallel()
		var r http.RoundTripper = &Retry{Transport: http.DefaultTransport}
		u, ok := r.(Unwrapper)
		if !ok || u.Unwrap() != http.DefaultTransport {
			t.Fatal("unexpected")
		}
	})
}

func TestExponentialBackoff(t *testing.T) {
	t.Parallel()
	t.Run("ShouldRetry", func(t *testing.T) {
		t.Parallel()
		const never, repeatable, always = "never", "repeatable", "always"
		reset := &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}
		data := []struct {
			name string
			code int
			err  error
			want string
		}{
			{"200", 200, nil, never},
			{"404", 404, nil, never},
			{"429", 429, nil, always},
			{"500", 500, nil, repeatable},
			{"501", 501, nil, never},
			{"502", 502, nil, always},
			{"503", 503, nil, always},
			{"504", 504, nil, always},
			{"520", 520, nil, repeatable},
			{"525", 525, nil, never},
			{"529", 529, nil, always},
			{"connection reset", 0, fmt.Errorf("transport connection broken: %w", reset), repeatable},
			{"closed before the response", 0, io.EOF, repeatable},
			{"HTTP/2 stream error", 0, errors.New("stream error: stream ID 1; INTERNAL_ERROR; received from peer"), always},
			{"connection refused", 0, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}, never},
			{"TLS alert", 0, &net.OpError{Op: "remote error", Err: errors.New("tls: handshake failure")}, never},
			{"unknown", 0, errors.New("unknown"), never},
		}
		requests := []struct {
			name       string
			method     string
			key        string
			repeatable bool
		}{
			{"GET", http.MethodGet, "", true},
			{"POST", http.MethodPost, "", false},
			{"PUT", http.MethodPut, "", false},
			{"POST with Idempotency-Key", http.MethodPost, "key", true},
		}
		for _, r := range requests {
			for _, line := range data {
				t.Run(r.name+" "+line.name, func(t *testing.T) {
					t.Parallel()
					req, err := http.NewRequestWithContext(t.Context(), r.method, "http://example.com", http.NoBody)
					if err != nil {
						t.Fatal(err)
					}
					if r.key != "" {
						req.Header.Set("Idempotency-Key", r.key)
					}
					var resp *http.Response
					if line.err == nil {
						resp = &http.Response{StatusCode: line.code, Body: http.NoBody}
					}
					want := line.want == always || line.want == repeatable && r.repeatable
					if got := DefaultRetryPolicy.ShouldRetry(req, time.Now(), 0, line.err, resp); got != want {
						t.Fatalf("got %t, want %t", got, want)
					}
				})
			}
		}
	})

	t.Run("Backoff", func(t *testing.T) {
		t.Parallel()
		t.Run("fractional", func(t *testing.T) {
			t.Parallel()
			e := ExponentialBackoff{MaxDuration: time.Minute, Exp: 1.5}
			for try, want := range []time.Duration{time.Second, 1500 * time.Millisecond, 2250 * time.Millisecond, 3375 * time.Millisecond} {
				if got, ok := e.Backoff(time.Now(), try, nil); !ok || got != want {
					t.Errorf("try %d: got %s, %t; want %s, true", try, got, ok, want)
				}
			}
		})

		t.Run("overflow", func(t *testing.T) {
			t.Parallel()
			e := ExponentialBackoff{MaxDuration: time.Minute, Exp: 10}
			if got, ok := e.Backoff(time.Now(), 100, nil); ok {
				t.Errorf("got %s, want to give up", got)
			}
		})

		t.Run("jitter", func(t *testing.T) {
			t.Parallel()
			e := ExponentialBackoff{MaxDuration: time.Minute, Exp: 2, Jitter: 0.5}
			seen := map[time.Duration]struct{}{}
			for range 100 {
				got, ok := e.Backoff(time.Now(), 2, nil)
				if !ok || got <= 2*time.Second || got > 4*time.Second {
					t.Fatalf("got %s, %t; want within (2s, 4s], true", got, ok)
				}
				seen[got] = struct{}{}
			}
			if len(seen) < 2 {
				t.Error("the delay is not random")
			}
			resp := &http.Response{Header: http.Header{"Retry-After": {"4"}}}
			if got, ok := e.Backoff(time.Now(), 2, resp); !ok || got != 4*time.Second {
				t.Errorf("got %s, %t with Retry-After; want 4s, true", got, ok)
			}
		})
	})
}

func TestParseRetryAfter(t *testing.T) {
	t.Parallel()
	// synctest starts at 2000-01-01 00:00:00 UTC.
	t.Run("valid", func(t *testing.T) {
		t.Parallel()
		data := []struct {
			in   string
			want time.Duration
		}{
			{"0", 0},
			{"120", 2 * time.Minute},
			{"18446744073709551615", 9223372036 * time.Second},
			{"Sat, 01 Jan 2000 00:01:00 GMT", time.Minute},
			{"Saturday, 01-Jan-00 00:01:00 GMT", time.Minute},
			{"Sat Jan  1 00:01:00 2000", time.Minute},
			{"Fri, 31 Dec 1999 23:59:00 GMT", 0},
		}
		for _, line := range data {
			t.Run(line.in, func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					got, ok := ParseRetryAfter(http.Header{"Retry-After": {line.in}})
					if !ok || got != line.want {
						t.Fatalf("got %s, %t; want %s, true", got, ok, line.want)
					}
				})
			})
		}
	})
	t.Run("error", func(t *testing.T) {
		t.Parallel()
		for _, in := range []string{"", "-1", "1.5", "soon"} {
			t.Run(in, func(t *testing.T) {
				t.Parallel()
				if got, ok := ParseRetryAfter(http.Header{"Retry-After": {in}}); ok {
					t.Fatalf("got %s, want rejection", got)
				}
			})
		}
	})
}

//

// rateLimitOnce returns HTTP 429 on the first request, then HTTP 200.
type rateLimitOnce struct {
	retryAfter string
	tries      int
}

func (r *rateLimitOnce) RoundTrip(req *http.Request) (*http.Response, error) {
	r.tries++
	code := http.StatusOK
	h := http.Header{}
	if r.tries == 1 {
		code = http.StatusTooManyRequests
		if r.retryAfter != "" {
			h.Set("Retry-After", r.retryAfter)
		}
	}
	return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader(http.StatusText(code))), Request: req}, nil
}

type reader struct {
	s string
}

func (r *reader) Read(b []byte) (int, error) {
	i := copy(b, r.s)
	if r.s = r.s[i:]; r.s == "" {
		return i, io.EOF
	}
	return i, nil
}
