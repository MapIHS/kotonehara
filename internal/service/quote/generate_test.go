package quote

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MapIHS/kotonehara/internal/service/api"
)

func TestGenerateKeepsTheStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	_, err := New(server.URL, time.Second).Generate(t.Context(), Payload{})
	var status *api.HTTPError
	if !errors.As(err, &status) || status.Status != http.StatusServiceUnavailable || err.Error() != "quote api http 503: down" {
		t.Fatalf("err = %v", err)
	}
}
