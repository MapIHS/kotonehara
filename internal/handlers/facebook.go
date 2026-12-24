package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/message"
	"github.com/MapIHS/kotonehara/internal/service/api"
)

// facebookFailureText is the reply for a failed lookup. Hararest answers 403
// (an age-restricted or private video) and 404 (nothing to download) with a
// message meant for the user; anything else stays a plain "Gagal.".
func facebookFailureText(err error) string {
	var httpErr *api.HTTPError
	if errors.As(err, &httpErr) && httpErr.Message != "" &&
		(httpErr.Status == http.StatusForbidden || httpErr.Status == http.StatusNotFound) {
		return httpErr.Message
	}
	return "Gagal."
}

// facebookAlbum lists the media to send, videos first. The note is not empty
// when the post has more photos than the album carries.
func facebookAlbum(res *api.FacebookResult) ([]clients.AlbumMedia, string) {
	var medias []clients.AlbumMedia
	for _, video := range res.Videos {
		medias = append(medias, clients.NewAlbumVideoURL(video.URL, false))
	}
	photos := min(len(res.Images), max(clients.MaxAlbumItems-len(medias), 0))
	for _, image := range res.Images[:photos] {
		medias = append(medias, clients.NewAlbumImageURL(image.URL))
	}
	if total := max(res.PhotoCount, len(res.Images)); total > photos {
		return medias, fmt.Sprintf("Postingan ini punya %d foto, yang terkirim %d foto pertama.", total, photos)
	}
	return medias, ""
}

func init() {
	commands.Register(&commands.Command{
		Name:        "facebook",
		Description: "Download video dan foto dari link Facebook",
		As:          []string{"fbdl", "fb"},
		Tags:        "downloader",
		IsQuery:     true,
		IsPrefix:    true,
		Exec: func(ctx context.Context, client *clients.Client, m *message.Message, cfg config.Config) {
			args := strings.Fields(m.Query)
			if len(args) == 0 || !message.IsValidURL(args[0]) {
				m.Fail(ctx, "Link tidak valid. Pastikan kamu mengirimkan link yang benar.", nil)
				return
			}

			m.Reply(ctx, "Tunggu Sebentar ya.")

			ap := api.Shared(cfg.BASEApiURL, 240*time.Second)

			res, err := ap.Facebook(ctx, args[0])
			if err != nil {
				m.FailText(ctx, "Media Facebook gagal diambil", facebookFailureText(err), err)
				return
			}

			albumMedia, note := facebookAlbum(res)
			if _, err := client.SendAlbum(ctx, m.From, albumMedia, m.ID); err != nil {
				replyAlbumFailure(ctx, m, err, "Gagal mengirim media Facebook.")
				return
			}
			if note != "" {
				m.Reply(ctx, note)
			}
		},
	})
}
