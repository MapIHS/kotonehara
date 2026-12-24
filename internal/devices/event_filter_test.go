package devices

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/message"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestEventsOnlyRunFreshCommandsFromChats(t *testing.T) {
	var ran atomic.Int32
	commands.Register(&commands.Command{Name: "eventfiltertest", IsPrefix: true, SkipQuota: true,
		Exec: func(context.Context, *clients.Client, *message.Message, config.Config) { ran.Add(1) }})

	user := types.NewJID("6281000000001", types.DefaultUserServer)
	group := types.NewJID("120363000000000001", types.GroupServer)
	now := time.Now()
	for name, tc := range map[string]struct {
		chat types.JID
		sent time.Time
		want int32
	}{
		"private chat":       {user, now, 1},
		"group":              {group, now, 1},
		"four minutes old":   {user, now.Add(-4 * time.Minute), 1},
		"no timestamp":       {user, time.Time{}, 1},
		"six minutes old":    {user, now.Add(-6 * time.Minute), 0},
		"three days old":     {group, now.Add(-72 * time.Hour), 0},
		"status update":      {types.StatusBroadcastJID, now, 0},
		"broadcast list":     {types.NewJID("1700000000", types.BroadcastServer), now, 0},
		"newsletter/channel": {types.NewJID("120363000000000002", types.NewsletterServer), now, 0},
	} {
		t.Run(name, func(t *testing.T) {
			ran.Store(0)
			// The sender is the bot itself so the AFK lookup needs no database.
			d := New(nil, config.Config{Prefix: "."}, context.Background())
			d.registerEventHandler(nil, nil)(&events.Message{
				Info: types.MessageInfo{
					MessageSource: types.MessageSource{Chat: tc.chat, Sender: user, IsFromMe: true, IsGroup: tc.chat.Server == types.GroupServer},
					ID:            "TEST", Timestamp: tc.sent,
				},
				Message: &waE2E.Message{Conversation: proto.String(".eventfiltertest")},
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// Shutdown drops work that has not started, so wait for the queue first.
			for ctx.Err() == nil {
				d.lifecycleMu.Lock()
				queued := d.queued
				d.lifecycleMu.Unlock()
				if queued == 0 {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if err := d.Shutdown(ctx); err != nil {
				t.Fatal(err)
			}
			if got := ran.Load(); got != tc.want {
				t.Fatalf("command ran %d times, want %d", got, tc.want)
			}
		})
	}
}
