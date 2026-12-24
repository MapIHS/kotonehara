package httpclient

import (
	"net/http"
	"net/url"
	"os"
	"strings"
)

// WithHararestKey makes c send HARAREST_API_KEY as X-API-Key to the
// BASEAPI_URL origin. Use it only for clients dedicated to Hararest: New's
// plain *http.Transport is what .fetch relies on to pin public addresses, so
// .fetch adds the key after pinning.
func WithHararestKey(c *Client) *Client {
	return WithAPIKey(c, os.Getenv("BASEAPI_URL"), os.Getenv("HARAREST_API_KEY"))
}

// IsHararest reports whether u is on the Hararest API: the same scheme, host,
// and port as BASEAPI_URL, where WithHararestKey sends the key.
func IsHararest(u *url.URL) bool {
	base, err := url.Parse(strings.TrimSpace(os.Getenv("BASEAPI_URL")))
	return err == nil && base.Host != "" && sameOrigin(u, base)
}

// WithAPIKey makes c send key as X-API-Key to the origin of baseURL and to no
// other host. An empty key leaves c unchanged.
func WithAPIKey(c *Client, baseURL, key string) *Client {
	return WithHeaders(c, baseURL, map[string]string{"X-API-Key": key})
}

// WithHeaders makes c send headers to the origin of baseURL and to no other
// host. If any value is empty c stays unchanged.
func WithHeaders(c *Client, baseURL string, headers map[string]string) *Client {
	c.HTTP.Transport = withHeaders(c.HTTP.Transport, baseURL, headers)
	return c
}

// originHeaderTransport adds credentials to requests for one origin only.
// Clients also reach other hosts (third-party media, presigned storage URLs),
// and each redirect hop passes through RoundTrip again, so they never follow.
type originHeaderTransport struct {
	base    http.RoundTripper
	origin  *url.URL
	headers map[string]string
}

func withHeaders(base http.RoundTripper, baseURL string, headers map[string]string) http.RoundTripper {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if len(headers) == 0 || err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return base
	}
	trimmed := make(map[string]string, len(headers))
	for name, value := range headers {
		if trimmed[name] = strings.TrimSpace(value); trimmed[name] == "" {
			return base
		}
	}
	return &originHeaderTransport{base: base, origin: u, headers: trimmed}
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

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && originHost(a) == originHost(b)
}

func (t *originHeaderTransport) matches(u *url.URL) bool { return sameOrigin(u, t.origin) }

func (t *originHeaderTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.matches(req.URL) {
		return t.base.RoundTrip(req)
	}
	// A RoundTripper must not modify the caller's request.
	clone := req.Clone(req.Context())
	for name, value := range t.headers {
		clone.Header.Set(name, value)
	}
	return t.base.RoundTrip(clone)
}
