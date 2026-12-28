package message

import (
	"context"
	"strings"

	"github.com/MapIHS/kotonehara/internal/identity"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

type IdentityResolver func(ctx context.Context, primary, alternate types.JID) (identity.Identity, error)

type QuotedMediaCache interface {
	CachedViewOnceMessage(chat types.JID, id string) (*waE2E.Message, bool)
}

// QuotedAudioStickerCache restores the nested audio that WhatsApp drops from
// a quoted audio sticker.
type QuotedAudioStickerCache interface {
	CachedAudioSticker(chat types.JID, id string) (*waE2E.StickerMessage, bool)
}

type Parser struct {
	Client          WAClient
	ResolveIdentity IdentityResolver
	log             waLog.Logger
	cfg             config.Config
}

func NewParser(c WAClient, cfg config.Config) *Parser {
	return &Parser{
		Client: c,
		log:    waLog.Stdout("parser", "INFO", true),
		cfg:    cfg,
	}
}

func extractQuoteContext(mess *events.Message) *waE2E.ContextInfo {
	info := &waE2E.ContextInfo{
		StanzaID:      &mess.Info.ID,
		Participant:   proto.String(mess.Info.Sender.String()),
		QuotedMessage: mess.Message,
		MentionedJID:  []string{},
	}

	if ext := mess.Message.GetExtendedTextMessage(); ext != nil {
		if ctx := ext.GetContextInfo(); ctx != nil {
			info.IsForwarded = ctx.IsForwarded
			info.ForwardingScore = ctx.ForwardingScore
		}
	} else if vid := mess.Message.GetVideoMessage(); vid != nil {
		if ctx := vid.GetContextInfo(); ctx != nil {
			info.MentionedJID = ctx.MentionedJID
			info.IsForwarded = ctx.IsForwarded
			info.ForwardingScore = ctx.ForwardingScore
		}
	} else if img := mess.Message.GetImageMessage(); img != nil {
		if ctx := img.GetContextInfo(); ctx != nil {
			info.MentionedJID = ctx.MentionedJID
			info.IsForwarded = ctx.IsForwarded
			info.ForwardingScore = ctx.ForwardingScore
		}
	}

	return info
}

func quoteContextInfo(mess *events.Message) *waE2E.ContextInfo {
	return ExtractContextInfo(mess.Message)
}

func (p *Parser) Parse(ctx context.Context, mess *events.Message) *Message {
	senderIdentity := identity.New(mess.Info.Sender, mess.Info.SenderAlt)
	if p.ResolveIdentity != nil {
		if resolved, err := p.ResolveIdentity(ctx, mess.Info.Sender, mess.Info.SenderAlt); err == nil {
			senderIdentity = resolved
		}
	}
	isOwner := false
	for _, own := range p.cfg.Owners {
		ownerJID, err := identity.ParseUser(own)
		if err == nil && senderIdentity.Matches(ownerJID) {
			isOwner = true
			break
		}
	}

	body := ExtractBody(mess)

	// Strip prefix before splitting so m.Command/m.Query are always clean.
	// e.g. ".smeme test" or ". smeme test" → body for split = "smeme test"
	splitBody := body
	if pfx := strings.TrimSpace(p.cfg.Prefix); pfx != "" && strings.HasPrefix(strings.TrimSpace(body), pfx) {
		splitBody = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(body), pfx))
	}
	cmd, query := splitCommand(splitBody)
	quotedRaw := pickQuoted(mess)
	isQuotedViewOnce := IsViewOnceMessage(quotedRaw)
	quotedMsg := UnwrapMessage(quotedRaw)
	ctxInfo := quoteContextInfo(mess)
	if isQuotedViewOnce && ctxInfo.GetStanzaID() != "" {
		if cache, ok := p.Client.(QuotedMediaCache); ok {
			if original, ok := cache.CachedViewOnceMessage(mess.Info.Chat, ctxInfo.GetStanzaID()); ok {
				if mediaMsg := UnwrapMessage(original); pickMedia(mediaMsg, nil) != nil {
					quotedMsg = mediaMsg
				}
			}
		}
	}
	corrections := ""
	if cache, ok := p.Client.(SentMediaCache); ok {
		if sent := cache.SentMedia(ctxInfo.GetStanzaID()); sent != nil {
			quotedMsg, corrections = correctQuote(quotedMsg, sent)
		}
	}
	if st := quotedMsg.GetStickerMessage(); st != nil && st.GetAudioMessage() == nil && ctxInfo.GetStanzaID() != "" {
		if cache, ok := p.Client.(QuotedAudioStickerCache); ok {
			if cached, ok := cache.CachedAudioSticker(mess.Info.Chat, ctxInfo.GetStanzaID()); ok {
				quotedMsg = proto.Clone(quotedMsg).(*waE2E.Message)
				quotedMsg.StickerMessage = cached
			}
		}
	}
	media := pickMedia(quotedMsg, mess)
	if strings.EqualFold(cmd, "tomp3") {
		if audio := quotedMsg.GetAudioMessage(); audio != nil {
			media = audio
		}
	}

	isImage := mess.Message.GetImageMessage() != nil
	isVideo := mess.Message.GetVideoMessage() != nil
	isGif := mess.Message.GetImageMessage().GetMimetype() == "image/gif"

	isQuotedImage := quotedMsg != nil && quotedMsg.GetImageMessage() != nil
	isQuotedVideo := quotedMsg != nil && quotedMsg.GetVideoMessage() != nil
	isQuotedSticker := quotedMsg != nil && quotedMsg.GetStickerMessage() != nil
	isQuotedGif := quotedMsg != nil && quotedMsg.GetImageMessage() != nil && quotedMsg.GetImageMessage().GetMimetype() == "image/gif"

	isQuotedStickerGif := quotedMsg != nil && quotedMsg.GetStickerMessage() != nil && quotedMsg.GetStickerMessage().GetIsAnimated()

	msgID := extractQuoteContext(mess)
	quotedAlbumID := ""
	if quotedMsg.GetAlbumMessage() != nil {
		quotedAlbumID = ctxInfo.GetStanzaID()
	}

	parsed := &Message{
		From:           mess.Info.Chat,
		Sender:         mess.Info.Sender,
		SenderAlt:      mess.Info.SenderAlt,
		RecipientAlt:   mess.Info.RecipientAlt,
		AddressingMode: mess.Info.AddressingMode,
		Identity:       senderIdentity,
		PushName:       mess.Info.PushName,
		OwnerNumber:    p.cfg.Owners,

		IsOwner: isOwner,
		IsBot:   mess.Info.IsFromMe,
		IsGroup: mess.Info.IsGroup,

		Body:    body,
		Command: cmd,
		Query:   query,

		Media:    media,
		Message:  mess.Message,
		StanzaID: mess.Info.ID,

		IsImage: isImage,
		IsVideo: isVideo,
		IsGif:   isGif,

		QuotedMsg:        quotedMsg,
		ID:               msgID,
		QuotedAlbumID:    quotedAlbumID,
		QuoteCorrections: corrections,

		IsQuotedImage:   isQuotedImage,
		IsQuotedVideo:   isQuotedVideo,
		IsQuotedSticker: isQuotedSticker,
		IsQuotedGif:     isQuotedGif,

		IsQuotedStickerGif: isQuotedStickerGif,
		IsQuotedViewOnce:   isQuotedViewOnce,

		Msg:         mess,
		ContextInfo: ctxInfo,
	}
	parsed.Reply = func(ctx context.Context, text string, opts ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		resp, err := p.Client.SendText(ctx, mess.Info.Chat, text, msgID, opts...)
		if err != nil {
			parsed.Failed("Balasan gagal dikirim", err)
		}
		return resp, err
	}
	return parsed
}
