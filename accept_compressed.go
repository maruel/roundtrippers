// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Negotiate and decode compressed HTTP responses.

package roundtrippers

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

// AcceptCompressed empowers the client to accept zstd, br and gzip compressed responses.
type AcceptCompressed struct {
	Transport http.RoundTripper

	_ struct{}
}

// RoundTrip implements [http.RoundTripper].
func (a *AcceptCompressed) RoundTrip(req *http.Request) (*http.Response, error) {
	// The standard library includes gzip. Disable transparent compression and
	// add br and zstd. Tell the server we prefer zstd.
	req = req.Clone(req.Context())
	req.Header.Set("Accept-Encoding", "zstd, br, gzip")
	resp, err := a.Transport.RoundTrip(req)
	// The headers of a response without a body describe the body that GET would return. Keep them, like stdlib.
	if resp != nil && hasBody(req, resp) {
		// TODO: Handle "Content-Length" the same way stdlib does.
		switch ce := resp.Header.Get("Content-Encoding"); ce {
		case "br":
			src := &countReader{r: resp.Body}
			resp.Body = &body{r: &brotliReader{r: brotli.NewReader(src), src: src}, c: []io.Closer{resp.Body}}
			resp.Header.Del("Content-Encoding")
			resp.Header.Del("Content-Length")
			resp.ContentLength = -1
			resp.Uncompressed = true
		case "gzip":
			// io.EOF means that the body is empty. The length is not known in advance when it is chunked.
			if gz, err2 := gzip.NewReader(resp.Body); err2 == nil {
				resp.Body = &body{r: gz, c: []io.Closer{resp.Body, gz}}
			} else if !errors.Is(err2, io.EOF) {
				_ = resp.Body.Close()
				return nil, errors.Join(err2, err)
			}
			resp.Header.Del("Content-Encoding")
			resp.Header.Del("Content-Length")
			resp.ContentLength = -1
			resp.Uncompressed = true
		case "zstd":
			zs, err2 := zstd.NewReader(resp.Body)
			if err2 != nil {
				_ = resp.Body.Close()
				return nil, errors.Join(err2, err)
			}
			resp.Body = &body{r: zs, c: []io.Closer{resp.Body, &adapter{zs}}}
			resp.Header.Del("Content-Encoding")
			resp.Header.Del("Content-Length")
			resp.ContentLength = -1
			resp.Uncompressed = true
		case "", "identity":
		default:
			_ = resp.Body.Close()
			return nil, fmt.Errorf("unsupported Content-Encoding %q", ce)
		}
	}
	return resp, err
}

func (a *AcceptCompressed) Unwrap() http.RoundTripper {
	return a.Transport
}

// CloseIdleConnections implements the interface used by [http.Client.CloseIdleConnections].
func (a *AcceptCompressed) CloseIdleConnections() {
	closeIdleConnections(a.Transport)
}

//

// hasBody reports whether the response can have a body.
func hasBody(req *http.Request, resp *http.Response) bool {
	return req.Method != http.MethodHead && resp.ContentLength != 0 && resp.StatusCode >= 200 &&
		resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified
}

// brotliReader accepts an empty source as an empty body, like gzip and zstd.
type brotliReader struct {
	r   *brotli.Reader
	src *countReader
}

func (b *brotliReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if errors.Is(err, io.ErrUnexpectedEOF) && b.src.n == 0 {
		err = io.EOF
	}
	return n, err
}

// countReader counts the bytes read.
type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

type adapter struct {
	zs *zstd.Decoder
}

func (a *adapter) Close() error {
	// zstd.Decoder doesn't implement io.Closer. :/
	a.zs.Close()
	return nil
}

type body struct {
	r io.Reader
	c []io.Closer
}

func (b *body) Read(p []byte) (n int, err error) {
	return b.r.Read(p)
}

func (b *body) Close() error {
	var errs []error
	// Close in reverse order.
	for _, v := range slices.Backward(b.c) {
		if err := v.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
