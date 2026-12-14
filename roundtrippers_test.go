// Copyright 2026 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Test contracts shared by all the transports.

package roundtrippers_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/maruel/roundtrippers"
)

// TestRoundTripper tests the http.RoundTripper contract that every transport must preserve.
func TestRoundTripper(t *testing.T) {
	t.Parallel()
	t.Run("protocol upgrade", func(t *testing.T) {
		t.Parallel()
		c := make(chan roundtrippers.Record, 1)
		for name, rt := range wrapAll(&upgradeTransport{}, c) {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.com", http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := (&http.Client{Transport: rt}).Do(req)
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := resp.Body.(io.ReadWriteCloser); !ok {
					t.Errorf("body %T is not writable", resp.Body)
				}
				if name == "Capture" {
					// The record must not wait for the connection to close.
					if len(c) != 1 {
						t.Fatalf("got %d records, want 1", len(c))
					}
					if r := <-c; r.Response.StatusCode != http.StatusSwitchingProtocols || r.Response.Body != http.NoBody {
						t.Errorf("got record %+v, want a 101 response without a body", r.Response)
					}
				}
				if err := resp.Body.Close(); err != nil {
					t.Error(err)
				}
			})
		}
	})

	t.Run("response body closed twice", func(t *testing.T) {
		t.Parallel()
		closeTwice := func(t *testing.T, rt http.RoundTripper) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.com", http.NoBody)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := (&http.Client{Transport: rt}).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := resp.Body.Close(); err != nil {
					t.Fatal(err)
				}
			}
		}

		t.Run("Capture", func(t *testing.T) {
			t.Parallel()
			c := make(chan roundtrippers.Record, 2)
			closeTwice(t, &roundtrippers.Capture{Transport: &sinkTransport{}, C: c})
			if len(c) != 1 {
				t.Fatalf("got %d records, want 1", len(c))
			}
		})

		t.Run("Log", func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			closeTwice(t, &roundtrippers.RequestID{Transport: &roundtrippers.Log{
				Transport: &sinkTransport{},
				Logger:    slog.New(slog.NewJSONHandler(&buf, nil)),
			}})
			// The request, the response and the closed body.
			if got := len(decodeLogs(t, &buf)); got != 3 {
				t.Fatalf("got %d records, want 3", got)
			}
		})
	})

	t.Run("CloseIdleConnections", func(t *testing.T) {
		t.Parallel()
		for _, name := range slices.Sorted(maps.Keys(wrapAll(nil, nil))) {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				s := &idleSpy{}
				// unwrapOnly stands for a third party transport.
				c := http.Client{Transport: wrapAll(&unwrapOnly{s}, nil)[name]}
				c.CloseIdleConnections()
				if s.closed != 1 {
					t.Fatalf("closed idle connections %d times, want 1", s.closed)
				}
			})
		}
	})

	t.Run("closes the request body", func(t *testing.T) {
		t.Parallel()
		post := func(ctx context.Context, t *testing.T, rt http.RoundTripper) error {
			body := &closeSpy{Reader: strings.NewReader("hello")}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://example.com", body)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := rt.RoundTrip(req)
			if resp != nil {
				if err := resp.Body.Close(); err != nil {
					t.Error(err)
				}
			}
			if !body.closed.Load() {
				t.Error("the request body was not closed")
			}
			return err
		}

		t.Run("valid", func(t *testing.T) {
			t.Parallel()
			for name, rt := range wrapAll(&sinkTransport{}, make(chan roundtrippers.Record, 1)) {
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					if err := post(t.Context(), t, rt); err != nil {
						t.Fatal(err)
					}
				})
			}
		})

		t.Run("error", func(t *testing.T) {
			t.Parallel()
			s := &sinkTransport{}
			canceled, cancel := context.WithCancel(t.Context())
			cancel()
			throttle := &roundtrippers.Throttle{Transport: s, QPS: 1}
			if err := post(t.Context(), t, throttle); err != nil {
				t.Fatal(err)
			}
			data := []struct {
				name string
				ctx  context.Context
				rt   http.RoundTripper
			}{
				{"Log without request ID", t.Context(), &roundtrippers.Log{Transport: s}},
				{"PostCompressed without encoding", t.Context(), &roundtrippers.PostCompressed{Transport: s}},
				{"PostCompressed with invalid encoding", t.Context(), &roundtrippers.PostCompressed{Transport: s, Encoding: "invalid"}},
				{"Throttle canceled", canceled, throttle},
			}
			for _, line := range data {
				t.Run(line.name, func(t *testing.T) {
					t.Parallel()
					if err := post(line.ctx, t, line.rt); err == nil {
						t.Fatal("expected an error")
					}
				})
			}
		})
	})
}

//

// sinkTransport reads and closes the request body, then returns HTTP 200.
type sinkTransport struct{}

func (*sinkTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		if _, err := io.Copy(io.Discard, req.Body); err != nil {
			return nil, err
		}
		if err := req.Body.Close(); err != nil {
			return nil, err
		}
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
}

// idleSpy counts the calls to CloseIdleConnections.
type idleSpy struct {
	sinkTransport

	closed int
}

func (i *idleSpy) CloseIdleConnections() {
	i.closed++
}

// unwrapOnly implements Unwrapper but not CloseIdleConnections.
type unwrapOnly struct {
	rt http.RoundTripper
}

func (u *unwrapOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	return u.rt.RoundTrip(req)
}

func (u *unwrapOnly) Unwrap() http.RoundTripper {
	return u.rt
}

// closeSpy is a request body that records that it was closed.
type closeSpy struct {
	io.Reader

	closed atomic.Bool
}

func (c *closeSpy) Close() error {
	c.closed.Store(true)
	return nil
}

// wrapAll wraps rt with each of the transports.
func wrapAll(rt http.RoundTripper, c chan<- roundtrippers.Record) map[string]http.RoundTripper {
	return map[string]http.RoundTripper{
		"AcceptCompressed": &roundtrippers.AcceptCompressed{Transport: rt},
		"Capture":          &roundtrippers.Capture{Transport: rt, C: c},
		"Header":           &roundtrippers.Header{Transport: rt},
		"Log": &roundtrippers.RequestID{
			Transport: &roundtrippers.Log{Transport: rt, Logger: slog.New(slog.DiscardHandler)},
		},
		"PostCompressed": &roundtrippers.PostCompressed{Transport: rt, Encoding: "gzip"},
		"Retry":          &roundtrippers.Retry{Transport: rt},
		"Throttle":       &roundtrippers.Throttle{Transport: rt, QPS: 1},
	}
}

// upgradeTransport accepts a protocol upgrade.
type upgradeTransport struct{}

func (*upgradeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusSwitchingProtocols, Header: http.Header{}, Body: &conn{}, Request: req}, nil
}

// conn is an upgraded connection without traffic.
type conn struct{}

func (*conn) Read([]byte) (int, error)    { return 0, io.EOF }
func (*conn) Write(p []byte) (int, error) { return len(p), nil }
func (*conn) Close() error                { return nil }
