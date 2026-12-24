package handlers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/infra/store"
	"github.com/MapIHS/kotonehara/internal/message"
	"github.com/MapIHS/kotonehara/internal/service/api"
	"github.com/MapIHS/kotonehara/internal/textutil"
)

const maxTracePreviewBytes = 64 * 1024 * 1024

var errTracePreviewTooLarge = errors.New("preview trace.moe terlalu besar")

func readTracePreview(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxTracePreviewBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxTracePreviewBytes {
		return nil, errTracePreviewTooLarge
	}
	return body, nil
}

func formatSeconds(seconds float64) string {
	mins := int(seconds) / 60
	secs := int(seconds) % 60
	return fmt.Sprintf("%02d:%02d", mins, secs)
}

func init() {
	commands.Register(&commands.Command{
		Name:        "trace",
		As:          []string{"whatanime", "wait"},
		Tags:        "search",
		Description: "Mencari judul anime dari screenshot adegan",
		IsPrefix:    true,
		IsMedia:     true,
		ShowWait:    true,
		Exec: func(ctx context.Context, client *clients.Client, m *message.Message, cfg config.Config) {
			if m.Media == nil || m.IsVideo || m.IsQuotedVideo || m.IsGif || m.IsQuotedGif {
				m.Fail(ctx, "Kirim atau balas screenshot anime (bukan video/dokumen) dengan perintah ini untuk mencari judulnya.", nil)
				return
			}

			opCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()

			raw, err := client.DownloadMedia(opCtx, m)
			if err != nil || len(raw) == 0 {
				failMedia(ctx, m, err, "Gambarnya belum bisa diunduh.")
				return
			}

			apiClient := api.Shared(cfg.BASEApiURL, 60*time.Second)
			traceRes, err := apiClient.SearchTraceMoe(opCtx, raw)
			if err != nil {
				m.FailDetail(ctx, "Gagal mencari di trace.moe", err)
				return
			}

			if len(traceRes.Result) == 0 {
				m.Fail(ctx, "Tidak menemukan hasil yang cocok untuk gambar ini.", nil)
				return
			}

			replyTraceResult(opCtx, client, m, apiClient, traceRes.Result[0], store.IsNSFWEnabled)
		},
	})
}

// replyTraceResult enforces the group setting before any result text or preview is sent.
func replyTraceResult(ctx context.Context, client *clients.Client, m *message.Message, apiClient *api.Client, best api.TraceMoeResult, nsfwEnabled func(string) bool) {
	blocked := func(adult bool) bool {
		if !adult || !m.IsGroup || nsfwEnabled(m.From.ToNonAD().String()) {
			return false
		}
		m.Fail(ctx, "Hasil trace ini berlabel 18+ (NSFW) dan diblokir karena NSFW nonaktif di grup ini. Admin dapat mengaturnya dengan .nsfw.", nil)
		return true
	}
	// Reject trace.moe's adult flag before requesting metadata or downloading previews.
	if blocked(best.Anilist.IsAdult) {
		return
	}

	// Fetch detailed info from AniList
	info, err := apiClient.FetchAnilistInfo(ctx, best.Anilist.ID)
	isAdult := best.Anilist.IsAdult || (info != nil && info.IsAdult)
	// AniList may classify the result as adult even when trace.moe did not.
	if blocked(isAdult) {
		return
	}
	adultWarning := ""
	if isAdult {
		adultWarning = "\n⚠️ *PERINGATAN: Anime ini berlabel 18+ (NSFW)*\n"
	}
	var replyText string

	if err != nil || info == nil {
		// Fallback to basic info if AniList fetch fails
		title := best.Anilist.Title.Romaji
		if best.Anilist.Title.Native != "" {
			title += fmt.Sprintf(" (%s)", best.Anilist.Title.Native)
		}
		epStr := "?"
		if best.Episode != nil {
			epStr = fmt.Sprintf("%v", best.Episode)
		}
		timeStr := fmt.Sprintf("%s - %s", formatSeconds(best.From), formatSeconds(best.To))
		simStr := fmt.Sprintf("%.2f%%", best.Similarity*100)

		replyText = fmt.Sprintf(
			"🎬 *Hasil Pencarian trace.moe*\n"+
				"─────────────────\n"+
				"📌 *Judul*: %s\n"+
				"📺 *Episode*: %s\n"+
				"⏱️ *Waktu*: %s\n"+
				"💯 *Kecocokan*: %s\n",
			title, epStr, timeStr, simStr,
		)
		replyText += adultWarning
	} else {
		// Full info
		title := info.Title.Romaji
		if info.Title.Native != "" && info.Title.Native != title {
			title += fmt.Sprintf(" (%s)", info.Title.Native)
		} else if info.Title.English != "" && info.Title.English != title {
			title += fmt.Sprintf(" (%s)", info.Title.English)
		}

		epStr := "?"
		if best.Episode != nil {
			epStr = fmt.Sprintf("%v", best.Episode)
		}
		timeStr := fmt.Sprintf("%s - %s", formatSeconds(best.From), formatSeconds(best.To))
		simStr := fmt.Sprintf("%.2f%%", best.Similarity*100)

		genres := strings.Join(info.Genres, ", ")
		if genres == "" {
			genres = "-"
		}

		seasonStr := "-"
		if info.Season != "" {
			seasonStr = fmt.Sprintf("%s %d", info.Season, info.SeasonYear)
		}

		// Clean basic HTML from description
		desc := info.Description
		desc = strings.ReplaceAll(desc, "<br>", "\n")
		desc = strings.ReplaceAll(desc, "<br/>", "\n")
		desc = strings.ReplaceAll(desc, "<br />", "\n")
		desc = strings.ReplaceAll(desc, "<i>", "_")
		desc = strings.ReplaceAll(desc, "</i>", "_")
		desc = strings.ReplaceAll(desc, "<b>", "*")
		desc = strings.ReplaceAll(desc, "</b>", "*")
		// Limit description length if too long
		desc = textutil.Truncate(desc, 303, "...")

		replyText = fmt.Sprintf(
			"🎬 *Hasil Pencarian trace.moe*\n"+
				"─────────────────\n"+
				"📌 *Judul*: %s\n"+
				"📺 *Episode*: %s\n"+
				"⏱️ *Waktu*: %s\n"+
				"💯 *Kecocokan*: %s\n"+
				"─────────────────\n"+
				"📑 *Genre*: %s\n"+
				"✨ *Status*: %s\n"+
				"📅 *Musim*: %s\n"+
				"⭐ *Skor*: %d/100\n"+
				"🎞️ *Total Ep*: %d (%d mnt/ep)\n"+
				"🖼️ *Cover*: %s\n\n"+
				"📝 *Sinopsis*:\n%s%s",
			title, epStr, timeStr, simStr,
			genres, info.Status, seasonStr, info.MeanScore, info.Episodes, info.Duration,
			info.CoverImage.ExtraLarge, desc, adultWarning,
		)
	}

	// Try sending video preview first
	videoSent := false
	if best.Video != "" {
		// Muted video preview
		previewURL := best.Video
		if !strings.Contains(previewURL, "?") {
			previewURL += "?mute"
		} else {
			previewURL += "&mute"
		}
		// Download the preview
		reqVid, err := http.NewRequestWithContext(ctx, http.MethodGet, previewURL, nil)
		if err == nil {
			resVid, err := apiClient.HTTP.Do(reqVid)
			if err == nil && resVid != nil {
				vidRaw, readErr := readTracePreview(resVid.Body)
				_ = resVid.Body.Close()
				if resVid.StatusCode == http.StatusOK && readErr == nil && len(vidRaw) > 0 {
					// Send video preview
					if _, err := client.SendVideo(ctx, m.From, vidRaw, false, replyText, m.ID); err != nil {
						m.Failed("Cuplikan anime gagal dikirim", err)
					}
					videoSent = true
				}
			}
		}
	}

	// Fallback to Image if video failed or was empty
	if !videoSent {
		imageURL := ""
		if info != nil && info.BannerImage != "" {
			imageURL = info.BannerImage
		} else if info != nil && info.CoverImage.ExtraLarge != "" {
			imageURL = info.CoverImage.ExtraLarge
		}

		imageSent := false
		if imageURL != "" {
			reqImg, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
			if err == nil {
				resImg, err := apiClient.HTTP.Do(reqImg)
				if err == nil && resImg != nil {
					imgRaw, readErr := readTracePreview(resImg.Body)
					_ = resImg.Body.Close()
					if resImg.StatusCode == http.StatusOK && readErr == nil && len(imgRaw) > 0 {
						// Send Image preview
						if _, err := client.SendImage(ctx, m.From, imgRaw, replyText, m.ID); err != nil {
							m.Failed("Gambar anime gagal dikirim", err)
						}
						imageSent = true
					}
				}
			}
		}

		if !imageSent {
			// Fallback to send text only
			m.Reply(ctx, replyText)
		}
	}
}
