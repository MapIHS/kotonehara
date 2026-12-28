package clients

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log"
	"strings"
	"testing"

	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/message"
	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// whatsapp stands in for whatsmeow and gives each message the ID "OWN<n>".
func whatsapp(sent *int, err error) sendMsgFunc {
	return func(context.Context, types.JID, *waE2E.Message, ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		*sent++
		return whatsmeow.SendResponse{ID: types.MessageID(fmt.Sprintf("OWN%d", *sent))}, err
	}
}

func picture(path string) *waE2E.Message {
	return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{DirectPath: proto.String(path), MediaKey: []byte{1}, JPEGThumbnail: make([]byte, 9000)}}
}

func TestReplyToSentMediaCanBeDownloaded(t *testing.T) {
	c := New(&whatsmeow.Client{}, config.Config{Prefix: "."}, nil)
	phone := types.NewJID("628123456789", types.DefaultUserServer)
	sent := 0
	if _, err := c.sentMedia.record(whatsapp(&sent, nil))(context.Background(), phone, picture("/hasil?x")); err != nil {
		t.Fatal(err)
	}
	// The same private chat can come back under its other address.
	for _, chat := range []types.JID{phone, types.NewJID("123456789012345", types.HiddenUserServer)} {
		event := &events.Message{
			Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: chat, Sender: chat}},
			Message: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text:        proto.String(".s"),
				ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("OWN1"), QuotedMessage: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}},
			}},
		}
		m := message.NewParser(c, config.Config{Prefix: "."}).Parse(context.Background(), event)
		if m.Media == nil || m.Media.GetDirectPath() != "/hasil?x" {
			t.Errorf("%s: media = %v", chat.Server, m.Media)
		}
	}
}

func TestOnlySentMediaIsRemembered(t *testing.T) {
	ctx, chat := context.Background(), types.NewJID("123", types.GroupServer)
	var c sentMediaCache
	sent := 0
	_, _ = c.record(whatsapp(&sent, nil))(ctx, chat, &waE2E.Message{Conversation: proto.String("halo")})
	failed := errors.New("socket closed")
	if _, err := c.record(whatsapp(&sent, failed))(ctx, chat, picture("/gagal?x")); !errors.Is(err, failed) {
		t.Fatalf("err = %v", err)
	}
	if len(c.items) != 0 || c.get("OWN1") != nil || c.get("OWN2") != nil || c.get("") != nil {
		t.Fatalf("items = %v", c.items)
	}
}

func TestSentMediaForgetsTheOldest(t *testing.T) {
	ctx, chat := context.Background(), types.NewJID("123", types.GroupServer)
	var c sentMediaCache
	sent := 0
	send := c.record(whatsapp(&sent, nil))
	for i := range maxSentMedia + 5 {
		_, _ = send(ctx, chat, picture(fmt.Sprintf("/%d?x", i)))
	}
	if len(c.items) != maxSentMedia || len(c.order) != maxSentMedia {
		t.Fatalf("items = %d, order = %d", len(c.items), len(c.order))
	}
	if c.get("OWN5") != nil || c.get("OWN6").GetImageMessage().GetDirectPath() != "/5?x" {
		t.Fatal("the wrong messages were forgotten")
	}
	if size := proto.Size(c.get("OWN6")); size > 200 {
		t.Fatalf("%d bytes are kept for a picture", size)
	}
}

func TestSentMediaCannotBeChanged(t *testing.T) {
	var c sentMediaCache
	sent := 0
	_, _ = c.record(whatsapp(&sent, nil))(context.Background(), types.EmptyJID, picture("/a?x"))
	c.get("OWN1").ImageMessage.DirectPath = proto.String("/b")
	if got := c.get("OWN1").GetImageMessage().GetDirectPath(); got != "/a?x" {
		t.Fatalf("direct path = %q", got)
	}
}

// A sender that skips the memory would only show when somebody replies to its
// media, so this reads the source.
func TestEverySenderOfMediaRemembersIt(t *testing.T) {
	withoutMedia := map[string]bool{"SendText": true, "DeleteMessage": true, "SendStickerPack": true}
	files := token.NewFileSet()
	packages, err := parser.ParseDir(files, ".", func(info fs.FileInfo) bool { return !strings.HasSuffix(info.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	uses := 0
	for _, file := range packages["clients"].Files {
		for _, decl := range file.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(function, func(node ast.Node) bool {
				if use, ok := node.(*ast.SelectorExpr); ok && use.Sel.Name == "SendMessage" {
					uses++
					if function.Name.Name != "send" && !withoutMedia[function.Name.Name] {
						t.Errorf("%s: %s must use c.send", files.Position(use.Pos()), function.Name.Name)
					}
				}
				return true
			})
		}
	}
	if uses != len(withoutMedia)+1 {
		t.Errorf("%d uses of SendMessage, want %d", uses, len(withoutMedia)+1)
	}
}

func TestCorrectedReplyIsLoggedWithoutItsAddress(t *testing.T) {
	var out bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&out)
	c := New(&whatsmeow.Client{}, config.Config{}, nil)
	for _, m := range []*message.Message{
		{Media: &waE2E.ImageMessage{Mimetype: proto.String("rahasia")}, QuoteCorrections: "directPath mediaKey"},
		{Media: &waE2E.ImageMessage{Mimetype: proto.String("rahasia")}},
	} {
		_, _ = c.DownloadMedia(context.Background(), m)
	}
	if got := out.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "directPath mediaKey") || strings.Contains(got, "rahasia") {
		t.Fatalf("log = %q", got)
	}
}
