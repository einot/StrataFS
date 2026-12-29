package store

import (
	"errors"
	"net/url"
	"strings"
)

// The two ways in which an endpoint is refused. Neither text holds any part of the endpoint.
var (
	ErrEndpointUser = errors.New(`holds "@": strata takes no user name or password in the URL, only credentials in the environment`)
	ErrEndpointForm = errors.New("is not of the form http://HOST[:PORT] or https://HOST[:PORT]")
)

// ParseEndpoint returns the server that endpoint names. Only Scheme and Host are set in the
// result. An error is exactly ErrEndpointUser or ErrEndpointForm, and the result is then nil.
//
// Spec: docs/adr/0076-a-flag-for-the-store-needs-an-s3-bucket-and-an-endpoint-names-only-a-server.md §2
func ParseEndpoint(endpoint string) (*url.URL, error) {
	// Judged on the text, so that a value with a password never reaches url.Parse.
	if strings.Contains(endpoint, "@") {
		return nil, ErrEndpointUser
	}
	// Also on the text, since url.Parse keeps no trace of a "#" that nothing follows.
	if strings.ContainsAny(endpoint, "?#") {
		return nil, ErrEndpointForm
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		// Not wrapped, because it holds the value.
		return nil, ErrEndpointForm
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, ErrEndpointForm
	}
	if u.Opaque != "" || u.Hostname() == "" || u.Path != "" && u.Path != "/" {
		return nil, ErrEndpointForm
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}
