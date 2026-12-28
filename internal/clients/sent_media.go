package clients

import (
	"context"
	"sync"

	"github.com/MapIHS/kotonehara/internal/message"
	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

// maxSentMedia limits the memory for sent media to about 4 MB.
const maxSentMedia = 1000

// sentMediaCache remembers where the files are that the bot sent last. A reply
// normally says so itself, but WhatsApp can leave that out, and the bot does
// not get its own messages as events. Nothing is kept of other people's media.
//
// The ID is enough as the key. It is random, and a private chat can change
// between a phone number and a LID.
type sentMediaCache struct {
	mu    sync.Mutex
	items map[types.MessageID]*waE2E.Message
	order []types.MessageID // oldest first
}

// record returns send with a memory for the media that was sent.
func (c *sentMediaCache) record(send sendMsgFunc) sendMsgFunc {
	return func(ctx context.Context, to types.JID, msg *waE2E.Message, extra ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		resp, err := send(ctx, to, msg, extra...)
		if err == nil {
			c.put(resp.ID, message.MediaAddress(msg))
		}
		return resp, err
	}
}

func (c *sentMediaCache) put(id types.MessageID, address *waE2E.Message) {
	if id == "" || address == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = make(map[types.MessageID]*waE2E.Message)
	}
	if _, known := c.items[id]; !known {
		c.order = append(c.order, id)
	}
	c.items[id] = address
	if len(c.order) > maxSentMedia {
		delete(c.items, c.order[0])
		c.order = c.order[1:]
	}
}

func (c *sentMediaCache) get(id types.MessageID) *waE2E.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return message.MediaAddress(c.items[id])
}

// SentMedia returns the address of media that the bot sent, or nil.
func (c *Client) SentMedia(id string) *waE2E.Message {
	return c.sentMedia.get(id)
}

// send is WA.SendMessage for messages with media.
func (c *Client) send(ctx context.Context, to types.JID, msg *waE2E.Message, extra ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
	return c.sentMedia.record(c.WA.SendMessage)(ctx, to, msg, extra...)
}
