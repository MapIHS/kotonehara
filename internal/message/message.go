package message

import (
	"context"
	"sync"

	"github.com/MapIHS/kotonehara/internal/identity"
	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

type WAClient interface {
	SendText(ctx context.Context, to types.JID, txt string, opts *waE2E.ContextInfo, extra ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error)
}

type Message struct {
	From           types.JID
	Sender         types.JID
	SenderAlt      types.JID
	RecipientAlt   types.JID
	AddressingMode types.AddressingMode
	Identity       identity.Identity
	PushName       string
	OwnerNumber    []string

	IsOwner bool
	IsBot   bool
	IsGroup bool

	Body    string
	Command string
	Query   string

	Media    whatsmeow.DownloadableMessage
	Message  *waE2E.Message
	StanzaID string

	IsImage bool
	IsVideo bool
	IsGif   bool

	IsAdmin    bool
	IsBotAdmin bool

	QuotedMsg *waE2E.Message
	ID        *waE2E.ContextInfo
	// QuotedAlbumID is the message ID of a replied-to media album parent.
	// The parent itself carries no media; its children are looked up by ID.
	QuotedAlbumID string
	// QuoteCorrections names what a reply to media of the bot had missing or
	// wrong about the file, before it was corrected.
	QuoteCorrections string

	IsQuotedImage      bool
	IsQuotedVideo      bool
	IsQuotedSticker    bool
	IsQuotedGif        bool
	IsQuotedStickerGif bool
	IsQuotedViewOnce   bool

	ContextInfo *waE2E.ContextInfo

	Msg *events.Message

	Reply func(ctx context.Context, text string, opts ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error)

	failureMu    sync.Mutex
	failure      string
	serverFailed bool
}
