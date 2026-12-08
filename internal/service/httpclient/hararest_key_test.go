package httpclient

import (
	"net/http"
	"net/http/httptest"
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
	transport := withHararestKey(http.DefaultTransport, "https://API.Example.com/", testKey).(*hararestKeyTransport)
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
	if withHararestKey(base, "https://api.example.com", "") != base {
		t.Fatal("transport wrapped without a key")
	}
	if withHararestKey(base, "", testKey) != base {
		t.Fatal("transport wrapped without a base URL")
	}
	if withHararestKey(base, "not a url", testKey) != base {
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
