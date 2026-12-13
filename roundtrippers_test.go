// Copyright 2026 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Test contracts shared by all the transports.

package roundtrippers_test

import (
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/maruel/roundtrippers"
)

// TestRoundTripper tests the http.RoundTripper contract that every transport must preserve.
func TestRoundTripper(t *testing.T) {
	t.Run("protocol upgrade", func(t *testing.T) {
		c := make(chan roundtrippers.Record, 1)
		for name, rt := range wrapAll(&upgradeTransport{}, c) {
			t.Run(name, func(t *testing.T) {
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
				if err := resp.Body.Close(); err != nil {
					t.Error(err)
				}
			})
		}
		if len(c) != 1 {
			t.Fatalf("got %d records, want 1", len(c))
		}
		if r := <-c; r.Response.StatusCode != http.StatusSwitchingProtocols || r.Response.Body != http.NoBody {
			t.Fatalf("got record %+v, want a 101 response without a body", r.Response)
		}
	})
}

//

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
