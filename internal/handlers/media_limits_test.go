package handlers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
	"github.com/MapIHS/kotonehara/internal/media/imgsafe/imgsafetest"
	"github.com/MapIHS/kotonehara/internal/media/sticker"
	"github.com/MapIHS/kotonehara/internal/message"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func recordReplies(m *message.Message) *[]string {
	replies := &[]string{}
	m.Reply = func(_ context.Context, text string, _ ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		*replies = append(*replies, text)
		return whatsmeow.SendResponse{}, nil
	}
	return replies
}

func TestMediaErrorTextNamesTheLimit(t *testing.T) {
	const fallback = "Media belum bisa diambil, yaa."
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"file size":  {fmt.Errorf("unduh: %w", &clients.MediaTooLargeError{Limit: 32 << 20}), "32 MB"},
		"resolution": {fmt.Errorf("baca: %w", imgsafe.ErrTooLarge), "20 megapiksel"},
		"animation":  {fmt.Errorf("baca: %w", sticker.ErrAnimationTooLarge), "terlalu panjang"},
		"other":      {errors.New("network"), fallback},
		"empty file": {nil, fallback},
	} {
		if got := mediaErrorText(tc.err, fallback); !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// A 2 GB document must be refused from its declared size, before any download.
func TestToURLRefusesOversizedDocument(t *testing.T) {
	m := &message.Message{QuotedMsg: &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileLength: proto.Uint64(2 << 30)}}}
	replies := recordReplies(m)
	client := clients.New(&whatsmeow.Client{}, config.Config{}, nil)
	toURLCmd(context.Background(), client, m, config.Config{BASES3URL: "https://storage.example"})
	if len(*replies) != 1 || !strings.Contains((*replies)[0], "32 MB") {
		t.Fatalf("replies = %q", *replies)
	}
}

// WhatsApp can leave the address of the file out of a reply.
func TestCommandsExplainRepliesWithoutAddress(t *testing.T) {
	cfg := config.Config{RemoveBGURL: "http://removebg.example"}
	for name, run := range map[string]func(context.Context, *clients.Client, *message.Message, config.Config){
		"sticker": stc, "smeme": smeme, "removebg": removeBGCommand,
	} {
		t.Run(name, func(t *testing.T) {
			m := &message.Message{Query: "", Media: &waE2E.ImageMessage{Mimetype: proto.String("image/png")}, IsQuotedImage: true}
			if name == "smeme" {
				m.Query = "halo"
			}
			replies := recordReplies(m)
			run(context.Background(), clients.New(&whatsmeow.Client{}, config.Config{}, nil), m, cfg)
			if len(*replies) != 1 || (*replies)[0] != mediaAddressText {
				t.Errorf("replies = %q, want %q", *replies, mediaAddressText)
			}
			if !strings.HasSuffix(m.Failure(), "(tanpa alamat file)") {
				t.Errorf("Failure() = %q", m.Failure())
			}
		})
	}
}

func TestToVideoRejectsHugeAnimatedCanvas(t *testing.T) {
	if _, _, err := convertToVideo(context.Background(), imgsafetest.AnimatedWebP(12000, 12000), nil); !errors.Is(err, imgsafe.ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
}
