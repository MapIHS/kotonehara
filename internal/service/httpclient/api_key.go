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
	return WithAPIKey(c, os.Getenv("BASEAPI_URL"), os.Getenv("HARAREST_API_KEY"))
}

// WithAPIKey makes c send key as X-API-Key to the origin of baseURL and to no
// other host. An empty key leaves c unchanged.
func WithAPIKey(c *Client, baseURL, key string) *Client {
	c.HTTP.Transport = withAPIKey(c.HTTP.Transport, baseURL, key)
	return c
}

// apiKeyTransport adds X-API-Key to requests for one origin only. Clients also
// reach other hosts (third-party media, presigned storage URLs), and each
// redirect hop passes through RoundTrip again, so the key never follows.
type apiKeyTransport struct {
	base         http.RoundTripper
	scheme, host string
	key          string
}

func withAPIKey(base http.RoundTripper, baseURL, key string) http.RoundTripper {
	key = strings.TrimSpace(key)
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if key == "" || err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return base
	}
	return &apiKeyTransport{base: base, scheme: u.Scheme, host: originHost(u), key: key}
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

func (t *apiKeyTransport) matches(u *url.URL) bool {
	return strings.EqualFold(u.Scheme, t.scheme) && originHost(u) == t.host
}

func (t *apiKeyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.matches(req.URL) {
		return t.base.RoundTrip(req)
	}
	// A RoundTripper must not modify the caller's request.
	clone := req.Clone(req.Context())
	clone.Header.Set("X-API-Key", t.key)
	return t.base.RoundTrip(clone)
}
