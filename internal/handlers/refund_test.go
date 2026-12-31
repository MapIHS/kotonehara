package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/message"
	"github.com/MapIHS/kotonehara/internal/service/api"
	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
)

// The quota only comes back when a handler passes on what went wrong.
func TestHandlersPassServerFailuresOn(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"down"}`, http.StatusServiceUnavailable)
	}))
	defer server.Close()
	cfg := config.Config{BASEApiURL: server.URL}
	album := []whatsmeow.DownloadableMessage{&waE2E.ImageMessage{}, &waE2E.ImageMessage{}}
	for name, tc := range map[string]struct {
		run  func(context.Context, *message.Message)
		want string
	}{
		"rule34":   {func(ctx context.Context, m *message.Message) { handleBooru(ctx, nil, m, cfg, rule34Fetcher) }, "Gambar booru gagal dicari (HTTP 503)"},
		"danbooru": {func(ctx context.Context, m *message.Message) { handleBooru(ctx, nil, m, cfg, danbooruFetcher) }, "Gambar booru gagal dicari (HTTP 503)"},
		"c.ai": {func(ctx context.Context, m *message.Message) {
			(&caiHandler{}).replyFailure(ctx, m, &api.CAIFailure{Code: "unavailable", Message: "c.ai sedang tidak tersedia."})
		}, "c.ai menolak permintaan"},
		"background of an album": {func(ctx context.Context, m *message.Message) {
			_, _, err := removeBGAlbum(ctx, album, func(ctx context.Context, _ whatsmeow.DownloadableMessage) error {
				_, err := fetchRemoveBGImage(ctx, server.Client(), server.URL, "/hasil.png")
				return err
			})
			m.Fail(ctx, "Gagal.", err)
		}, "Gagal (HTTP 503)"},
	} {
		t.Run(name, func(t *testing.T) {
			var replies []string
			m := handlerMessage("kucing", &replies)
			tc.run(t.Context(), m)
			if !m.ServerFailed() || m.Failure() != tc.want || len(replies) != 1 {
				t.Errorf("server failed = %t, %q, replies %q", m.ServerFailed(), m.Failure(), replies)
			}
		})
	}
}

func TestPartOfAnAlbumCostsAUse(t *testing.T) {
	cause := &clients.AlbumHTTPError{StatusCode: http.StatusServiceUnavailable}
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"nothing sent": {cause, true},
		"some sent":    {&clients.PartialAlbumError{Sent: 4, Total: 5, Cause: cause}, false},
	} {
		var replies []string
		m := handlerMessage("", &replies)
		replyAlbumFailure(t.Context(), m, tc.err, "Gagal mengirim media.")
		if m.ServerFailed() != tc.want || !strings.HasSuffix(m.Failure(), "(HTTP 503)") {
			t.Errorf("%s: server failed = %t, %q", name, m.ServerFailed(), m.Failure())
		}
	}
}

// Its failures are those of a page that the user chose.
func TestFetchIsNotRefunded(t *testing.T) {
	for _, command := range commands.Commands() {
		if command.NoRefund != (command.Name == "fetch") {
			t.Errorf("%s: NoRefund = %t", command.Name, command.NoRefund)
		}
	}
}
