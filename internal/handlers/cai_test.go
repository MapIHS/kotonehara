package handlers

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MapIHS/kotonehara/internal/cai"
	"github.com/MapIHS/kotonehara/internal/message"
	"github.com/MapIHS/kotonehara/internal/service/api"
	"github.com/jmoiron/sqlx"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	_ "modernc.org/sqlite"
)

const (
	caiGroup = "1203630000@g.us"
	caiAndi  = "628111@s.whatsapp.net"
	caiBudi  = "628222@s.whatsapp.net"
	caiGojo  = "gojo_character"
)

type fakeSend struct{ Key, ChatID, CharacterID, Text string }

type fakeCAIAPI struct {
	mu        sync.Mutex
	queries   []string
	found     []api.CAICharacter
	starts    []string
	startKeys []string
	sends     []fakeSend
	startFn   func(n int) (*api.CAIChat, error)
	sendFn    func(call fakeSend, n int) (string, error)
}

func (f *fakeCAIAPI) CAISearch(_ context.Context, query string, limit int) ([]api.CAICharacter, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	if limit != 10 {
		return nil, fmt.Errorf("limit %d", limit)
	}
	return f.found, nil
}

func (f *fakeCAIAPI) CAIStartChat(_ context.Context, key, characterID string) (*api.CAIChat, error) {
	f.mu.Lock()
	f.starts = append(f.starts, characterID)
	f.startKeys = append(f.startKeys, key)
	n := len(f.starts)
	fn := f.startFn
	f.mu.Unlock()
	if fn != nil {
		return fn(n)
	}
	return &api.CAIChat{ChatID: fmt.Sprintf("chat-%d", n), CharacterName: "Gojo", Greeting: "Yo~"}, nil
}

func (f *fakeCAIAPI) CAISend(_ context.Context, key, chatID, characterID, text string) (string, error) {
	call := fakeSend{Key: key, ChatID: chatID, CharacterID: characterID, Text: text}
	f.mu.Lock()
	f.sends = append(f.sends, call)
	n := len(f.sends)
	fn := f.sendFn
	f.mu.Unlock()
	if fn != nil {
		return fn(call, n)
	}
	return "Balasan", nil
}

func (f *fakeCAIAPI) sendCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sends)
}

type caiReply struct{ Chat, Text, ID string }

type caiHarness struct {
	t       *testing.T
	h       *caiHandler
	api     *fakeCAIAPI
	store   *cai.Store
	db      *sqlx.DB
	mu      sync.Mutex
	replies []caiReply
	next    int
}

func newCAIHarness(t *testing.T) *caiHarness {
	t.Helper()
	db, err := sqlx.Open("sqlite", filepath.Join(t.TempDir(), "cai.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	store, err := cai.New(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeCAIAPI{found: []api.CAICharacter{
		{ID: caiGojo, Name: "Satoru Gojo", Author: "xyz", Interactions: 12_000_000},
		{ID: "sukuna_character", Name: "Ryomen Sukuna", Author: "abc", Interactions: 3_400_000},
	}}
	return &caiHarness{t: t, api: fake, store: store, db: db, h: &caiHandler{
		api: fake, store: store, picks: cai.NewPicks(), gate: &cai.Gate{}, limit: cai.NewLimiter(20, 10*time.Minute), prefix: ".",
		notices: cai.NewLimiter(1, time.Minute),
	}}
}

// msg builds an incoming message. quoted is the stanza ID of the replied-to message.
func (x *caiHarness) msg(group bool, sender, push, body, quoted string) *message.Message {
	x.mu.Lock()
	x.next++
	stanza := fmt.Sprintf("IN%04d", x.next)
	x.mu.Unlock()
	from := types.NewJID(strings.TrimSuffix(sender, "@s.whatsapp.net"), types.DefaultUserServer)
	chat := from
	if group {
		chat = types.NewJID(strings.TrimSuffix(caiGroup, "@g.us"), types.GroupServer)
	}
	m := &message.Message{From: chat, Sender: from, PushName: push, IsGroup: group, Body: body, StanzaID: stanza}
	if quoted != "" {
		m.ContextInfo = &waE2E.ContextInfo{StanzaID: &quoted}
	}
	m.Reply = func(_ context.Context, text string, _ ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		x.mu.Lock()
		defer x.mu.Unlock()
		x.next++
		id := fmt.Sprintf("BOT%04d", x.next)
		x.replies = append(x.replies, caiReply{Chat: chat.String(), Text: text, ID: id})
		return whatsmeow.SendResponse{ID: types.MessageID(id)}, nil
	}
	return m
}

func (x *caiHarness) command(group bool, sender, query string) caiReply {
	m := x.msg(group, sender, "", ".cai "+query, "")
	m.Query = query
	x.h.command(context.Background(), m)
	return x.last()
}

func (x *caiHarness) commandReplying(sender, query, quoted string) caiReply {
	m := x.msg(true, sender, "", ".cai "+query, quoted)
	m.Query = query
	x.h.command(context.Background(), m)
	return x.last()
}

func (x *caiHarness) last() caiReply {
	x.t.Helper()
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(x.replies) == 0 {
		x.t.Fatal("no reply sent")
	}
	return x.replies[len(x.replies)-1]
}

func (x *caiHarness) replyCount() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.replies)
}

func (x *caiHarness) activate(owner string) {
	x.t.Helper()
	ctx := context.Background()
	if err := x.store.SaveChat(ctx, cai.UserScope(owner), caiGojo, cai.Chat{ChatID: "chat-existing", CharacterName: "Gojo"}); err != nil {
		x.t.Fatal(err)
	}
	if err := x.store.SetActive(ctx, owner, cai.Active{CharacterID: caiGojo, CharacterName: "Gojo"}); err != nil {
		x.t.Fatal(err)
	}
}

func TestCAISearchThenPickStartsChatInPrivate(t *testing.T) {
	x := newCAIHarness(t)
	list := x.command(false, caiAndi, "gojo")
	for _, want := range []string{`Hasil "gojo":`, "1. Satoru Gojo · by xyz · 12jt chat", "2. Ryomen Sukuna · by abc · 3,4jt chat", "Balas angka untuk memilih."} {
		if !strings.Contains(list.Text, want) {
			t.Fatalf("list missing %q:\n%s", want, list.Text)
		}
	}
	if !x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "1", "")) {
		t.Fatal("number not handled")
	}
	if len(x.api.starts) != 1 || x.api.starts[0] != caiGojo {
		t.Fatalf("starts = %v", x.api.starts)
	}
	if got := x.last().Text; got != "*Gojo*\nYo~" {
		t.Fatalf("greeting = %q", got)
	}
	active, ok, err := x.store.Active(context.Background(), caiAndi)
	if err != nil || !ok || active.CharacterID != caiGojo {
		t.Fatalf("active = %#v %v %v", active, ok, err)
	}
	if chat, ok, _ := x.store.Chat(context.Background(), cai.UserScope(caiAndi), caiGojo); !ok || chat.ChatID != "chat-1" {
		t.Fatalf("chat not saved: %#v", chat)
	}
}

func TestCAITrendingWithoutQuery(t *testing.T) {
	x := newCAIHarness(t)
	if list := x.command(false, caiAndi, ""); !strings.HasPrefix(list.Text, "Karakter trending:") {
		t.Fatalf("list = %q", list.Text)
	}
	if x.api.queries[0] != "" {
		t.Fatalf("query = %q", x.api.queries[0])
	}
}

func TestCAIPrivateForwardsPlainText(t *testing.T) {
	x := newCAIHarness(t)
	x.activate(caiAndi)
	m := x.msg(false, caiAndi, "Andi", "halo", "")
	if !x.h.handle(context.Background(), m) {
		t.Fatal("not handled")
	}
	want := fakeSend{Key: caiIdempotencyKey(m.From.String(), m.StanzaID), ChatID: "chat-existing", CharacterID: caiGojo, Text: "halo"}
	if len(x.api.sends) != 1 || x.api.sends[0] != want {
		t.Fatalf("sends = %#v", x.api.sends)
	}
	if got := x.last().Text; got != "*Gojo*\nBalasan" {
		t.Fatalf("reply = %q", got)
	}
}

func TestCAIPrivateIgnoresTextWithoutActiveCharacter(t *testing.T) {
	x := newCAIHarness(t)
	if x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "halo", "")) {
		t.Fatal("handled without an active character")
	}
	if x.api.sendCount() != 0 || x.replyCount() != 0 {
		t.Fatal("message reached c.ai or got a reply")
	}
}

func TestCAIIgnoresPrefixedText(t *testing.T) {
	x := newCAIHarness(t)
	x.activate(caiAndi)
	if x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", ".yt lagu", "")) {
		t.Fatal("prefixed text handled")
	}
	if x.api.sendCount() != 0 {
		t.Fatal("prefixed text sent to the character")
	}
}

func TestCAIContinuesExistingChatWithoutCreating(t *testing.T) {
	x := newCAIHarness(t)
	_ = x.store.SaveChat(context.Background(), cai.UserScope(caiAndi), caiGojo, cai.Chat{ChatID: "chat-old", CharacterName: "Gojo"})
	x.command(false, caiAndi, "gojo")
	x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "1", ""))
	if len(x.api.starts) != 0 {
		t.Fatal("created a new chat instead of continuing")
	}
	if got := x.last().Text; !strings.HasPrefix(got, "*Gojo*\n") || !strings.Contains(got, "Melanjutkan obrolan sebelumnya") {
		t.Fatalf("reply = %q", got)
	}
	if active, ok, _ := x.store.Active(context.Background(), caiAndi); !ok || active.CharacterID != caiGojo {
		t.Fatal("character not active")
	}
}

func TestCAIGroupIgnoresPlainText(t *testing.T) {
	x := newCAIHarness(t)
	x.activate(caiAndi)
	if x.h.handle(context.Background(), x.msg(true, caiAndi, "Andi", "halo semua", "")) {
		t.Fatal("plain group text handled")
	}
	if x.h.handle(context.Background(), x.msg(true, caiAndi, "Andi", "1", "")) {
		t.Fatal("plain number in a group handled")
	}
	if x.api.sendCount() != 0 || len(x.api.starts) != 0 {
		t.Fatal("group text reached c.ai")
	}
}

func TestCAIGroupPickRequiresReplyToList(t *testing.T) {
	x := newCAIHarness(t)
	list := x.command(true, caiAndi, "gojo")
	if x.h.handle(context.Background(), x.msg(true, caiAndi, "Andi", "1", "")) {
		t.Fatal("number without reply handled")
	}
	if !x.h.handle(context.Background(), x.msg(true, caiAndi, "Andi", "1", list.ID)) {
		t.Fatal("reply to the list not handled")
	}
	greeting := x.last()
	if greeting.Text != "*Gojo*\nYo~" {
		t.Fatalf("greeting = %q", greeting.Text)
	}
	scope, character, ok, err := x.store.LookupMessage(context.Background(), greeting.Chat, greeting.ID)
	if err != nil || !ok || scope != cai.GroupScope(greeting.Chat) || character != caiGojo {
		t.Fatalf("greeting not recorded: %q %q %v %v", scope, character, ok, err)
	}
	if _, ok, _ := x.store.Active(context.Background(), caiAndi); ok {
		t.Fatal("group pick turned on private mode")
	}
}

func TestCAIGroupReplyForwardsWithSenderName(t *testing.T) {
	x := newCAIHarness(t)
	ctx := context.Background()
	group := types.NewJID(strings.TrimSuffix(caiGroup, "@g.us"), types.GroupServer).String()
	_ = x.store.SaveChat(ctx, cai.GroupScope(group), caiGojo, cai.Chat{ChatID: "chat-group", CharacterName: "Gojo"})
	_ = x.store.RecordMessage(ctx, group, "GOJOMSG", cai.GroupScope(group), caiGojo)
	if !x.h.handle(ctx, x.msg(true, caiBudi, "Budi", "lu bisa kalah ga?", "GOJOMSG")) {
		t.Fatal("reply to the character not handled")
	}
	if len(x.api.sends) != 1 || x.api.sends[0].Text != "Budi: lu bisa kalah ga?" || x.api.sends[0].ChatID != "chat-group" {
		t.Fatalf("sends = %#v", x.api.sends)
	}
	reply := x.last()
	if _, _, ok, _ := x.store.LookupMessage(ctx, group, reply.ID); !ok {
		t.Fatal("character reply not recorded for later replies")
	}
	x.h.handle(ctx, x.msg(true, caiAndi, "", "aku juga", reply.ID))
	if len(x.api.sends) != 2 || x.api.sends[1].Text != "Seseorang: aku juga" {
		t.Fatalf("sends = %#v", x.api.sends)
	}
}

func TestCAIGroupIgnoresUnknownReply(t *testing.T) {
	x := newCAIHarness(t)
	if x.h.handle(context.Background(), x.msg(true, caiBudi, "Budi", "apa?", "UNKNOWN")) {
		t.Fatal("reply to an unknown message handled")
	}
	if x.replyCount() != 0 || x.api.sendCount() != 0 {
		t.Fatal("unknown reply produced output")
	}
}

func TestCAIBusyScopeRepliesWait(t *testing.T) {
	x := newCAIHarness(t)
	x.activate(caiAndi)
	started, release := make(chan struct{}), make(chan struct{})
	x.api.sendFn = func(_ fakeSend, n int) (string, error) {
		if n == 1 {
			close(started)
			<-release
		}
		return "Balasan", nil
	}
	done := make(chan struct{})
	go func() {
		x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "pertama", ""))
		close(done)
	}()
	<-started
	if !x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "kedua", "")) {
		t.Fatal("busy message not handled")
	}
	if got := x.last().Text; got != "Tunggu balasan sebelumnya dulu ya." {
		t.Fatalf("reply = %q", got)
	}
	close(release)
	<-done
	if x.api.sendCount() != 1 {
		t.Fatalf("sends = %d", x.api.sendCount())
	}
}

func TestCAIRateLimitAfterTwentyMessages(t *testing.T) {
	x := newCAIHarness(t)
	x.activate(caiAndi)
	for i := range 20 {
		x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", fmt.Sprintf("pesan %d", i), ""))
	}
	x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "pesan 21", ""))
	if got := x.last().Text; got != "Pelan-pelan ya, maksimal 20 pesan ke karakter per 10 menit." {
		t.Fatalf("reply = %q", got)
	}
	if x.api.sendCount() != 20 {
		t.Fatalf("sends = %d", x.api.sendCount())
	}
}

func TestCAIRejectsTextOverLimit(t *testing.T) {
	x := newCAIHarness(t)
	x.activate(caiAndi)
	x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", strings.Repeat("a", 2001), ""))
	if got := x.last().Text; got != "Pesannya kepanjangan, maksimal 2000 karakter." {
		t.Fatalf("reply = %q", got)
	}
	// An emoji is two UTF-16 units, as Hararest counts it.
	x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", strings.Repeat("a", 1999)+"😀", ""))
	if x.api.sendCount() != 0 {
		t.Fatal("over-long text sent")
	}
	x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", strings.Repeat("a", 2000), ""))
	if x.api.sendCount() != 1 {
		t.Fatal("2000-character text refused")
	}
}

func TestCAIFailureReleasesScope(t *testing.T) {
	x := newCAIHarness(t)
	x.activate(caiAndi)
	x.api.sendFn = func(_ fakeSend, n int) (string, error) {
		if n == 1 {
			return "", errors.New("hararest job 410")
		}
		return "Balasan", nil
	}
	x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "halo", ""))
	if got := x.last().Text; got != "Karakter gagal membalas. Coba kirim lagi." {
		t.Fatalf("reply = %q", got)
	}
	x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "halo lagi", ""))
	if got := x.last().Text; got != "*Gojo*\nBalasan" {
		t.Fatalf("scope still locked: %q", got)
	}
}

func TestCAIShowsHararestFailureMessage(t *testing.T) {
	x := newCAIHarness(t)
	x.activate(caiAndi)
	x.api.sendFn = func(fakeSend, int) (string, error) {
		return "", &api.CAIFailure{Code: "filtered", Message: "Pesan ini ditolak filter c.ai. Coba kalimat lain."}
	}
	x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "halo", ""))
	if got := x.last().Text; got != "Pesan ini ditolak filter c.ai. Coba kalimat lain." {
		t.Fatalf("reply = %q", got)
	}
}

func TestCAIChatNotFoundRecreatesOnce(t *testing.T) {
	x := newCAIHarness(t)
	x.activate(caiAndi)
	notFound := &api.CAIFailure{Code: "chat_not_found", Message: "Obrolan tidak ditemukan di c.ai."}
	x.api.sendFn = func(call fakeSend, n int) (string, error) {
		if n == 1 {
			return "", notFound
		}
		return "Balasan baru", nil
	}
	m := x.msg(false, caiAndi, "Andi", "halo", "")
	x.h.handle(context.Background(), m)
	if len(x.api.starts) != 1 || len(x.api.sends) != 2 {
		t.Fatalf("starts %d sends %d", len(x.api.starts), len(x.api.sends))
	}
	key := caiIdempotencyKey(m.From.String(), m.StanzaID)
	if x.api.sends[1].ChatID != "chat-1" || x.api.sends[1].Key != key+"-r" {
		t.Fatalf("resend = %#v", x.api.sends[1])
	}
	if chat, _, _ := x.store.Chat(context.Background(), cai.UserScope(caiAndi), caiGojo); chat.ChatID != "chat-1" {
		t.Fatalf("new chat not saved: %#v", chat)
	}
	if got := x.last().Text; got != "*Gojo*\nBalasan baru" {
		t.Fatalf("reply = %q", got)
	}

	x.api.sendFn = func(fakeSend, int) (string, error) { return "", notFound }
	x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "halo lagi", ""))
	if len(x.api.starts) != 2 || len(x.api.sends) != 4 {
		t.Fatalf("recreated more than once: starts %d sends %d", len(x.api.starts), len(x.api.sends))
	}
	if got := x.last().Text; got != notFound.Message {
		t.Fatalf("reply = %q", got)
	}
}

func TestCAIStopEndsPrivateMode(t *testing.T) {
	x := newCAIHarness(t)
	if got := x.command(false, caiAndi, "stop").Text; got != "Kamu tidak sedang ngobrol dengan karakter." {
		t.Fatalf("stop without mode = %q", got)
	}
	x.activate(caiAndi)
	x.command(false, caiAndi, "stop")
	if x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "halo", "")) {
		t.Fatal("still forwarding after stop")
	}
	if got := x.command(true, caiAndi, "stop").Text; got != "Di grup, cukup berhenti reply ke pesan karakter." {
		t.Fatalf("group stop = %q", got)
	}
}

func TestCAIResetStartsNewChat(t *testing.T) {
	x := newCAIHarness(t)
	ctx := context.Background()
	x.activate(caiAndi)
	if got := x.command(false, caiAndi, "reset").Text; got != "*Gojo*\nYo~" {
		t.Fatalf("private reset reply = %q", got)
	}
	if chat, _, _ := x.store.Chat(ctx, cai.UserScope(caiAndi), caiGojo); chat.ChatID != "chat-1" {
		t.Fatalf("private chat not replaced: %#v", chat)
	}

	group := types.NewJID(strings.TrimSuffix(caiGroup, "@g.us"), types.GroupServer).String()
	_ = x.store.SaveChat(ctx, cai.GroupScope(group), caiGojo, cai.Chat{ChatID: "chat-group", CharacterName: "Gojo"})
	_ = x.store.RecordMessage(ctx, group, "GOJOMSG", cai.GroupScope(group), caiGojo)
	if got := x.commandReplying(caiBudi, "reset", "").Text; !strings.Contains(got, "Reply pesan karakter") {
		t.Fatalf("group reset without reply = %q", got)
	}
	reply := x.commandReplying(caiBudi, "reset", "GOJOMSG")
	if reply.Text != "*Gojo*\nYo~" {
		t.Fatalf("group reset reply = %q", reply.Text)
	}
	if chat, _, _ := x.store.Chat(ctx, cai.GroupScope(group), caiGojo); chat.ChatID != "chat-2" {
		t.Fatalf("group chat not replaced: %#v", chat)
	}
	if _, _, ok, _ := x.store.LookupMessage(ctx, group, reply.ID); !ok {
		t.Fatal("new greeting not recorded")
	}
}

func TestCAIIdempotencyKeyIsStablePerMessage(t *testing.T) {
	first := caiIdempotencyKey(caiAndi, "3EB0ABC")
	if first != caiIdempotencyKey(caiAndi, "3EB0ABC") {
		t.Fatal("key not stable")
	}
	if first == caiIdempotencyKey(caiGroup, "3EB0ABC") {
		t.Fatal("same message id in another chat shares a key")
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`).MatchString(first + "-r") {
		t.Fatalf("key %q not accepted by Hararest", first)
	}
}

func TestCAICapsConcurrentRequests(t *testing.T) {
	x := newCAIHarness(t)
	x.h.inflight = make(chan struct{}, 1)
	x.activate(caiAndi)
	x.activate(caiBudi)
	started, release := make(chan struct{}), make(chan struct{})
	x.api.sendFn = func(_ fakeSend, n int) (string, error) {
		if n == 1 {
			close(started)
			<-release
		}
		return "Balasan", nil
	}
	done := make(chan struct{})
	go func() {
		x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "halo", ""))
		close(done)
	}()
	<-started
	x.h.handle(context.Background(), x.msg(false, caiBudi, "Budi", "halo", ""))
	if got := x.last().Text; got != "Karakter lagi melayani banyak orang. Coba lagi sebentar lagi." {
		t.Fatalf("reply = %q", got)
	}
	close(release)
	<-done
	x.h.handle(context.Background(), x.msg(false, caiBudi, "Budi", "halo lagi", ""))
	if got := x.last().Text; got != "*Gojo*\nBalasan" {
		t.Fatalf("slot not released: %q", got)
	}
}

func TestCAIStopAndResetCostNoQuota(t *testing.T) {
	for query, free := range map[string]bool{"stop": true, " Reset ": true, "STOP": true, "gojo": false, "": false, "stop gojo": false} {
		if caiFreeQuery(query) != free {
			t.Errorf("caiFreeQuery(%q) = %v", query, !free)
		}
	}
}

func TestCAIForwardsEllipsisText(t *testing.T) {
	x := newCAIHarness(t)
	x.activate(caiAndi)
	for _, text := range []string{"...aku takut", "..iya", "...", ". halo"} {
		if !x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", text, "")) {
			t.Fatalf("%q not forwarded", text)
		}
	}
	if got := len(x.api.sends); got != 4 {
		t.Fatalf("sends = %d", got)
	}
	for _, text := range []string{".yt lagu", ".Menu", ".2"} {
		if x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", text, "")) {
			t.Fatalf("command-like %q forwarded", text)
		}
	}
}

func (x *caiHarness) count(text string) int {
	x.mu.Lock()
	defer x.mu.Unlock()
	n := 0
	for _, reply := range x.replies {
		if reply.Text == text {
			n++
		}
	}
	return n
}

func TestCAIRefusalsAreThrottledAndFree(t *testing.T) {
	x := newCAIHarness(t)
	x.activate(caiAndi)
	started, release := make(chan struct{}), make(chan struct{})
	x.api.sendFn = func(_ fakeSend, n int) (string, error) {
		if n == 1 {
			close(started)
			<-release
		}
		return "Balasan", nil
	}
	done := make(chan struct{})
	go func() {
		x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", "pertama", ""))
		close(done)
	}()
	<-started
	for i := range 5 {
		x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", fmt.Sprintf("sela %d", i), ""))
	}
	if got := x.count(caiTextBusy); got != 1 {
		t.Fatalf("busy notices = %d, want 1", got)
	}
	close(release)
	<-done
	// Refused messages did not use the 20-message budget.
	for i := range 19 {
		x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", fmt.Sprintf("pesan %d", i), ""))
	}
	if got := x.api.sendCount(); got != 20 {
		t.Fatalf("sends = %d, want 20", got)
	}
	for i := range 3 {
		x.h.handle(context.Background(), x.msg(false, caiAndi, "Andi", fmt.Sprintf("lebih %d", i), ""))
	}
	if got := x.count(caiTextRate); got != 1 {
		t.Fatalf("rate notices = %d, want 1", got)
	}
}

// seedGroupCharacters makes characters look active in the test group.
func (x *caiHarness) seedGroupCharacters(ids ...string) {
	x.t.Helper()
	ctx := context.Background()
	group := types.NewJID(strings.TrimSuffix(caiGroup, "@g.us"), types.GroupServer).String()
	for i, id := range ids {
		if err := x.store.SaveChat(ctx, cai.GroupScope(group), id, cai.Chat{ChatID: "chat-" + id, CharacterName: "Char " + id}); err != nil {
			x.t.Fatal(err)
		}
		if err := x.store.RecordMessage(ctx, group, fmt.Sprintf("SEED%d", i), cai.GroupScope(group), id); err != nil {
			x.t.Fatal(err)
		}
	}
}

func TestCAIGroupCapsActiveCharacters(t *testing.T) {
	x := newCAIHarness(t)
	x.seedGroupCharacters("a_char", "b_char", "c_char")
	// Gojo talked here long ago: its old chat does not let it skip the cap.
	group := types.NewJID(strings.TrimSuffix(caiGroup, "@g.us"), types.GroupServer).String()
	_ = x.store.SaveChat(context.Background(), cai.GroupScope(group), caiGojo, cai.Chat{ChatID: "old", CharacterName: "Gojo"})
	list := x.command(true, caiAndi, "gojo")
	if !x.h.handle(context.Background(), x.msg(true, caiAndi, "Andi", "1", list.ID)) {
		t.Fatal("pick not handled")
	}
	if len(x.api.starts) != 0 {
		t.Fatalf("a fourth character was started: %v", x.api.starts)
	}
	got := x.last().Text
	if !strings.HasPrefix(got, "Grup ini sudah punya 3 karakter aktif: ") ||
		!strings.HasSuffix(got, ".\nReply pesan salah satunya untuk ngobrol. Karakter baru bisa dibuka setelah salah satunya sepi 24 jam.") {
		t.Fatalf("reply = %q", got)
	}
	for _, name := range []string{"Char a_char", "Char b_char", "Char c_char"} {
		if !strings.Contains(got, name) {
			t.Fatalf("reply misses %s: %q", name, got)
		}
	}

	// An active character can still be picked again.
	x.api.found = []api.CAICharacter{{ID: "b_char", Name: "Char b_char"}}
	list = x.command(true, caiBudi, "b")
	x.h.handle(context.Background(), x.msg(true, caiBudi, "Budi", "1", list.ID))
	if got := x.last().Text; !strings.HasPrefix(got, "*Char b_char*\n") {
		t.Fatalf("active character refused: %q", got)
	}
}

func TestCAIGroupAllowsNewCharacterBelowCap(t *testing.T) {
	x := newCAIHarness(t)
	x.seedGroupCharacters("a_char", "b_char")
	list := x.command(true, caiAndi, "gojo")
	x.h.handle(context.Background(), x.msg(true, caiAndi, "Andi", "1", list.ID))
	if got := x.last().Text; got != "*Gojo*\nYo~" {
		t.Fatalf("third character refused: %q", got)
	}
}

func TestCAIGroupOpensOneNewCharacterAtATime(t *testing.T) {
	x := newCAIHarness(t)
	x.seedGroupCharacters("a_char", "b_char")
	started, release := make(chan struct{}), make(chan struct{})
	x.api.startFn = func(n int) (*api.CAIChat, error) {
		if n == 1 {
			close(started)
			<-release
		}
		return &api.CAIChat{ChatID: fmt.Sprintf("chat-%d", n), CharacterName: "Gojo", Greeting: "Yo~"}, nil
	}
	andiList := x.command(true, caiAndi, "gojo")
	x.api.found = []api.CAICharacter{{ID: "sukuna_char", Name: "Sukuna"}}
	budiList := x.command(true, caiBudi, "sukuna")
	done := make(chan struct{})
	go func() {
		x.h.handle(context.Background(), x.msg(true, caiAndi, "Andi", "1", andiList.ID))
		close(done)
	}()
	<-started
	x.h.handle(context.Background(), x.msg(true, caiBudi, "Budi", "1", budiList.ID))
	if got := x.last().Text; got != "Karakter lain sedang dibuka di grup ini. Coba lagi sebentar." {
		t.Fatalf("reply = %q", got)
	}
	close(release)
	<-done
}

func TestCAIGroupCapAppliesToOldCharacterMessages(t *testing.T) {
	x := newCAIHarness(t)
	x.seedGroupCharacters("a_char", "b_char", "c_char")
	ctx := context.Background()
	group := types.NewJID(strings.TrimSuffix(caiGroup, "@g.us"), types.GroupServer).String()
	_ = x.store.SaveChat(ctx, cai.GroupScope(group), caiGojo, cai.Chat{ChatID: "old", CharacterName: "Gojo"})
	// Gojo spoke here two days ago: the reply still resolves, but Gojo is not active.
	if _, err := x.db.ExecContext(ctx, `INSERT INTO cai_messages (chat_jid, message_id, scope, character_id, created_at) VALUES (?, ?, ?, ?, ?)`,
		group, "OLDGOJO", cai.GroupScope(group), caiGojo, time.Now().Add(-48*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if !x.h.handle(ctx, x.msg(true, caiBudi, "Budi", "masih inget aku?", "OLDGOJO")) {
		t.Fatal("reply not handled")
	}
	if got := x.last().Text; !strings.HasPrefix(got, "Grup ini sudah punya 3 karakter aktif: ") {
		t.Fatalf("reply = %q", got)
	}
	x.commandReplying(caiBudi, "reset", "OLDGOJO")
	if got := x.last().Text; !strings.HasPrefix(got, "Grup ini sudah punya 3 karakter aktif: ") {
		t.Fatalf("reset reply = %q", got)
	}
	if x.api.sendCount() != 0 || len(x.api.starts) != 0 {
		t.Fatalf("old character reached c.ai: sends=%d starts=%v", x.api.sendCount(), x.api.starts)
	}
}
