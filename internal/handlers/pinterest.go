package handlers

import (
	"context"
	"fmt"
	"time"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/message"
	"github.com/MapIHS/kotonehara/internal/service/api"
)

func init() {
	commands.Register(&commands.Command{
		Name:        "pinterest",
		As:          []string{"pin"},
		Tags:        "downloader",
		Description: "Download video atau gambar dari Pinterest",
		IsPrefix:    true,
		IsQuery:     true,
		Exec: func(ctx context.Context, client *clients.Client, m *message.Message, cfg config.Config) {
			m.Reply(ctx, "Tunggu Sebentar ya.")

			ap := api.Shared(cfg.BASEApiURL, 60*time.Second)
			res, err := ap.Pinterest(ctx, m.Query)
			if err != nil || res == nil {
				m.Fail(ctx, "Gagal mengunduh media dari Pinterest. Pastikan link valid dan coba lagi.", err)
				return
			}

			caption := fmt.Sprintf("📌 *%s*\n👤 %s\n\n%s", res.Title, res.Author, res.Description)

			buff, err := client.FetchBytes(res.URL)
			if err != nil {
				m.Fail(ctx, "Gagal mengunduh media.", err)
				return
			}

			if res.Type == "video" {
				client.SendVideo(ctx, m.From, buff, false, caption, m.ID)
			} else {
				client.SendImage(ctx, m.From, buff, caption, m.ID)
			}
		},
	})

	commands.Register(&commands.Command{
		Name:        "pinsearch",
		As:          []string{"pinterestsearch"},
		Tags:        "search",
		Description: "Cari gambar di Pinterest",
		IsPrefix:    true,
		IsQuery:     true,
		Exec: func(ctx context.Context, client *clients.Client, m *message.Message, cfg config.Config) {
			m.Reply(ctx, "Tunggu Sebentar ya.")

			ap := api.Shared(cfg.BASEApiURL, 60*time.Second)
			res, err := ap.PinterestSearch(ctx, m.Query)
			if err != nil || res == nil || len(res.Results) == 0 {
				m.Fail(ctx, "Tidak menemukan hasil atau terjadi kesalahan.", err)
				return
			}

			limit := 5
			if len(res.Results) < limit {
				limit = len(res.Results)
			}

			var albumMedia []clients.AlbumMedia
			for i := 0; i < limit; i++ {
				item := res.Results[i]
				if len(item.Images) == 0 {
					continue
				}

				caption := fmt.Sprintf("🔍 *%s*\n🔗 %s", item.Title, item.Link)
				albumMedia = append(albumMedia, clients.NewAlbumImageURL(item.Images[0], caption))
			}

			if len(albumMedia) == 0 {
				m.Fail(ctx, "Gagal mengunduh gambar dari hasil pencarian Pinterest.", nil)
				return
			}

			if _, err := client.SendAlbum(ctx, m.From, albumMedia, m.ID); err != nil {
				replyAlbumFailure(ctx, m, err, "Gagal mengirim gambar dari hasil pencarian Pinterest.")
			}
		},
	})
}
