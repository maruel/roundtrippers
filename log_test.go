// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Test HTTP request and response logs.

package roundtrippers_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maruel/roundtrippers"
)

func TestLog(t *testing.T) {
	t.Parallel()
	t.Run("RoundTrip", func(t *testing.T) {
		t.Parallel()
		t.Run("valid", func(t *testing.T) {
			t.Parallel()
			t.Run("redacts password", func(t *testing.T) {
				t.Parallel()
				var buf bytes.Buffer
				u := url.URL{Scheme: "http", User: url.UserPassword("user", "hunter2"), Host: "example.com", Path: "/"}
				logRequest(t, slog.NewJSONHandler(&buf, nil), &redirects{}, u.String())
				const want = "http://user:xxxxx@example.com/" //nolint:gosec // Redacted.
				if got := decodeLogs(t, &buf)[0]["url"]; got != want {
					t.Fatalf("got url %q, want %q", got, want)
				}
			})

			t.Run("duration", func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					// The second request waits for its slot.
					th := &roundtrippers.Throttle{Transport: &redirects{}, QPS: 0.5}
					logRequest(t, slog.DiscardHandler, th, "http://example.com/")
					var buf bytes.Buffer
					logRequest(t, slog.NewJSONHandler(&buf, nil), th, "http://example.com/")
					logs := decodeLogs(t, &buf)
					if len(logs) != 3 {
						t.Fatalf("got %d records, want 3", len(logs))
					}
					for i, want := range []any{nil, float64(2 * time.Second), float64(2 * time.Second)} {
						if got := logs[i]["dur"]; got != want {
							t.Errorf("record %d: got dur %v, want %v", i, got, want)
						}
					}
				})
			})
		})

		t.Run("error", func(t *testing.T) {
			t.Parallel()
			t.Run("bad_url", func(t *testing.T) {
				t.Parallel()
				c := http.Client{Transport: &roundtrippers.RequestID{Transport: &roundtrippers.Log{Transport: http.DefaultTransport, Logger: slog.New(slog.DiscardHandler)}}}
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
			})

			t.Run("missing_request_id", func(t *testing.T) {
				t.Parallel()
				c := http.Client{Transport: &roundtrippers.Log{Transport: http.DefaultTransport, Logger: slog.New(slog.DiscardHandler)}}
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
			})

			t.Run("short", func(t *testing.T) {
				t.Parallel()
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Length", "1024")
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte("too short"))
				}))
				t.Cleanup(ts.Close)
				c := http.Client{Transport: &roundtrippers.RequestID{Transport: &roundtrippers.Log{Transport: http.DefaultTransport, Logger: slog.New(slog.DiscardHandler)}}}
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
			})
		})
	})

	t.Run("Unwrap", func(t *testing.T) {
		t.Parallel()
		var r http.RoundTripper = &roundtrippers.Log{Transport: http.DefaultTransport}
		u, ok := r.(roundtrippers.Unwrapper)
		if !ok || u.Unwrap() != http.DefaultTransport {
			t.Fatal("unexpected")
		}
	})
}

//

// logRequest sends a GET request through Log and closes the response.
func logRequest(t *testing.T, h slog.Handler, rt http.RoundTripper, u string) {
	c := http.Client{Transport: &roundtrippers.RequestID{Transport: &roundtrippers.Log{Transport: rt, Logger: slog.New(h)}}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, http.NoBody)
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
}

// decodeLogs decodes the records written by slog.JSONHandler.
func decodeLogs(t *testing.T, r io.Reader) []map[string]any {
	var out []map[string]any
	for d := json.NewDecoder(r); d.More(); {
		var m map[string]any
		if err := d.Decode(&m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}
