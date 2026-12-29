package store

// Clean-room tests of which endpoints the S3 client takes, issue #258, written
// without reading the implementation, from
// docs/adr/0076-a-flag-for-the-store-needs-an-s3-bucket-and-an-endpoint-names-only-a-server.md:
// section 2, and tests E1 to E4 of section 5. E5 is in
// s3_endpoint_slash_test.go.
//
// Nothing here sends a request: NewS3 sends none (ADR 0036 section 3).

import (
	"errors"
	"net/url"
	"testing"
)

// The two texts of ADR 0076 section 2.
const (
	ep76User = `holds "@": strata takes no user name or password in the URL, only credentials in the environment`
	ep76Form = "is not of the form http://HOST[:PORT] or https://HOST[:PORT]"
)

// TestParseEndpointAccepts is E1 of ADR 0076: the result has only the scheme, in
// lower case, and the host with its port.
func TestParseEndpointAccepts(t *testing.T) {
	for _, tc := range []struct{ endpoint, scheme, host string }{
		{"https://s3.example.net", "https", "s3.example.net"},
		{"http://127.0.0.1:9000", "http", "127.0.0.1:9000"},
		{"http://[::1]:9000", "http", "[::1]:9000"},
		{"HTTPS://s3.example.net", "https", "s3.example.net"},
		{"https://s3.example.net/", "https", "s3.example.net"},
	} {
		got, err := ParseEndpoint(tc.endpoint)
		if err != nil || got == nil {
			t.Errorf("ParseEndpoint(%q) = %v, %v, want a server and no error (ADR 0076 section 2)", tc.endpoint, got, err)
			continue
		}
		if want := (url.URL{Scheme: tc.scheme, Host: tc.host}); *got != want {
			t.Errorf("ParseEndpoint(%q) = %#v, want only Scheme and Host set, %#v (ADR 0076 section 2)", tc.endpoint, *got, want)
		}
	}
}

// ep76WantRefused requires a nil result and exactly the error want for each
// endpoint, with exactly text.
func ep76WantRefused(t *testing.T, endpoints []string, want error, text string) {
	t.Helper()
	if want.Error() != text {
		t.Errorf("the text of the error\n  got  %s\n  want %s\n(ADR 0076 section 2)", want.Error(), text)
	}
	for _, endpoint := range endpoints {
		got, err := ParseEndpoint(endpoint)
		if got != nil {
			t.Errorf("ParseEndpoint(%q) = %v, want nil (ADR 0076 section 2)", endpoint, got)
		}
		if err != want {
			t.Errorf("ParseEndpoint(%q) error = %v, want exactly the value %q, not wrapped (ADR 0076 section 2)", endpoint, err, text)
		}
	}
}

// TestParseEndpointRefusesAUser is E2 of ADR 0076: "@" anywhere is judged first,
// on the value as text, so that a password never reaches url.Parse.
func TestParseEndpointRefusesAUser(t *testing.T) {
	ep76WantRefused(t, []string{
		"https://user:secret@s3.example.net",
		"https://user@s3.example.net",
		"https://s3.example.net/@",
		"user:sec%zz@s3.example.net",
		"https://user:sec\x01ret@s3.example.net",
	}, ErrEndpointUser, ep76User)
}

// TestParseEndpointRefusesAnotherForm is E3 of ADR 0076: each case of the second
// row of section 2.
func TestParseEndpointRefusesAnotherForm(t *testing.T) {
	ep76WantRefused(t, []string{
		"",
		"s3.example.net",
		"s3.example.net:9000",
		"127.0.0.1:9000",
		"//s3.example.net",
		"ftp://s3.example.net",
		"s3://b",
		"https:s3.example.net",
		"https://",
		"https://:9000",
		"https://s3.example.net/b",
		"https://s3.example.net//",
		"https://s3.example.net?",
		"https://s3.example.net?x=1",
		"https://s3.example.net#",
		"https://s3.example.net:port",
		" https://s3.example.net",
		"https://s3.example.net\x7f",
	}, ErrEndpointForm, ep76Form)
}

// ep76NewS3 calls NewS3 for the bucket b, with everything but the endpoint and
// the region sound.
func ep76NewS3(endpoint, region string) (*S3, error) {
	return NewS3(S3Config{
		Endpoint: endpoint,
		Bucket:   "b",
		Region:   region,
		Creds:    Credentials{AccessKeyID: erAccessKey, SecretAccessKey: erSecretKey},
	})
}

// TestNewS3RefusesAnEndpoint is E4 of ADR 0076: NewS3 follows the same rule, with
// an exact text that holds no part of the value.
func TestNewS3RefusesAnEndpoint(t *testing.T) {
	for _, tc := range []struct {
		endpoint string
		is, not  error
		text     string
		absent   []string
	}{
		{"https://user:secret@s3.example.net", ErrEndpointUser, ErrEndpointForm, ep76User, []string{"secret", "s3.example.net"}},
		{"https://s3.example.net/b", ErrEndpointForm, ErrEndpointUser, ep76Form, []string{"s3.example.net", "/b"}},
	} {
		s, err := ep76NewS3(tc.endpoint, "us-east-1")
		if s != nil {
			t.Errorf("NewS3 with the endpoint %q gave a client, want nil (ADR 0076 section 2)", tc.endpoint)
		}
		if err == nil {
			t.Errorf("NewS3 with the endpoint %q gave no error, want a refusal (ADR 0076 section 2)", tc.endpoint)
			continue
		}
		if want := "store: the endpoint " + tc.text; err.Error() != want {
			t.Errorf("NewS3 with the endpoint %q error\n  got  %s\n  want %s\n(ADR 0076 section 2)", tc.endpoint, err.Error(), want)
		}
		if !errors.Is(err, tc.is) || errors.Is(err, tc.not) {
			t.Errorf("NewS3 with the endpoint %q error %q, want it to match %q alone with errors.Is (ADR 0076 section 2)", tc.endpoint,
				err.Error(), tc.is)
		}
		erCheckAbsent(t, err.Error(), tc.absent)
	}
}

// TestNewS3RefusesARegionThatGivesNoServer is E4 of ADR 0076 for the endpoint that
// NewS3 makes from the region.
func TestNewS3RefusesARegionThatGivesNoServer(t *testing.T) {
	const want = `store: region "a/b" gives an endpoint that is not of the form http://HOST[:PORT] or https://HOST[:PORT]`
	s, err := ep76NewS3("", "a/b")
	if s != nil {
		t.Errorf("NewS3 with the region a/b gave a client, want nil (ADR 0076 section 2)")
	}
	if err == nil {
		t.Fatalf("NewS3 with the region a/b gave no error, want a refusal (ADR 0076 section 2)")
	}
	if err.Error() != want {
		t.Errorf("NewS3 with the region a/b error\n  got  %s\n  want %s\n(ADR 0076 section 2)", err.Error(), want)
	}
	if !errors.Is(err, ErrEndpointForm) || errors.Is(err, ErrEndpointUser) {
		t.Errorf("NewS3 with the region a/b error %q, want it to match ErrEndpointForm alone with errors.Is (ADR 0076 section 2)", err.Error())
	}
}
