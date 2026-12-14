// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Add configured headers to HTTP requests.

package roundtrippers

import (
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// Header is a [http.RoundTripper] that adds a set of headers to each request.
//
// It is useful to set the Authorization bearer token to all requests
// simultaneously on the client.
//
// It stops adding headers once a redirect leaves the origin (scheme, host and port) of the initial request, so that a
// redirect cannot send credentials to another scheme, host or port. This is stricter than [http.Client], which keeps
// sensitive headers on the same hostname over any scheme or port and on its subdomains. Headers are still removed.
type Header struct {
	Transport http.RoundTripper
	// Header is the headers to add or remove.
	// - A key with no value will remove the key from the HTTP request.
	// - A key with one value will reset the value for this key.
	// - A key with multiple values will append the values to the preexisting ones, if any.
	Header http.Header
	// AllowCrossDomain keeps adding headers after a redirect to another origin. Do not set it when Header contains
	// credentials.
	AllowCrossDomain bool

	_ struct{}
}

// RoundTrip implements [http.RoundTripper].
func (h *Header) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	removeOnly := !h.AllowCrossDomain && leftOrigin(req)
	for k, v := range h.Header {
		if removeOnly && len(v) != 0 {
			continue
		}
		switch len(v) {
		case 0:
			req.Header.Del(k)
		case 1:
			req.Header.Set(k, v[0])
		default:
			for _, vv := range v {
				req.Header.Add(k, vv)
			}
		}
	}
	return h.Transport.RoundTrip(req)
}

func (h *Header) Unwrap() http.RoundTripper {
	return h.Transport
}

// CloseIdleConnections implements the interface used by [http.Client.CloseIdleConnections].
func (h *Header) CloseIdleConnections() {
	closeIdleConnections(h.Transport)
}

//

// leftOrigin reports whether the redirects that led to req ever left the origin of the initial request.
func leftOrigin(req *http.Request) bool {
	origins := []string{origin(req.URL)}
	// [http.Client] sets Response to the redirect that caused the request.
	for req.Response != nil {
		if req = req.Response.Request; req == nil {
			// The initial request is unknown.
			return true
		}
		origins = append(origins, origin(req.URL))
	}
	initial := origins[len(origins)-1]
	return slices.ContainsFunc(origins, func(o string) bool { return o != initial })
}

// origin returns the scheme, host and port of u, with the scheme's default port made explicit.
func origin(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	switch {
	case port != "":
	case scheme == "http":
		port = "80"
	case scheme == "https":
		port = "443"
	}
	return scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}
