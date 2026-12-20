package httputil

import (
	"net/http"
	"net/url"
	"strings"
)

// PlainHTTPBearer reports whether apiKey must be sent by the transport rather
// than the openai-go SDK. Since v4 the SDK refuses to put a key on any request
// that is not HTTPS, so a keyed OpenAI-compatible endpoint reached over plain
// HTTP (an in-cluster LiteLLM, for one) could not be used at all. The operator
// chose http:// in the base URL; the key goes out the same way it did before.
func PlainHTTPBearer(baseURL, apiKey string) bool {
	if apiKey == "" {
		return false
	}
	u, err := url.Parse(baseURL)
	return err == nil && strings.EqualFold(u.Scheme, "http")
}

// WithBearer returns a copy of c whose transport sets "Authorization: Bearer
// apiKey" on requests that carry no Authorization header. c is not modified.
func WithBearer(c *http.Client, apiKey string) *http.Client {
	out := *c
	next := out.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	out.Transport = bearer{next: next, value: "Bearer " + apiKey}
	return &out
}

type bearer struct {
	next  http.RoundTripper
	value string
}

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("Authorization") != "" {
		return b.next.RoundTrip(req)
	}
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", b.value)
	return b.next.RoundTrip(req)
}
