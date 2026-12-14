// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Test compressed-response negotiation and decoding.

package roundtrippers_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/maruel/roundtrippers"
)

func TestAcceptCompressed(t *testing.T) {
	t.Parallel()
	t.Run("RoundTrip", func(t *testing.T) {
		t.Parallel()
		t.Run("valid", func(t *testing.T) {
			t.Parallel()
			t.Run("identity", func(t *testing.T) {
				t.Parallel()
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Encoding", "identity")
					_, _ = w.Write([]byte("excellent"))
				}))
				t.Cleanup(ts.Close)

				c := http.Client{Transport: &roundtrippers.AcceptCompressed{Transport: http.DefaultTransport}}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL, http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := c.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				b, err := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if err != nil {
					t.Fatal(err)
				}
				if s := string(b); s != "excellent" {
					t.Fatal(s)
				}
			})

			t.Run("no body", func(t *testing.T) {
				t.Parallel()
				data := []struct {
					name         string
					method       string
					code         int
					flush        bool
					wantEncoding bool
				}{
					{"HEAD", http.MethodHead, http.StatusOK, false, true},
					{"204", http.MethodGet, http.StatusNoContent, false, true},
					{"304", http.MethodGet, http.StatusNotModified, false, true},
					{"empty", http.MethodGet, http.StatusOK, false, true},
					{"empty chunked", http.MethodGet, http.StatusOK, true, false},
				}
				for _, encoding := range []string{"gzip", "br", "zstd"} {
					for _, line := range data {
						t.Run(encoding+" "+line.name, func(t *testing.T) {
							t.Parallel()
							ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
								w.Header().Set("Content-Encoding", encoding)
								w.WriteHeader(line.code)
								if line.flush {
									if err := http.NewResponseController(w).Flush(); err != nil {
										t.Error(err)
									}
								}
							}))
							t.Cleanup(ts.Close)
							c := http.Client{Transport: &roundtrippers.AcceptCompressed{Transport: http.DefaultTransport}}
							req, err := http.NewRequestWithContext(t.Context(), line.method, ts.URL, http.NoBody)
							if err != nil {
								t.Fatal(err)
							}
							resp, err := c.Do(req)
							if err != nil {
								t.Fatal(err)
							}
							b, err := io.ReadAll(resp.Body)
							if err != nil {
								t.Error(err)
							}
							if err = resp.Body.Close(); err != nil {
								t.Error(err)
							}
							if len(b) != 0 {
								t.Errorf("got body %q, want none", b)
							}
							if got := resp.Header.Get("Content-Encoding") != ""; got != line.wantEncoding {
								t.Errorf("Content-Encoding kept = %t, want %t", got, line.wantEncoding)
							}
						})
					}
				}
			})
		})

		t.Run("error", func(t *testing.T) {
			t.Parallel()
			t.Run("bad URL", func(t *testing.T) {
				t.Parallel()
				c := http.Client{Transport: &roundtrippers.AcceptCompressed{Transport: http.DefaultTransport}}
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

			t.Run("short body", func(t *testing.T) {
				t.Parallel()
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if !acceptCompressed(r, "zstd") {
						http.Error(w, "sorry, I only talk zstd", http.StatusBadRequest)
						return
					}
					w.Header().Set("Content-Encoding", "zstd")
					w.Header().Set("Content-Length", "1024")
					w.WriteHeader(http.StatusOK)
					c, err := zstd.NewWriter(w)
					if err != nil {
						http.Error(w, err.Error(), http.StatusInternalServerError)
						return
					}
					_, _ = c.Write([]byte("too short"))
					if err = c.Close(); err != nil {
						http.Error(w, err.Error(), http.StatusInternalServerError)
						return
					}
				}))
				t.Cleanup(ts.Close)
				c := http.Client{Transport: &roundtrippers.AcceptCompressed{Transport: http.DefaultTransport}}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL, http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := c.Do(req)
				if resp == nil || err != nil {
					t.Fatal(resp, err)
				}
				b, err := io.ReadAll(resp.Body)
				// BUG: Should be io.ErrUnexpectedEOF.
				if err != nil {
					t.Fatal(err)
				}
				if err = resp.Body.Close(); err != nil {
					t.Fatal(err)
				}
				if s := string(b); s != "too short" {
					t.Fatal(s)
				}
			})

			t.Run("unknown encoding", func(t *testing.T) {
				t.Parallel()
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Encoding", "new_quantum_compression")
					_, _ = w.Write([]byte("excellent"))
				}))
				t.Cleanup(ts.Close)

				c := http.Client{Transport: &roundtrippers.AcceptCompressed{Transport: http.DefaultTransport}}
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
					t.Fatal(resp, err)
				}
			})
		})
	})

	t.Run("Unwrap", func(t *testing.T) {
		t.Parallel()
		var r http.RoundTripper = &roundtrippers.AcceptCompressed{Transport: http.DefaultTransport}
		u, ok := r.(roundtrippers.Unwrapper)
		if !ok || u.Unwrap() != http.DefaultTransport {
			t.Fatal("unexpected")
		}
	})
}
