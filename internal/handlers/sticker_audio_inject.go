package handlers

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/media/sticker"
	"github.com/MapIHS/kotonehara/internal/message"
	"github.com/MapIHS/kotonehara/internal/service/mediaproc"
)

const (
	maxStickerAudioSourceBytes   = 16 << 20
	maxStillStickerAudioDuration = 10 * time.Second
	stickerAudioInjectUsage      = "Balas stiker dengan file audio sebagai dokumen dan isi caption .sainject, yaa."
)

func stillStickerDuration(ctx context.Context, audio []byte) (time.Duration, error) {
	f, err := os.CreateTemp("", "sticker-audio-source")
	if err != nil {
		return 0, err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(audio)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return 0, err
	}
	duration, err := mediaproc.ProbeDuration(ctx, f.Name())
	return min(duration, maxStillStickerAudioDuration), err
}

func injectStickerAudio(ctx context.Context, client *clients.Client, m *message.Message, _ config.Config) {
	source := message.UnwrapMessage(m.Message).GetDocumentMessage()
	target := stickerMessage(m.QuotedMsg)
	if source == nil || target == nil {
		m.Fail(ctx, stickerAudioInjectUsage, nil)
		return
	}
	if source.GetFileLength() > maxStickerAudioSourceBytes {
		m.Fail(ctx, "Pilih audio maksimal 16 MiB, yaa.", nil)
		return
	}
	if target.GetIsLottie() || target.GetMimetype() == "application/was" {
		m.Fail(ctx, "Pilih stiker WebP biasa atau animasi, yaa.", nil)
		return
	}

	opCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	data, err := client.Download(opCtx, target, clients.MaxMediaBytes)
	if err != nil || len(data) == 0 {
		failMedia(ctx, m, err, "Stikernya belum bisa diambil, yaa.")
		return
	}
	audio, err := client.Download(opCtx, source, maxStickerAudioSourceBytes)
	if err != nil || len(audio) == 0 || len(audio) > maxStickerAudioSourceBytes {
		failMedia(ctx, m, err, "File audionya belum bisa diambil, yaa.")
		return
	}
	if sticker.IsAnimatedWebP(data) {
		data, err = sticker.BuildSticker(opCtx, data, m.PushName, true, true)
	} else {
		var duration time.Duration
		duration, err = stillStickerDuration(opCtx, audio)
		if err == nil {
			data, err = sticker.HoldStill(opCtx, data, m.PushName, duration)
		}
	}
	if err != nil {
		m.Fail(ctx, "Stikernya belum bisa disiapkan untuk audio, yaa.", err)
		return
	}
	duration, err := sticker.AnimationDuration(data)
	if err != nil {
		m.Fail(ctx, "Durasi animasi stikernya belum bisa dibaca, yaa.", err)
		return
	}
	opus, err := extractOpusAudio(opCtx, audio, duration)
	if err != nil {
		m.Fail(ctx, "Audionya belum bisa diproses, yaa.", err)
		return
	}
	if _, err := client.SendAudioSticker(opCtx, m.From, data, opus, duration, m.ID); err != nil {
		m.Fail(ctx, "Stiker audio belum bisa dikirim, yaa.", err)
	}
}

func init() {
	commands.Register(&commands.Command{
		Name:        "sainject",
		As:          []string{"injectaudio"},
		Description: stickerAudioInjectUsage,
		Tags:        "convert",
		IsPrefix:    true,
		Exec:        injectStickerAudio,
	})
}
