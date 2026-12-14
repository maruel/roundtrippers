// Copyright 2025 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Add configured headers to HTTP requests.

package roundtrippers

import (
	"net/http"
	"slices"
	"strings"
)

// Header is a [http.RoundTripper] that adds a set of headers to each request.
//
// It is useful to set the Authorization bearer token to all requests
// simultaneously on the client.
//
// Like [http.Client] does for sensitive headers, it stops adding headers once a redirect leaves the domain of the
// initial request and its subdomains, so that credentials are not sent to another host. Headers are still removed.
type Header struct {
	Transport http.RoundTripper
	// Header is the headers to add or remove.
	// - A key with no value will remove the key from the HTTP request.
	// - A key with one value will reset the value for this key.
	// - A key with multiple values will append the values to the preexisting ones, if any.
	Header http.Header
	// AllowCrossDomain keeps adding headers after a redirect to another domain. Do not set it when Header contains
	// credentials.
	AllowCrossDomain bool

	_ struct{}
}

// RoundTrip implements [http.RoundTripper].
func (h *Header) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	removeOnly := !h.AllowCrossDomain && leftDomain(req)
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

// leftDomain reports whether the redirects that led to req ever left the domain of the initial request.
func leftDomain(req *http.Request) bool {
	hosts := []string{strings.ToLower(req.URL.Hostname())}
	// [http.Client] sets Response to the redirect that caused the request.
	for req.Response != nil {
		if req = req.Response.Request; req == nil {
			// The initial request is unknown.
			return true
		}
		hosts = append(hosts, strings.ToLower(req.URL.Hostname()))
	}
	initial := hosts[len(hosts)-1]
	return slices.ContainsFunc(hosts, func(h string) bool {
		// An IPv6 zone could otherwise look like a subdomain.
		return h != initial && (strings.ContainsAny(h, ":%") || !strings.HasSuffix(h, "."+initial))
	})
}
