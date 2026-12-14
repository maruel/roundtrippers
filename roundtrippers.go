// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Compose HTTP transports with reusable request and response middleware.

// Package roundtrippers is a collection of high quality [http.RoundTripper] to
// augment your [http.Client].
package roundtrippers

import (
	"bytes"
	"io"
	"net/http"
)

// Unwrapper enables users to get the underlying transport when wrapped with a middleware.
type Unwrapper interface {
	Unwrap() http.RoundTripper
}

// Unwrap returns the root underlying transport if the RoundTripper implements Unwrapper.
// Otherwise, it returns the RoundTripper itself.
func Unwrap(rt http.RoundTripper) http.RoundTripper {
	if unwrapper, ok := rt.(Unwrapper); ok {
		return Unwrap(unwrapper.Unwrap())
	}
	return rt
}

// closeIdleConnections closes the idle connections of the first transport in the chain that supports it.
func closeIdleConnections(rt http.RoundTripper) {
	switch rt := rt.(type) {
	case interface{ CloseIdleConnections() }:
		rt.CloseIdleConnections()
	case Unwrapper:
		closeIdleConnections(rt.Unwrap())
	}
}

// closeBody closes the request body. [http.RoundTripper] requires it even when the request is not sent.
func closeBody(req *http.Request) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
}

// cloneRequestWithBody clones the request and ensures the http.Request has a GetBody if Body is set.
func cloneRequestWithBody(req *http.Request) (*http.Request, error) {
	req2 := req.Clone(req.Context())
	// See https://github.com/golang/go/issues/73439
	req2.GetBody = req.GetBody
	if req.Body != nil && req.Body != http.NoBody && req2.GetBody == nil {
		in, err := io.ReadAll(req.Body)
		// The transport only sees the copy, so close the original.
		if err2 := req.Body.Close(); err == nil {
			err = err2
		}
		if err != nil {
			return nil, err
		}
		req2.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewBuffer(in)), nil
		}
		req2.Body, _ = req2.GetBody()
	}
	return req2, nil
}
