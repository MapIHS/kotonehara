package clients

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MapIHS/kotonehara/internal/infra/config"
)

// The links come from other services, and the bot reaches the devices at home.
func TestDownloadsStayOutOfPrivateNetworks(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, "media")
	}))
	defer server.Close()
	c := New(nil, config.Config{}, nil)
	for _, link := range []string{server.URL, strings.Replace(server.URL, "127.0.0.1", "localhost", 1)} {
		if data, err := c.FetchBytes(link); err == nil {
			t.Errorf("FetchBytes(%s) = %q", link, data)
		}
		if data, err := c.loadAlbumMedia(t.Context(), AlbumMedia{URL: link}, 100); err == nil {
			t.Errorf("loadAlbumMedia(%s) = %q", link, data)
		}
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("%d requests reached this computer", n)
	}
}
