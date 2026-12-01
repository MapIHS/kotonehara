package clients

import (
	"sync"
	"time"

	"github.com/MapIHS/kotonehara/internal/message"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const (
	audioStickerCacheTTL      = 24 * time.Hour
	audioStickerCacheMaxItems = 512
)

// audioStickerCache keeps only the sticker descriptors (URLs and keys, not
// media bytes) of audio stickers. WhatsApp strips the nested audio from a
// quoted sticker, so replies need the original descriptor to find the sound.
type audioStickerCache struct {
	mu    sync.Mutex
	items map[viewOnceKey]audioStickerEntry
	order []viewOnceKey
	now   func() time.Time
}

type audioStickerEntry struct {
	sticker *waE2E.StickerMessage
	expires time.Time
}

func newAudioStickerCache() *audioStickerCache {
	return &audioStickerCache{items: make(map[viewOnceKey]audioStickerEntry), now: time.Now}
}

func (c *audioStickerCache) put(chat types.JID, id string, st *waE2E.StickerMessage) {
	if c == nil || id == "" || chat.IsEmpty() || st.GetAudioMessage() == nil {
		return
	}
	key := viewOnceKey{chat: chat.ToNonAD(), id: id}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(now)
	if _, ok := c.items[key]; ok {
		c.removeLocked(key)
	}
	for len(c.items) >= audioStickerCacheMaxItems && len(c.order) > 0 {
		c.removeLocked(c.order[0])
	}
	c.items[key] = audioStickerEntry{sticker: proto.Clone(st).(*waE2E.StickerMessage), expires: now.Add(audioStickerCacheTTL)}
	c.order = append(c.order, key)
}

func (c *audioStickerCache) get(chat types.JID, id string) (*waE2E.StickerMessage, bool) {
	if c == nil || id == "" {
		return nil, false
	}
	key := viewOnceKey{chat: chat.ToNonAD(), id: id}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(c.now())
	entry, ok := c.items[key]
	if !ok {
		return nil, false
	}
	return proto.Clone(entry.sticker).(*waE2E.StickerMessage), true
}

func (c *audioStickerCache) pruneLocked(now time.Time) {
	// Entries share one TTL, so expired keys are always at the front.
	for len(c.order) > 0 {
		entry, ok := c.items[c.order[0]]
		if ok && entry.expires.After(now) {
			return
		}
		c.removeLocked(c.order[0])
	}
}

func (c *audioStickerCache) removeLocked(key viewOnceKey) {
	delete(c.items, key)
	for i, candidate := range c.order {
		if candidate == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			return
		}
	}
}

// RememberAudioSticker records the descriptor of an incoming audio sticker.
func (c *Client) RememberAudioSticker(evt *events.Message) {
	if c == nil || evt == nil {
		return
	}
	st := message.UnwrapMessage(evt.Message).GetStickerMessage()
	c.audioStickers.put(evt.Info.Chat, string(evt.Info.ID), st)
}

// CachedAudioSticker returns the full descriptor of an audio sticker so a
// quoted copy without its nested audio can be completed.
func (c *Client) CachedAudioSticker(chat types.JID, id string) (*waE2E.StickerMessage, bool) {
	if c == nil {
		return nil, false
	}
	return c.audioStickers.get(chat, id)
}
