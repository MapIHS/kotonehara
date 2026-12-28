package message

import (
	"bytes"
	"context"
	"testing"

	"github.com/MapIHS/kotonehara/internal/infra/config"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

var (
	testKey     = bytes.Repeat([]byte{1}, 32)
	testHash    = bytes.Repeat([]byte{2}, 32)
	testEncHash = bytes.Repeat([]byte{3}, 32)
)

func sentImage() *waE2E.Message {
	return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		URL: proto.String("https://mmg.whatsapp.net/v/1.enc?oh=1"), DirectPath: proto.String("/v/1.enc?oh=1"),
		MediaKey: testKey, FileSHA256: testHash, FileEncSHA256: testEncHash, FileLength: proto.Uint64(9), Mimetype: proto.String("image/png"),
		Caption: proto.String("rahasia"), JPEGThumbnail: make([]byte, 20_000),
		ContextInfo: &waE2E.ContextInfo{QuotedMessage: &waE2E.Message{Conversation: proto.String("rahasia")}},
	}}
}

func TestMediaAddressKeepsNothingPrivate(t *testing.T) {
	url, path := proto.String("https://mmg.whatsapp.net/v/1.enc?oh=1"), proto.String("/v/1.enc?oh=1")
	text, thumbnail := proto.String("rahasia"), make([]byte, 20_000)
	quote := &waE2E.ContextInfo{QuotedMessage: &waE2E.Message{Conversation: text}}
	sticker := &waE2E.Message{StickerMessage: &waE2E.StickerMessage{URL: url, DirectPath: path, MediaKey: testKey, IsAnimated: proto.Bool(true), PngThumbnail: thumbnail, ContextInfo: quote}}
	stickerAddress := &waE2E.Message{StickerMessage: &waE2E.StickerMessage{URL: url, DirectPath: path, MediaKey: testKey, IsAnimated: proto.Bool(true)}}
	for name, tc := range map[string]struct{ sent, want *waE2E.Message }{
		"image": {sentImage(), &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			URL: url, DirectPath: path, MediaKey: testKey, FileSHA256: testHash, FileEncSHA256: testEncHash, FileLength: proto.Uint64(9), Mimetype: proto.String("image/png"),
		}}},
		"video": {
			&waE2E.Message{VideoMessage: &waE2E.VideoMessage{URL: url, DirectPath: path, MediaKey: testKey, GifPlayback: proto.Bool(true), Caption: text, JPEGThumbnail: thumbnail, ContextInfo: quote}},
			&waE2E.Message{VideoMessage: &waE2E.VideoMessage{URL: url, DirectPath: path, MediaKey: testKey, GifPlayback: proto.Bool(true)}},
		},
		"sticker":            {sticker, stickerAddress},
		"sticker with sound": {&waE2E.Message{AudioStickerMessage: &waE2E.FutureProofMessage{Message: sticker}}, stickerAddress},
		"audio": {
			&waE2E.Message{AudioMessage: &waE2E.AudioMessage{URL: url, DirectPath: path, MediaKey: testKey, Waveform: thumbnail, ContextInfo: quote}},
			&waE2E.Message{AudioMessage: &waE2E.AudioMessage{URL: url, DirectPath: path, MediaKey: testKey}},
		},
		"document": {
			&waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{URL: url, DirectPath: path, MediaKey: testKey, FileName: text, Caption: text, JPEGThumbnail: thumbnail, ContextInfo: quote}},
			&waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{URL: url, DirectPath: path, MediaKey: testKey}},
		},
		"nothing": {nil, nil},
		"text":    {&waE2E.Message{Conversation: text}, nil},
		"album":   {&waE2E.Message{AlbumMessage: &waE2E.AlbumMessage{}}, nil},
	} {
		if got := MediaAddress(tc.sent); !proto.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

type fakeSentMedia struct {
	WAClient
	id   string
	sent *waE2E.Message
}

func (f fakeSentMedia) SentMedia(id string) *waE2E.Message {
	if id != f.id {
		return nil
	}
	return f.sent
}

func TestReplyToMediaOfTheBotFindsItsFile(t *testing.T) {
	complete := sentImage()
	complete.ImageMessage.Caption = proto.String("caption baru")
	otherHash := sentImage()
	otherHash.ImageMessage.FileSHA256 = testKey
	for name, tc := range map[string]struct {
		quoted                       *waE2E.Message
		wantCaption, wantCorrections string
	}{
		"complete":     {complete, "caption baru", ""},
		"no address":   {&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("halo"), Mimetype: proto.String("image/png")}}, "halo", "URL directPath mediaKey fileSHA256 fileEncSHA256 fileLength"},
		"other hash":   {otherHash, "rahasia", "fileSHA256"},
		"nothing left": {nil, "", "URL directPath mediaKey fileSHA256 fileEncSHA256 fileLength mimetype"},
	} {
		t.Run(name, func(t *testing.T) {
			before := proto.Clone(tc.quoted)
			cache := fakeSentMedia{id: "OWN1", sent: MediaAddress(sentImage())}
			chat := types.NewJID("628123456789", types.DefaultUserServer)
			m := NewParser(cache, config.Config{Prefix: "."}).Parse(context.Background(), quotedStickerEvent(chat, "OWN1", tc.quoted))
			img, ok := m.Media.(*waE2E.ImageMessage)
			if !ok || !m.IsQuotedImage {
				t.Fatalf("media = %v", m.Media)
			}
			if img.GetDirectPath() != "/v/1.enc?oh=1" || !bytes.Equal(img.GetMediaKey(), testKey) || !bytes.Equal(img.GetFileSHA256(), testHash) || !bytes.Equal(img.GetFileEncSHA256(), testEncHash) {
				t.Errorf("address = %v", img)
			}
			if got := m.QuotedMsg.GetImageMessage().GetCaption(); got != tc.wantCaption {
				t.Errorf("caption = %q, want %q", got, tc.wantCaption)
			}
			if m.QuoteCorrections != tc.wantCorrections {
				t.Errorf("corrections = %q, want %q", m.QuoteCorrections, tc.wantCorrections)
			}
			if tc.quoted != nil && !proto.Equal(before, tc.quoted) {
				t.Error("the event was changed")
			}
		})
	}
}

func TestReplyToMediaOfOthersIsLeftAlone(t *testing.T) {
	quoted := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{DirectPath: proto.String("/other")}}
	cache := fakeSentMedia{id: "OWN1", sent: MediaAddress(sentImage())}
	chat := types.NewJID("628123456789", types.DefaultUserServer)
	m := NewParser(cache, config.Config{Prefix: "."}).Parse(context.Background(), quotedStickerEvent(chat, "OTHER", quoted))
	if m.Media.GetDirectPath() != "/other" || len(m.Media.GetMediaKey()) != 0 || m.QuoteCorrections != "" {
		t.Fatalf("media = %v, corrections = %q", m.Media, m.QuoteCorrections)
	}
}

// An animated sticker without its flags would be treated as a still picture.
func TestReplyToAnimatedStickerOfTheBotStaysAnimated(t *testing.T) {
	sent := &waE2E.Message{StickerMessage: &waE2E.StickerMessage{DirectPath: proto.String("/s?x"), MediaKey: testKey, IsAnimated: proto.Bool(true), Mimetype: proto.String("image/webp")}}
	cache := fakeSentMedia{id: "OWN1", sent: MediaAddress(sent)}
	chat := types.NewJID("628123456789", types.DefaultUserServer)
	m := NewParser(cache, config.Config{Prefix: "."}).Parse(context.Background(), quotedStickerEvent(chat, "OWN1", &waE2E.Message{StickerMessage: &waE2E.StickerMessage{}}))
	if !m.IsQuotedStickerGif || !m.IsQuotedSticker || m.Media.GetDirectPath() != "/s?x" {
		t.Fatalf("media = %v, animated = %t", m.Media, m.IsQuotedStickerGif)
	}
}
