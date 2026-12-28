package clients

import (
	"context"
	"errors"
	"log"

	"github.com/MapIHS/kotonehara/internal/message"
)

// DownloadMedia downloads the media selected by the parsed command. For a
// quoted view-once message, it transparently serves the short-lived in-memory
// copy captured when the original message arrived. Media over MaxMediaBytes is
// refused with a MediaTooLargeError.
func (c *Client) DownloadMedia(ctx context.Context, m *message.Message) ([]byte, error) {
	if c == nil || c.WA == nil || m == nil || m.Media == nil {
		return nil, errors.New("media tidak tersedia")
	}
	if m.QuoteCorrections != "" {
		log.Printf("reply to media of the bot corrected: %s", m.QuoteCorrections)
	}
	if m.IsQuotedViewOnce && m.ContextInfo.GetStanzaID() != "" {
		if data, raw, ok := c.CachedViewOnce(ctx, m.From, m.ContextInfo.GetStanzaID()); ok {
			if len(data) > 0 {
				return data, nil
			}
			if original, _, _ := viewOnceDownloadable(message.UnwrapMessage(raw)); original != nil && original.GetDirectPath() != "" {
				return c.Download(ctx, original, MaxMediaBytes)
			}
		}
	}
	return c.Download(ctx, m.Media, MaxMediaBytes)
}
