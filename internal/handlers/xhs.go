package handlers

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/message"
	"github.com/MapIHS/kotonehara/internal/service/api"
)

var urlPattern = regexp.MustCompile(`https?://\S+`)

func firstURLFromText(text string) string {
	match := urlPattern.FindString(text)
	if match == "" {
		return ""
	}

	return strings.TrimRight(match, ".,;:!?。。，，、）)]}>")
}

func init() {
	commands.Register(&commands.Command{
		Name:        "xiahongsu",
		Description: "Download video/gambar dari link Xiaohongshu (RedNote)",
		As:          []string{"rednote", "xhs"},
		Tags:        "downloader",
		IsQuery:     true,
		IsPrefix:    true,
		Exec: func(ctx context.Context, client *clients.Client, m *message.Message, cfg config.Config) {
			targetURL := firstURLFromText(m.Query)
			if targetURL == "" {
				m.Fail(ctx, "Link XHS/Rednote-nya belum ada.", nil)
				return
			}

			m.Reply(ctx, "Tunggu Sebentar ya.")

			ap := api.Shared(cfg.BASEApiURL, 60*time.Second)

			res, err := ap.Rednote(ctx, targetURL)
			if err != nil {
				m.FailText(ctx, "Media Rednote gagal diambil", err.Error(), err)
				return
			}

			var albumMedia []clients.AlbumMedia
			for _, p := range res.Images {
				albumMedia = append(albumMedia, clients.NewAlbumImageURL(p.URL))
			}

			if res.Video != nil {
				albumMedia = append(albumMedia, clients.NewAlbumVideoURL(res.Video.URL, false))
			}

			if len(albumMedia) == 0 {
				m.Fail(ctx, "Media Rednote tidak ditemukan.", nil)
				return
			}

			if _, err := client.SendAlbum(ctx, m.From, albumMedia, m.ID); err != nil {
				replyAlbumFailure(ctx, m, err, "Gagal mengirim media Rednote.")
			}
		},
	})
}
