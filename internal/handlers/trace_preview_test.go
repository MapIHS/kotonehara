package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/service/api"
)

func TestTracePreviewsStayOutOfPrivateNetworks(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	info := api.AnilistInfo{BannerImage: server.URL + "/banner.jpg"}
	info.Title.Romaji = "Judul"
	body, err := json.Marshal(map[string]any{"data": map[string]any{"Media": info}})
	if err != nil {
		t.Fatal(err)
	}
	apiClient := api.New("", time.Second)
	apiClient.HTTP.Transport = traceRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "graphql.anilist.co" {
			return http.DefaultTransport.RoundTrip(r)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body))), Header: make(http.Header)}, nil
	})

	best := api.TraceMoeResult{Video: server.URL + "/preview.mp4"}
	best.Anilist.ID = 123
	var replies []string
	client := clients.New(nil, config.Config{}, nil)
	replyTraceResult(context.Background(), client, handlerMessage("", &replies), apiClient, best, func(string) bool { return true })
	if n := requests.Load(); n != 0 {
		t.Errorf("%d requests reached this computer", n)
	}
	if len(replies) != 1 || !strings.Contains(replies[0], "Judul") {
		t.Errorf("replies = %q, want the result without a preview", replies)
	}
}
