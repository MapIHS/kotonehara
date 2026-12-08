package httpclient

import (
	"net/http"
	"net/url"
	"os"
	"strings"
)

// WithHararestKey makes c send HARAREST_API_KEY as X-API-Key to the
// BASEAPI_URL origin. Use it only for clients dedicated to Hararest: New's
// plain *http.Transport is what .fetch relies on to pin public addresses.
func WithHararestKey(c *Client) *Client {
	c.HTTP.Transport = withHararestKey(c.HTTP.Transport, os.Getenv("BASEAPI_URL"), os.Getenv("HARAREST_API_KEY"))
	return c
}

// hararestKeyTransport adds X-API-Key to requests for the Hararest origin only.
// Hararest clients also fetch third-party media URLs, and each redirect hop
// passes through RoundTrip again, so the key is never sent to another host.
type hararestKeyTransport struct {
	base         http.RoundTripper
	scheme, host string
	key          string
}

func withHararestKey(base http.RoundTripper, baseURL, key string) http.RoundTripper {
	key = strings.TrimSpace(key)
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if key == "" || err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return base
	}
	return &hararestKeyTransport{base: base, scheme: u.Scheme, host: originHost(u), key: key}
}

// originHost lowercases the host and drops the scheme's default port.
func originHost(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" || (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		return host
	}
	return host + ":" + port
}

func (t *hararestKeyTransport) matches(u *url.URL) bool {
	return strings.EqualFold(u.Scheme, t.scheme) && originHost(u) == t.host
}

func (t *hararestKeyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.matches(req.URL) {
		return t.base.RoundTrip(req)
	}
	// A RoundTripper must not modify the caller's request.
	clone := req.Clone(req.Context())
	clone.Header.Set("X-API-Key", t.key)
	return t.base.RoundTrip(clone)
}
