// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Log HTTP requests and responses.

package roundtrippers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// Log is a [http.RoundTripper] that logs each request and response via slog.
// It defaults to [slog.LevelInfo] level unless an error is returned from the
// roundtripper, then the final log is logged at error level.
//
// It redacts the password in the URL, but not secrets in the query string. It does not log the traffic that
// follows a protocol upgrade.
type Log struct {
	Transport           http.RoundTripper
	Logger              *slog.Logger
	Level               slog.Level
	IncludeResponseBody bool

	_ struct{}
}

// RoundTrip implements [http.RoundTripper].
func (l *Log) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	rid := req.Header.Get("X-Request-ID")
	if rid == "" {
		closeBody(req)
		return nil, errors.New("roundtrippers.Log requires roundtrippers.RequestID")
	}
	start := time.Now()
	ll := l.Logger.With("id", rid)
	ll.Log(ctx, l.Level, "http", "url", req.URL.Redacted(), "method", req.Method, "Content-Encoding", req.Header.Get("Content-Encoding"))
	resp, err := l.Transport.RoundTrip(req)
	if err != nil {
		ll.ErrorContext(ctx, "http", "dur", time.Since(start), "err", err)
	} else {
		ce := resp.Header.Get("Content-Encoding")
		cl := resp.Header.Get("Content-Length")
		ct := resp.Header.Get("Content-Type")
		ll.Log(ctx, l.Level, "http", "dur", time.Since(start), "status", resp.StatusCode, "Content-Encoding", ce, "Content-Length", cl, "Content-Type", ct)
		// The body of a protocol upgrade is the connection, which the caller also writes to. Do not hide that.
		if resp.StatusCode != http.StatusSwitchingProtocols {
			resp.Body = &logBody{
				body:                resp.Body,
				ctx:                 ctx,
				l:                   ll,
				start:               start,
				level:               l.Level,
				includeResponseBody: l.IncludeResponseBody,
			}
		}
	}
	return resp, err
}

func (l *Log) Unwrap() http.RoundTripper {
	return l.Transport
}

// CloseIdleConnections implements the interface used by [http.Client.CloseIdleConnections].
func (l *Log) CloseIdleConnections() {
	closeIdleConnections(l.Transport)
}

//

type logBody struct {
	body                io.ReadCloser
	ctx                 context.Context
	l                   *slog.Logger
	start               time.Time
	level               slog.Level
	includeResponseBody bool
	content             bytes.Buffer
	responseSize        int64
	err                 error

	once     sync.Once
	closeErr error
}

func (l *logBody) Read(p []byte) (int, error) {
	n, err := l.body.Read(p)
	if n > 0 {
		if l.includeResponseBody {
			_, _ = l.content.Write(p[:n])
		} else {
			l.responseSize += int64(n)
		}
	}
	if err != nil && err != io.EOF && l.err == nil {
		l.err = err
	}
	return n, err
}

// Close logs the final record once. Closing a response body more than once is common.
func (l *logBody) Close() error {
	l.once.Do(func() {
		l.closeErr = l.body.Close()
		if l.closeErr != nil && l.err == nil {
			l.err = l.closeErr
		}
		level := l.level
		if l.err != nil {
			level = slog.LevelError
		}
		if l.includeResponseBody {
			l.l.Log(l.ctx, level, "http", "dur", time.Since(l.start), "body", l.content.String(), "err", l.err)
		} else {
			l.l.Log(l.ctx, level, "http", "dur", time.Since(l.start), "size", l.responseSize, "err", l.err)
		}
	})
	return l.closeErr
}
