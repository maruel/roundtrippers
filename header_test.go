// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Test configured HTTP request headers.

package roundtrippers_test

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/maruel/roundtrippers"
)

func TestHeader(t *testing.T) {
	t.Parallel()
	t.Run("RoundTrip", func(t *testing.T) {
		t.Parallel()
		data := []struct {
			name             string
			urls             []string
			allowCrossDomain bool
			want             []string
		}{
			{"same origin", []string{"https://a.com/1", "https://A.com:443/2"}, false, []string{"secret", "secret"}},
			{"plain HTTP", []string{"https://a.com/", "http://a.com/"}, false, []string{"secret", ""}},
			{"upgrade to HTTPS", []string{"http://a.com/", "https://a.com/"}, false, []string{"secret", ""}},
			{"other port", []string{"https://a.com/", "https://a.com:8443/"}, false, []string{"secret", ""}},
			{"subdomain", []string{"https://a.com/", "https://b.a.com/"}, false, []string{"secret", ""}},
			{"other domain", []string{"https://a.com/", "https://b.com/"}, false, []string{"secret", ""}},
			{"and back", []string{"https://a.com/", "https://b.com/", "https://a.com/2"}, false, []string{"secret", "", ""}},
			{"allowed", []string{"https://a.com/", "https://b.com/"}, true, []string{"secret", "secret"}},
		}
		for _, line := range data {
			t.Run(line.name, func(t *testing.T) {
				t.Parallel()
				r := &redirects{urls: line.urls[1:]}
				c := http.Client{Transport: &roundtrippers.Header{
					Transport:        r,
					Header:           http.Header{"Private-Token": {"secret"}, "X-Removed": nil},
					AllowCrossDomain: line.allowCrossDomain,
				}}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, line.urls[0], http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("X-Removed", "value")
				resp, err := c.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				if err = resp.Body.Close(); err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, h := range r.got {
					got = append(got, h.Get("Private-Token"))
					if h.Get("X-Removed") != "" {
						t.Error("X-Removed was sent")
					}
				}
				if !slices.Equal(got, line.want) {
					t.Fatalf("got tokens %q, want %q", got, line.want)
				}
			})
		}
	})

	t.Run("Unwrap", func(t *testing.T) {
		t.Parallel()
		var r http.RoundTripper = &roundtrippers.Header{Transport: http.DefaultTransport}
		u, ok := r.(roundtrippers.Unwrapper)
		if !ok || u.Unwrap() != http.DefaultTransport {
			t.Fatal("unexpected")
		}
	})
}

//

// redirects to each of urls in turn, then returns HTTP 200. It records the headers it receives.
type redirects struct {
	urls []string

	mu  sync.Mutex
	got []http.Header
}

func (r *redirects) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, req.Header)
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: req}
	if i := len(r.got) - 1; i < len(r.urls) {
		resp.StatusCode = http.StatusFound
		resp.Header.Set("Location", r.urls[i])
	}
	return resp, nil
}
