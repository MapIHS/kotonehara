package clients

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/MapIHS/kotonehara/internal/textutil"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

const maxFetchedMediaSize = 256 << 20

var errFetchedMediaTooLarge = errors.New("media melebihi batas")

func (c *Client) SendText(ctx context.Context, to types.JID, txt string, opts *waE2E.ContextInfo, extra ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
	return c.WA.SendMessage(ctx, to, &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text:        proto.String(txt),
			ContextInfo: opts,
		},
	}, extra...)
}

func (c *Client) SendSticker(ctx context.Context, to types.JID, data []byte, isLottie bool, isAnimate bool, opts *waE2E.ContextInfo) (whatsmeow.SendResponse, error) {
	up, err := c.WA.Upload(ctx, data, whatsmeow.MediaImage)
	if err != nil {
		return whatsmeow.SendResponse{}, err
	}
	mime := http.DetectContentType(data)
	if isLottie {
		mime = "application/was"
	}
	msg := &waE2E.Message{
		StickerMessage: &waE2E.StickerMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			IsLottie:      proto.Bool(isLottie),
			IsAnimated:    proto.Bool(isAnimate),
			Mimetype:      proto.String(mime),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			StickerSentTS: proto.Int64(time.Now().Unix()),
			FileLength:    proto.Uint64(uint64(len(data))),
			ContextInfo:   opts,
		},
	}
	return c.WA.SendMessage(ctx, to, msg)
}

func (c *Client) FetchBytes(u string) ([]byte, error) {
	return c.FetchBytesWithHeaders(u, nil)
}

func (c *Client) FetchBytesWithHeaders(u string, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; kotonehara/1.0; +https://github.com/MapIHS/kotonehara)")
	req.Header.Set("Accept", "*/*")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := readFetchedMedia(resp)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := textutil.Truncate(strings.TrimSpace(string(body)), 120, "")
		if snippet == "" {
			return nil, fmt.Errorf("http %d saat download media", resp.StatusCode)
		}
		return nil, fmt.Errorf("http %d saat download media: %s", resp.StatusCode, snippet)
	}

	if len(body) == 0 {
		return nil, fmt.Errorf("media kosong dari %s", u)
	}

	return body, nil
}

func readFetchedMedia(resp *http.Response) ([]byte, error) {
	if resp.ContentLength > maxFetchedMediaSize {
		return nil, fmt.Errorf("%w %d byte", errFetchedMediaTooLarge, maxFetchedMediaSize)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchedMediaSize+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxFetchedMediaSize {
		return nil, fmt.Errorf("%w %d byte", errFetchedMediaTooLarge, maxFetchedMediaSize)
	}
	return body, nil
}

func (c *Client) SendVideo(ctx context.Context, to types.JID, data []byte, gifPlayback bool, caption string, opts *waE2E.ContextInfo) (whatsmeow.SendResponse, error) {
	mime := http.DetectContentType(data)
	if mime == "application/octet-stream" {
		mime = "video/mp4"
	}
	if mime == "image/gif" {
		if mp4Data, err := c.ConvertGifToMP4(ctx, data); err == nil {
			data = mp4Data
			mime = "video/mp4"
		}
	}
	if !strings.HasPrefix(mime, "video/") {
		return whatsmeow.SendResponse{}, fmt.Errorf("data bukan video valid (mime: %s)", mime)
	}

	up, err := c.WA.Upload(ctx, data, whatsmeow.MediaVideo)
	if err != nil {
		return whatsmeow.SendResponse{}, err
	}

	// Extract video metadata (best-effort, non-fatal)
	meta := ProbeVideoInfo(ctx, data)

	// Generate JPEG thumbnail from first frame (best-effort)
	thumb, _ := c.MakeVideoThumb(ctx, data, 256, 256)

	msg := &waE2E.Message{
		VideoMessage: &waE2E.VideoMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			Caption:       proto.String(caption),
			GifPlayback:   proto.Bool(gifPlayback),
			Mimetype:      proto.String(mime),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(uint64(len(data))),
			JPEGThumbnail: thumb,
			ContextInfo:   opts,
		},
	}

	if meta.Width > 0 {
		msg.VideoMessage.Width = proto.Uint32(meta.Width)
	}
	if meta.Height > 0 {
		msg.VideoMessage.Height = proto.Uint32(meta.Height)
	}
	if meta.Duration > 0 {
		msg.VideoMessage.Seconds = proto.Uint32(meta.Duration)
	}

	return c.WA.SendMessage(ctx, to, msg)
}

func (c *Client) SendAudio(ctx context.Context, to types.JID, data []byte, ptt bool, opts *waE2E.ContextInfo) (whatsmeow.SendResponse, error) {
	mime := http.DetectContentType(data)
	switch mime {
	case "application/octet-stream":
		mime = "audio/mpeg"
	case "application/ogg":
		mime = "audio/ogg"
	}
	if !strings.HasPrefix(mime, "audio/") {
		return whatsmeow.SendResponse{}, fmt.Errorf("data bukan audio valid (mime: %s)", mime)
	}

	up, err := c.WA.Upload(ctx, data, whatsmeow.MediaAudio)
	if err != nil {
		return whatsmeow.SendResponse{}, err
	}

	msg := &waE2E.Message{
		AudioMessage: &waE2E.AudioMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			Mimetype:      proto.String(mime),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    &up.FileLength,
			PTT:           proto.Bool(ptt),
			ContextInfo:   opts,
		},
	}

	return c.WA.SendMessage(ctx, to, msg)
}

func (c *Client) SendImage(ctx context.Context, to types.JID, data []byte, caption string, opts *waE2E.ContextInfo) (whatsmeow.SendResponse, error) {
	mime, width, height, err := c.DetectImageInfo(data)
	if err != nil {
		return whatsmeow.SendResponse{}, err
	}

	if mime == "image/webp" {
		jpegData, err := c.ConvertToJPEG(data)
		if err == nil {
			data = jpegData
			mime = "image/jpeg"
			// keep original width/height as it doesn't change
		}
	}

	var widthVal, heightVal *uint32
	if width > 0 {
		widthVal = proto.Uint32(uint32(width))
	}
	if height > 0 {
		heightVal = proto.Uint32(uint32(height))
	}

	up, err := c.WA.Upload(ctx, data, whatsmeow.MediaImage)
	if err != nil {
		return whatsmeow.SendResponse{}, err
	}

	thumb, _ := c.MakeJPEGThumb(data, 256, 256)

	msg := &waE2E.Message{
		ImageMessage: &waE2E.ImageMessage{
			URL:           &up.URL,
			DirectPath:    &up.DirectPath,
			MediaKey:      up.MediaKey,
			JPEGThumbnail: thumb,
			Caption:       proto.String(caption),
			Mimetype:      proto.String(mime),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    &up.FileLength,
			Width:         widthVal,
			Height:        heightVal,
			ContextInfo:   opts,
		},
	}
	return c.WA.SendMessage(ctx, to, msg)
}

func (c *Client) SendAudioSticker(ctx context.Context, to types.JID, stickerData []byte, audioData []byte, duration time.Duration, opts *waE2E.ContextInfo) (whatsmeow.SendResponse, error) {
	// Upload sticker WebP (same media type as a regular sticker).
	stickerUp, err := c.WA.Upload(ctx, stickerData, whatsmeow.MediaImage)
	if err != nil {
		return whatsmeow.SendResponse{}, fmt.Errorf("upload sticker: %w", err)
	}

	// Upload audio Opus.
	audioUp, err := c.WA.Upload(ctx, audioData, whatsmeow.MediaAudio)
	if err != nil {
		return whatsmeow.SendResponse{}, fmt.Errorf("upload audio: %w", err)
	}

	stickerMime := http.DetectContentType(stickerData)

	// Build the StickerMessage with AudioMessage nested via the Audio oneof.
	stickerMsg := &waE2E.StickerMessage{
		URL:           proto.String(stickerUp.URL),
		DirectPath:    proto.String(stickerUp.DirectPath),
		MediaKey:      stickerUp.MediaKey,
		Mimetype:      proto.String(stickerMime),
		FileEncSHA256: stickerUp.FileEncSHA256,
		FileSHA256:    stickerUp.FileSHA256,
		FileLength:    proto.Uint64(uint64(len(stickerData))),
		IsAnimated:    proto.Bool(true),
		StickerSentTS: proto.Int64(time.Now().Unix()),
		ContextInfo: &waE2E.ContextInfo{
			ExperienceIDs: []uint32{13007},
		},
		Audio: &waE2E.StickerMessage_AudioMessage{
			AudioMessage: &waE2E.AudioMessage{
				URL:           proto.String(audioUp.URL),
				DirectPath:    proto.String(audioUp.DirectPath),
				MediaKey:      audioUp.MediaKey,
				Mimetype:      proto.String("audio/ogg; codecs=opus"),
				Seconds:       proto.Uint32(uint32((duration + time.Second - 1) / time.Second)),
				FileEncSHA256: audioUp.FileEncSHA256,
				FileSHA256:    audioUp.FileSHA256,
				FileLength:    &audioUp.FileLength,
			},
		},
	}

	// Merge caller-provided ContextInfo (quoted message, etc.) into the
	// sticker's ContextInfo without overwriting ExperienceIDs.
	if opts != nil {
		stickerMsg.ContextInfo.StanzaID = opts.StanzaID
		stickerMsg.ContextInfo.Participant = opts.Participant
		stickerMsg.ContextInfo.QuotedMessage = opts.QuotedMessage
		stickerMsg.ContextInfo.RemoteJID = opts.RemoteJID
	}

	// Wrap in AudioStickerMessage (FutureProofMessage envelope).
	msg := &waE2E.Message{
		AudioStickerMessage: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{
				StickerMessage: stickerMsg,
			},
		},
	}

	resp, err := c.WA.SendMessage(ctx, to, msg)
	if err == nil {
		// Our own sends are not echoed as events; remember them so replies
		// to the bot's audio stickers can still recover the audio.
		c.audioStickers.put(to, string(resp.ID), stickerMsg)
	}
	return resp, err
}

func (c *Client) SendDocument(ctx context.Context, to types.JID, data []byte, filename, caption string, opts *waE2E.ContextInfo) (whatsmeow.SendResponse, error) {
	up, err := c.WA.Upload(ctx, data, whatsmeow.MediaDocument)
	if err != nil {
		return whatsmeow.SendResponse{}, err
	}
	msg := &waE2E.Message{
		DocumentMessage: &waE2E.DocumentMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			FileName:      proto.String(filename),
			Caption:       proto.String(caption),
			Mimetype:      proto.String(http.DetectContentType(data)),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(uint64(len(data))),
			ContextInfo:   opts,
		},
	}
	return c.WA.SendMessage(ctx, to, msg)
}
