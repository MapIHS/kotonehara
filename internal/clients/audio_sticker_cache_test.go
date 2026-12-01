package clients

import (
	"testing"
	"time"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

func audioSticker(path string) *waE2E.StickerMessage {
	return &waE2E.StickerMessage{
		DirectPath: proto.String(path),
		Audio:      &waE2E.StickerMessage_AudioMessage{AudioMessage: &waE2E.AudioMessage{DirectPath: proto.String(path + "/aud")}},
	}
}

func TestAudioStickerCacheStoresOnlyAudioStickers(t *testing.T) {
	c := newAudioStickerCache()
	chat := types.NewJID("628123456789", types.DefaultUserServer)
	c.put(chat, "plain", &waE2E.StickerMessage{DirectPath: proto.String("/plain")})
	if _, ok := c.get(chat, "plain"); ok {
		t.Fatal("sticker without audio must not be cached")
	}

	device := chat
	device.Device = 3
	c.put(device, "a", audioSticker("/a"))
	st, ok := c.get(chat, "a")
	if !ok || st.GetAudioMessage().GetDirectPath() != "/a/aud" {
		t.Fatalf("get = %v, %v", st, ok)
	}
	st.DirectPath = proto.String("/mutated")
	if again, _ := c.get(chat, "a"); again.GetDirectPath() != "/a" {
		t.Fatal("cache returned shared proto")
	}
}

func TestAudioStickerCacheExpiresAndEvicts(t *testing.T) {
	now := time.Unix(1000, 0)
	c := newAudioStickerCache()
	c.now = func() time.Time { return now }
	chat := types.NewJID("628123456789", types.DefaultUserServer)

	c.put(chat, "old", audioSticker("/old"))
	now = now.Add(audioStickerCacheTTL)
	if _, ok := c.get(chat, "old"); ok {
		t.Fatal("expired entry returned")
	}

	for i := range audioStickerCacheMaxItems + 1 {
		c.put(chat, string(rune('A'+i%26))+string(rune(i)), audioSticker("/x"))
	}
	if len(c.items) != audioStickerCacheMaxItems || len(c.order) != audioStickerCacheMaxItems {
		t.Fatalf("items=%d order=%d", len(c.items), len(c.order))
	}
}
