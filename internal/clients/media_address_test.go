package clients

import (
	"context"
	"errors"
	"testing"

	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestDownloadFindsThePath(t *testing.T) {
	const path = "/v/t62.7118-24/1_n.enc?ccb=11-4&oh=01_Q5&oe=6A00&_nc_sid=5e03e0"
	for name, tc := range map[string]struct {
		media whatsmeow.DownloadableMessage
		want  string
	}{
		"named by the message": {&waE2E.ImageMessage{DirectPath: proto.String(path), URL: proto.String("https://mmg.whatsapp.net/other?x=1")}, path},
		"only in the URL":      {&waE2E.ImageMessage{URL: proto.String("https://mmg.whatsapp.net" + path)}, path},
		"whole URL as path":    {&waE2E.StickerMessage{DirectPath: proto.String("https://mmg.whatsapp.net" + path), URL: proto.String("https://mmg.whatsapp.net" + path)}, path},
		"URL of a video":       {&waE2E.VideoMessage{URL: proto.String("https://mmg.whatsapp.net" + path)}, path},
		"nothing":              {&waE2E.ImageMessage{Mimetype: proto.String("image/png")}, ""},
		"URL without file":     {&waE2E.ImageMessage{URL: proto.String("https://web.whatsapp.net")}, ""},
		// whatsmeow adds its own parameters behind the ones of the path.
		"URL without query": {&waE2E.ImageMessage{URL: proto.String("https://mmg.whatsapp.net/v/1.enc")}, ""},
		"broken URL":        {&waE2E.ImageMessage{URL: proto.String("https://%zz/x?y=1")}, ""},
		"missing message":   {(*waE2E.ImageMessage)(nil), ""},
	} {
		t.Run(name, func(t *testing.T) {
			var asked string
			_, err := downloadBounded(context.Background(), tc.media, 1<<20, func(_ context.Context, media whatsmeow.DownloadableMessage, _ whatsmeow.File) error {
				asked = media.GetDirectPath()
				return nil
			})
			if asked != tc.want {
				t.Errorf("asked for %q, want %q", asked, tc.want)
			}
			if missing := errors.Is(err, ErrMediaAddress); missing != (tc.want == "") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestDownloadKeepsTheOriginalMessage(t *testing.T) {
	media := &waE2E.ImageMessage{URL: proto.String("https://mmg.whatsapp.net/v/1.enc?oh=1"), MediaKey: []byte{1, 2}}
	var key []byte
	_, _ = downloadBounded(context.Background(), media, 1<<20, func(_ context.Context, media whatsmeow.DownloadableMessage, _ whatsmeow.File) error {
		key = media.GetMediaKey()
		return nil
	})
	if media.DirectPath != nil || len(key) != 2 {
		t.Fatalf("direct path = %v, key = %v", media.DirectPath, key)
	}
}
