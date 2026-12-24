package httpclient

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

const testKey = "0123456789abcdef0123456789abcdef"

func keyRecorder(t *testing.T) (*httptest.Server, *string) {
	t.Helper()
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-API-Key")
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	return server, &got
}

func get(t *testing.T, client *Client, url string) {
	t.Helper()
	resp, err := client.HTTP.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestHararestKeySentOnlyToHararestOrigin(t *testing.T) {
	hararest, hararestKey := keyRecorder(t)
	other, otherKey := keyRecorder(t)
	t.Setenv("BASEAPI_URL", hararest.URL+"/")
	t.Setenv("HARAREST_API_KEY", testKey)

	// Hararest clients may also fetch third-party media URLs.
	client := WithHararestKey(New("", 5*time.Second))
	get(t, client, hararest.URL+"/api/jobs/x")
	if *hararestKey != testKey {
		t.Fatalf("Hararest request key = %q, want the configured key", *hararestKey)
	}
	get(t, client, other.URL+"/image.jpg")
	if *otherKey != "" {
		t.Fatalf("key leaked to another origin: %q", *otherKey)
	}
}

func TestHararestKeyNotForwardedAcrossRedirects(t *testing.T) {
	other, otherKey := keyRecorder(t)
	hararest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/elsewhere", http.StatusFound)
	}))
	defer hararest.Close()
	t.Setenv("BASEAPI_URL", hararest.URL)
	t.Setenv("HARAREST_API_KEY", testKey)

	get(t, WithHararestKey(New(hararest.URL, 5*time.Second)), hararest.URL+"/api/redirect")
	if *otherKey != "" {
		t.Fatalf("key followed a redirect to another origin: %q", *otherKey)
	}
}

func TestHararestKeyMatchesDefaultPortsAndCase(t *testing.T) {
	transport := withHeaders(http.DefaultTransport, "https://API.Example.com/", map[string]string{"X-API-Key": testKey}).(*originHeaderTransport)
	for _, url := range []string{"https://api.example.com/api/x", "https://api.example.com:443/api/x"} {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		if !transport.matches(req.URL) {
			t.Errorf("%s should match the Hararest origin", url)
		}
	}
	for _, url := range []string{"http://api.example.com/api/x", "https://api.example.com.evil.test/x", "https://api.example.com:8443/x"} {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		if transport.matches(req.URL) {
			t.Errorf("%s must not match the Hararest origin", url)
		}
	}
}

func TestHararestKeyDisabledWithoutConfiguration(t *testing.T) {
	base := http.DefaultTransport
	if withHeaders(base, "https://api.example.com", map[string]string{"X-API-Key": ""}) != base {
		t.Fatal("transport wrapped without a key")
	}
	if withHeaders(base, "", map[string]string{"X-API-Key": testKey}) != base {
		t.Fatal("transport wrapped without a base URL")
	}
	if withHeaders(base, "not a url", map[string]string{"X-API-Key": testKey}) != base {
		t.Fatal("transport wrapped with an invalid base URL")
	}
}

func TestSharedClientNeverCarriesTheKey(t *testing.T) {
	hararest, hararestKey := keyRecorder(t)
	t.Setenv("BASEAPI_URL", hararest.URL)
	t.Setenv("HARAREST_API_KEY", testKey)

	client := New("", 5*time.Second)
	// .fetch clones this *http.Transport to pin public addresses.
	if _, ok := client.HTTP.Transport.(*http.Transport); !ok {
		t.Fatalf("New must keep a plain *http.Transport, got %T", client.HTTP.Transport)
	}
	get(t, client, hararest.URL+"/api/jobs/x")
	if *hararestKey != "" {
		t.Fatalf("general-purpose client sent the key: %q", *hararestKey)
	}
}

func TestHeadersSentOnlyToTheirOrigin(t *testing.T) {
	var foreign http.Header
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		foreign = r.Header.Clone()
	}))
	defer other.Close()
	var own http.Header
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		own = r.Header.Clone()
		if r.URL.Path == "/away" {
			http.Redirect(w, r, other.URL, http.StatusSeeOther)
		}
	}))
	defer service.Close()

	client := WithHeaders(New("", 5*time.Second), service.URL, map[string]string{"Modal-Key": "id", "Modal-Secret": testKey})
	get(t, client, service.URL+"/away")
	if own.Get("Modal-Key") != "id" || own.Get("Modal-Secret") != testKey {
		t.Fatalf("service did not get both headers: %v", own)
	}
	if foreign == nil || foreign.Get("Modal-Key") != "" || foreign.Get("Modal-Secret") != "" {
		t.Fatalf("headers followed a redirect: %v", foreign)
	}
}

func TestHeadersNeedEveryValue(t *testing.T) {
	client := New("", time.Second)
	before := client.HTTP.Transport
	WithHeaders(client, "https://api.example.com", map[string]string{"Modal-Key": "id", "Modal-Secret": " "})
	if client.HTTP.Transport != before {
		t.Fatal("transport wrapped although one header value is missing")
	}
}

func TestIsHararest(t *testing.T) {
	t.Setenv("BASEAPI_URL", " https://api.example.com/ ")
	for raw, want := range map[string]bool{
		"https://api.example.com/api/x":             true,
		"https://API.example.com:443/api/x":         true,
		"http://api.example.com/api/x":              false,
		"https://api.example.com:8443/api/x":        false,
		"https://api.example.com.evil.test/api/x":   false,
		"https://evil.test/https://api.example.com": false,
		"https://api.example.com@evil.test/api/x":   false,
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := IsHararest(u); got != want {
			t.Errorf("IsHararest(%s) = %t, want %t", raw, got, want)
		}
	}
	t.Setenv("BASEAPI_URL", "")
	if IsHararest(&url.URL{Path: "/api/x"}) {
		t.Error("nothing is on Hararest when no address is configured")
	}
}
