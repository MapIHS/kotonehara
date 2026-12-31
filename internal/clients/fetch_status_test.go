package clients

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchBytesKeepsTheStatus(t *testing.T) {
	status := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "<html>token=rahasia", status)
	}))
	defer server.Close()
	c := &Client{HTTP: server.Client()}
	for code, fault := range map[int]bool{404: false, 403: false, 503: true, 429: true} {
		status = code
		_, err := c.FetchBytes(server.URL)
		var answer *AlbumHTTPError
		if !errors.As(err, &answer) || answer.StatusCode != code || strings.Contains(err.Error(), "rahasia") {
			t.Errorf("HTTP %d gave %v", code, err)
		}
		var own interface{ ServerFault() bool }
		if !errors.As(err, &own) || own.ServerFault() != fault {
			t.Errorf("HTTP %d must blame the server: %t", code, fault)
		}
	}
}
