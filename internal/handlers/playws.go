package handlers

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/message"
	"github.com/MapIHS/kotonehara/internal/service/api"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

func init() {
	commands.Register(&commands.Command{
		Name:        "playws",
		Description: "Cari lagu lalu kirim kartu player web untuk diputar", As: []string{"playhtml"}, Tags: "downloader", IsPrefix: true,
		// The card is blocked (WS_POLICY) by some WhatsApp builds; disabled until
		// a delivery that works on every device exists.
		Disable: true,
		Exec: func(ctx context.Context, client *clients.Client, m *message.Message, cfg config.Config) {
			ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			defer cancel()
			ap := api.Shared(cfg.BASEApiURL, 10*time.Minute)
			handlePlayWS(ctx, m, ap.CreatePlayer, client.WA.SendMessage)
		},
	})
}

func handlePlayWS(ctx context.Context, m *message.Message,
	create func(context.Context, string) (*api.PlayerSession, error),
	send func(context.Context, types.JID, *waE2E.Message, ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error),
) {
	query := strings.TrimSpace(m.Query)
	if query == "" {
		query = message.FirstURL(m.QuotedText())
	}
	if query == "" {
		m.Fail(ctx, "Tulis judul lagu atau link YouTube setelah playws.\nContoh: playws Coldplay Yellow", nil)
		return
	}
	_, _ = m.Reply(ctx, "🎵 Mencari dan menyiapkan player…")
	session, err := create(ctx, query)
	if err != nil {
		m.FailDetail(ctx, "Gagal menyiapkan player", err)
		return
	}
	ws, err := url.Parse(session.WSURL)
	if err != nil || ws.Hostname() == "" {
		m.Fail(ctx, "Alamat player tidak valid.", err)
		return
	}
	out, err := clients.BuildRichHTML(session.HTML, ws.Hostname())
	if err == nil {
		_, err = send(ctx, m.From, out)
	}
	if err != nil {
		m.FailDetail(ctx, "Kartu player gagal dikirim", err)
		return
	}
}
