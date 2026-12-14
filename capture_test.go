// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Test HTTP request and response capture.

package roundtrippers_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/maruel/roundtrippers"
)

func TestCapture(t *testing.T) {
	t.Parallel()
	t.Run("RoundTrip", func(t *testing.T) {
		t.Parallel()
		t.Run("valid", func(t *testing.T) {
			t.Parallel()
			t.Run("redirect", func(t *testing.T) {
				t.Parallel()
				data := []struct {
					name       string
					r          io.Reader
					hasGetBody bool
				}{
					// This will set GetBody due to type assertion in http.NewRequestWithContext().
					{
						"WithGetBody",
						strings.NewReader("hello"),
						true,
					},
					// This will not set GetBody because it's a custom type.
					{
						"WithoutGetBody",
						&reader{"hello"},
						false,
					},
				}
				for _, line := range data {
					t.Run(line.name, func(t *testing.T) {
						t.Parallel()
						// Ensures GetBody works.
						var count atomic.Int64
						ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							// First return a 307, then succeed.
							v := count.Add(1)
							t.Logf("%s: %d", r.Method, v)
							if v == 1 {
								t.Logf("redirecting")
								http.Redirect(w, r, "/", http.StatusTemporaryRedirect)
								return
							}
							b, err := io.ReadAll(r.Body)
							if err != nil {
								t.Error(err)
								return
							}
							if err = r.Body.Close(); err != nil {
								t.Error(err)
							}
							if s := string(b); s != "hello" {
								t.Errorf("want \"hello\", got %q", s)
								return
							}
							w.WriteHeader(http.StatusOK)
							_, _ = w.Write([]byte("world"))
						}))
						t.Cleanup(ts.Close)
						ch := make(chan roundtrippers.Record, 3)
						c := http.Client{Transport: &roundtrippers.Capture{Transport: http.DefaultTransport, C: ch}}
						req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, line.r)
						if err != nil {
							t.Fatal(err)
						}
						if hasGetBody := req.GetBody != nil; hasGetBody != line.hasGetBody {
							t.Fatalf("unexpected GetBody: %t != %t", hasGetBody, line.hasGetBody)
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
						// A body without GetBody cannot be replayed after a redirect.
						numCapture := 2
						wantBody := "world"
						if !line.hasGetBody {
							numCapture = 1
							wantBody = ""
						}
						if s := string(b); s != wantBody {
							t.Fatalf("want %q, got %q", wantBody, s)
						}
						if v := count.Load(); v != int64(numCapture) {
							t.Fatalf("expected %d requests, got %d", numCapture, v)
						}
						for i := range numCapture {
							select {
							case captured := <-ch:
								if captured.Request == nil {
									t.Fatal("expected request")
								}
								if captured.Response == nil {
									t.Fatalf("expected response: %#v", captured.Response)
								}
								if captured.Err != nil {
									t.Fatalf("unexpected error %s", captured.Err)
								}
							default:
								t.Errorf("expected a capture #%d", i)
							}
						}
						select {
						case captured := <-ch:
							t.Fatalf("unexpected capture: %#v", captured)
						default:
						}
					})
				}
			})
		})

		t.Run("error", func(t *testing.T) {
			t.Parallel()
			t.Run("bad URL", func(t *testing.T) {
				t.Parallel()
				ch := make(chan roundtrippers.Record, 2)
				c := http.Client{Transport: &roundtrippers.Capture{Transport: http.DefaultTransport, C: ch}}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "", http.NoBody)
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
					t.Fatal(resp, err)
				}
				select {
				case captured := <-ch:
					if captured.Request == nil {
						t.Fatal("expected request")
					}
					if captured.Response != nil {
						t.Fatalf("unexpected response: %#v", captured.Response)
					}
					if captured.Err == nil {
						t.Fatal("expected error")
					}
				default:
					t.Fatal("expected a capture")
				}
				select {
				case captured := <-ch:
					t.Fatalf("unexpected capture: %#v", captured)
				default:
				}
			})

			t.Run("short body", func(t *testing.T) {
				t.Parallel()
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Length", "1024")
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte("too short"))
				}))
				t.Cleanup(ts.Close)
				ch := make(chan roundtrippers.Record, 2)
				c := http.Client{Transport: &roundtrippers.Capture{Transport: http.DefaultTransport, C: ch}}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL, http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := c.Do(req)
				if resp == nil || err != nil {
					t.Fatal(resp, err)
				}
				b, err := io.ReadAll(resp.Body)
				if !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatal(err)
				}
				if err = resp.Body.Close(); err != nil {
					t.Fatal(err)
				}
				if s := string(b); s != "too short" {
					t.Fatal(s)
				}
				select {
				case captured := <-ch:
					if captured.Request == nil {
						t.Fatal("expected request")
					}
					if captured.Response == nil {
						t.Fatalf("expected response: %#v", captured.Response)
					}
					if captured.Err == nil {
						t.Fatal("expected error")
					}
				default:
					t.Fatal("expected a capture")
				}
				select {
				case captured := <-ch:
					t.Fatalf("unexpected capture: %#v", captured)
				default:
				}
			})
		})
	})

	t.Run("Unwrap", func(t *testing.T) {
		t.Parallel()
		var r http.RoundTripper = &roundtrippers.Capture{Transport: http.DefaultTransport}
		u, ok := r.(roundtrippers.Unwrapper)
		if !ok || u.Unwrap() != http.DefaultTransport {
			t.Fatal("unexpected")
		}
	})
}
