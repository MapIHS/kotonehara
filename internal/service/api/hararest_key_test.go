package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientSendsHararestKey(t *testing.T) {
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-API-Key")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	t.Setenv("BASEAPI_URL", server.URL+"/")
	t.Setenv("HARAREST_API_KEY", "0123456789abcdef0123456789abcdef")

	resp, err := New(server.URL, 5*time.Second).HTTP.Get(server.URL + "/api/jobs/x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("X-API-Key = %q", got)
	}
}
