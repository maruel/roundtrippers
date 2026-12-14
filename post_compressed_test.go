// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Test compressed HTTP request bodies.

package roundtrippers_test

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
	"github.com/maruel/roundtrippers"
)

func TestPostCompressed(t *testing.T) {
	t.Parallel()
	t.Run("RoundTrip", func(t *testing.T) {
		t.Parallel()
		t.Run("valid", func(t *testing.T) {
			t.Parallel()
			t.Run("get", func(t *testing.T) {
				t.Parallel()
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = w.Write([]byte("world"))
				}))
				t.Cleanup(ts.Close)
				c := http.Client{Transport: &roundtrippers.PostCompressed{Transport: http.DefaultTransport, Encoding: "gzip"}}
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
				if s := string(b); s != "world" {
					t.Fatalf("want \"world\", got %q", s)
				}
			})

			t.Run("encodings", func(t *testing.T) {
				t.Parallel()
				data := []struct {
					algo   string
					decomp func(t *testing.T, r io.Reader) []byte
				}{
					{"gzip", decompGZIP},
					{"br", decompBR},
					{"zstd", decompZSTD},
				}
				for _, line := range data {
					t.Run(line.algo, func(t *testing.T) {
						t.Parallel()
						ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							if ce := r.Header.Get("Content-Encoding"); ce != line.algo {
								t.Error(ce)
								return
							}
							if s := string(line.decomp(t, r.Body)); s != "hello" {
								t.Errorf("want \"hello\", got %q", s)
								return
							}
							w.WriteHeader(http.StatusOK)
							_, _ = w.Write([]byte("world"))
						}))
						t.Cleanup(ts.Close)
						c := http.Client{Transport: &roundtrippers.PostCompressed{Transport: http.DefaultTransport, Encoding: line.algo}}
						req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, strings.NewReader("hello"))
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
						if s := string(b); s != "world" {
							t.Fatalf("want \"world\", got %q", s)
						}
					})
				}
			})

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
							if ce := r.Header.Get("Content-Encoding"); ce != "zstd" {
								t.Error(ce)
								return
							}
							if s := string(decompZSTD(t, r.Body)); s != "hello" {
								t.Errorf("want \"hello\", got %q", s)
								return
							}
							w.WriteHeader(http.StatusOK)
							_, _ = w.Write([]byte("world"))
						}))
						t.Cleanup(ts.Close)
						c := http.Client{Transport: &roundtrippers.PostCompressed{Transport: http.DefaultTransport, Encoding: "zstd"}}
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
						wantBody, wantCount := "world", int64(2)
						if !line.hasGetBody {
							wantBody, wantCount = "", 1
						}
						if s := string(b); s != wantBody {
							t.Fatalf("want %q, got %q", wantBody, s)
						}
						if v := count.Load(); v != wantCount {
							t.Fatalf("expected %d requests, got %d", wantCount, v)
						}
					})
				}
			})
		})

		t.Run("error", func(t *testing.T) {
			t.Parallel()
			t.Run("bad URL", func(t *testing.T) {
				t.Parallel()
				c := http.Client{Transport: &roundtrippers.PostCompressed{Transport: http.DefaultTransport, Encoding: "bad"}}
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

			t.Run("missing encoding", func(t *testing.T) {
				t.Parallel()
				c := http.Client{Transport: &roundtrippers.PostCompressed{Transport: http.DefaultTransport, Encoding: ""}}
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
		})
	})

	t.Run("Unwrap", func(t *testing.T) {
		t.Parallel()
		var r http.RoundTripper = &roundtrippers.PostCompressed{Transport: http.DefaultTransport}
		u, ok := r.(roundtrippers.Unwrapper)
		if !ok || u.Unwrap() != http.DefaultTransport {
			t.Fatal("unexpected")
		}
	})
}

//

func decompGZIP(t *testing.T, r io.Reader) []byte {
	gz, err := gzip.NewReader(r)
	if err != nil {
		t.Error(err)
		return nil
	}
	b, err := io.ReadAll(gz)
	if err != nil {
		t.Error(err)
	}
	if err = gz.Close(); err != nil {
		t.Error(err)
	}
	return b
}

func decompBR(t *testing.T, r io.Reader) []byte {
	br := brotli.NewReader(r)
	b, err := io.ReadAll(br)
	if err != nil {
		t.Error(err, b)
	}
	return b
}

func decompZSTD(t *testing.T, r io.Reader) []byte {
	zs, err := zstd.NewReader(r)
	if err != nil {
		t.Error(err)
		return nil
	}
	b, err := io.ReadAll(zs)
	if err != nil {
		t.Error(err, b)
	}
	zs.Close()
	return b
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
