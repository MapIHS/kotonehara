package handlers

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
	"github.com/MapIHS/kotonehara/internal/message"
	"go.mau.fi/whatsmeow"
)

var failureWords = regexp.MustCompile(`(?i)gagal|belum (bisa|dapat|dikonfigurasi|diatur|aktif|siap|tersedia|ada\.)|tidak (valid|ditemukan|menemukan|tersedia|diizinkan|bisa|berisi)|terlalu (besar|panjang)|timeout|dibutuhkan|ada yang salah|kesalahan`)

// Starts of replies that contain such words but report a success or a side note.
var notAFailure = []string{
	"Kualitas %s tidak tersedia; memakai %s.",
	"*Peluang dasar:*",
}

// A failure sent with plain Reply is logged as a success, so this reads the
// handlers' source: failures must go through Fail, FailDetail, or FailText.
func TestFailuresAreNotSentAsPlainReplies(t *testing.T) {
	files := token.NewFileSet()
	packages, err := parser.ParseDir(files, ".", func(info fs.FileInfo) bool { return !strings.HasSuffix(info.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	for _, file := range packages["handlers"].Files {
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			var text ast.Expr
			switch fun := call.Fun.(type) {
			case *ast.SelectorExpr:
				if fun.Sel.Name == "Reason" {
					t.Errorf("%s: converting to message.Reason could put message text in the log", files.Position(call.Pos()))
				}
				if fun.Sel.Name == "Reply" && len(call.Args) >= 2 {
					text = call.Args[1]
				}
			case *ast.Ident:
				if fun.Name == "reply" && len(call.Args) == 1 {
					text = call.Args[0]
				}
			}
			if text == nil {
				return true
			}
			calls++
			ast.Inspect(text, func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.BasicLit:
					text, _ := strconv.Unquote(node.Value)
					for _, allowed := range notAFailure {
						if strings.HasPrefix(text, allowed) {
							return true
						}
					}
					if failureWords.MatchString(text) {
						t.Errorf("%s: %q is sent as a plain reply", files.Position(call.Pos()), text)
					}
				case *ast.Ident:
					if node.Name == "err" {
						t.Errorf("%s: an error is sent as a plain reply", files.Position(call.Pos()))
					}
				}
				return true
			})
			return true
		})
	}
	if calls < 50 {
		t.Fatalf("only %d replies found; the scan is broken", calls)
	}
}

func handlerMessage(query string, replies *[]string) *message.Message {
	return &message.Message{Query: query, Reply: func(_ context.Context, text string, _ ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		*replies = append(*replies, text)
		return whatsmeow.SendResponse{}, nil
	}}
}

func TestSharedFailureHelpersRecordTheOutcome(t *testing.T) {
	for name, tc := range map[string]struct {
		run         func(context.Context, *message.Message)
		reply, want string
	}{
		"media": {func(ctx context.Context, m *message.Message) {
			failMedia(ctx, m, context.DeadlineExceeded, "Media belum bisa diambil, yaa.")
		}, "Media belum bisa diambil, yaa.", "Media belum bisa diambil, yaa (waktu habis)"},
		"large file": {func(ctx context.Context, m *message.Message) {
			failMedia(ctx, m, &clients.MediaTooLargeError{Limit: 64 << 20}, "Media belum bisa diambil, yaa.")
		}, "Filenya terlalu besar, yaa. Maksimal 64 MB.", "Media belum bisa diambil, yaa (file terlalu besar)"},
		"large image": {func(ctx context.Context, m *message.Message) {
			failMedia(ctx, m, imgsafe.ErrTooLarge, "Media belum bisa diambil, yaa.")
		}, "Resolusi gambarnya terlalu besar, yaa. Maksimal 20 megapiksel.", "Media belum bisa diambil, yaa (resolusi terlalu besar)"},
		"no address": {func(ctx context.Context, m *message.Message) {
			failMedia(ctx, m, clients.ErrMediaAddress, "Media belum bisa diambil, yaa.")
		}, mediaAddressText, "Media belum bisa diambil, yaa (tanpa alamat file)"},
		"album": {func(ctx context.Context, m *message.Message) {
			replyAlbumFailure(ctx, m, &clients.AlbumHTTPError{StatusCode: 403}, "Gagal mengirim media Facebook.")
		}, "Gagal mengirim media Facebook.", "Gagal mengirim media Facebook (HTTP 403)"},
		"part of an album": {func(ctx context.Context, m *message.Message) {
			replyAlbumFailure(ctx, m, &clients.PartialAlbumError{Sent: 4, Total: 5, Cause: errors.New("x")}, "Gagal mengirim media Facebook.")
		}, "4 dari 5 media berhasil dikirim, yaa.", "Hanya sebagian media terkirim"},
	} {
		t.Run(name, func(t *testing.T) {
			var replies []string
			m := handlerMessage("", &replies)
			tc.run(context.Background(), m)
			if len(replies) != 1 || replies[0] != tc.reply {
				t.Errorf("replies = %q, want %q", replies, tc.reply)
			}
			if got := m.Failure(); got != tc.want {
				t.Errorf("Failure() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHandlersRecordRefusedInput(t *testing.T) {
	for name, tc := range map[string]struct {
		run         func(*message.Message)
		query, want string
	}{
		"fetch": {func(m *message.Message) { fetchCmd(context.Background(), nil, m, config.Config{}) }, "rahasia", "Awali URL dengan http:// atau https://, yaa"},
		"tourl": {func(m *message.Message) {
			toURLCmd(context.Background(), nil, m, config.Config{BASES3URL: "https://s3.example"})
		}, "", "Kirim atau balas media dulu, yaa"},
		"sticker": {func(m *message.Message) { stc(context.Background(), nil, m, config.Config{}) }, "rahasia", "Opsi: -c center/atas/bawah/kiri/kanan/fit. Contoh: -c atas"},
		"threads": {func(m *message.Message) { threads(context.Background(), nil, m, config.Config{}) }, "rahasia", "Link Threads tidak valid. Pastikan kamu mengirimkan link yang benar"},
	} {
		t.Run(name, func(t *testing.T) {
			var replies []string
			m := handlerMessage(tc.query, &replies)
			tc.run(m)
			if got := m.Failure(); got != tc.want || len(replies) != 1 {
				t.Errorf("Failure() = %q with %d replies, want %q", got, len(replies), tc.want)
			}
		})
	}
}
