package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/MapIHS/kotonehara/internal/cai"
	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/identity"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/message"
	"github.com/MapIHS/kotonehara/internal/service/api"
	"github.com/google/uuid"
)

const (
	caiSearchLimit = 10
	caiMaxText     = 2000
	caiWorkTimeout = 3 * time.Minute

	caiTextBusy      = "Tunggu balasan sebelumnya dulu ya."
	caiTextRate      = "Pelan-pelan ya, maksimal 20 pesan ke karakter per 10 menit."
	caiTextFailed    = "Karakter gagal membalas. Coba kirim lagi."
	caiTextTooLong   = "Pesannya kepanjangan, maksimal 2000 karakter."
	caiTextNoMode    = "Kamu tidak sedang ngobrol dengan karakter."
	caiTextGroupStop = "Di grup, cukup berhenti reply ke pesan karakter."
	caiTextCrowded   = "Karakter lagi melayani banyak orang. Coba lagi sebentar lagi."
	caiTextOpening   = "Karakter lain sedang dibuka di grup ini. Coba lagi sebentar."

	// A group keeps at most caiGroupMaxCharacters characters that spoke within
	// caiGroupWindow; another one can join once one of them goes quiet.
	caiGroupMaxCharacters = 3
	caiGroupWindow        = 24 * time.Hour

	// caiMaxInflight bounds c.ai requests waiting at once, so slow replies
	// cannot take every message-handler slot from other commands.
	caiMaxInflight = 8
)

type caiAPI interface {
	CAISearch(ctx context.Context, query string, limit int) ([]api.CAICharacter, error)
	CAIStartChat(ctx context.Context, key, characterID string) (*api.CAIChat, error)
	CAISend(ctx context.Context, key, chatID, characterID, text string) (string, error)
}

type caiHandler struct {
	api    caiAPI
	store  *cai.Store
	picks  *cai.Picks
	gate   *cai.Gate
	limit  *cai.Limiter
	prefix string
	// inflight holds one token per c.ai request in progress; nil means no cap.
	inflight chan struct{}
	// notices limits each kind of refusal to one reply per user per minute, so
	// someone who keeps typing does not make the bot send a flood of messages.
	notices *cai.Limiter
}

// Search lists, busy chats and message counts are shared by every message.
var (
	caiPicks    = cai.NewPicks()
	caiGate     = &cai.Gate{}
	caiLimiter  = cai.NewLimiter(20, 10*time.Minute)
	caiInflight = make(chan struct{}, caiMaxInflight)
	caiNotices  = cai.NewLimiter(1, time.Minute)
)

func caiHandlerFor(cfg config.Config) *caiHandler {
	store := cai.Default()
	if store == nil {
		return nil
	}
	return &caiHandler{
		api: api.Shared(cfg.BASEApiURL, 20*time.Second), store: store,
		picks: caiPicks, gate: caiGate, limit: caiLimiter, prefix: strings.TrimSpace(cfg.Prefix),
		inflight: caiInflight, notices: caiNotices,
	}
}

// HandleCAI routes a message that is not a command: a number picking from a
// search list, text for the active character in a private chat, or a reply to a
// character's message in a group. Anything else is left alone.
func HandleCAI(ctx context.Context, _ *clients.Client, m *message.Message, cfg config.Config) {
	if h := caiHandlerFor(cfg); h != nil {
		h.handle(ctx, m)
	}
}

func caiCmd(ctx context.Context, _ *clients.Client, m *message.Message, cfg config.Config) {
	h := caiHandlerFor(cfg)
	if h == nil {
		m.Fail(ctx, "Fitur c.ai belum siap.", nil)
		return
	}
	h.command(ctx, m)
}

// caiIdempotencyKey ties a c.ai request to one WhatsApp message, so a message
// WhatsApp delivers twice still produces a single turn.
func caiIdempotencyKey(chat, messageID string) string {
	sum := sha256.Sum256([]byte(chat + "|" + messageID))
	return "cai-" + hex.EncodeToString(sum[:])[:40]
}

func caiOwner(m *message.Message) string {
	if owner := identity.Normalize(m.Identity.Primary); !owner.IsEmpty() {
		return owner.String()
	}
	return m.Sender.ToNonAD().String()
}

func (h *caiHandler) messageKey(m *message.Message) string {
	if m.StanzaID == "" {
		return "cai-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	return caiIdempotencyKey(m.From.String(), m.StanzaID)
}

func (h *caiHandler) handle(ctx context.Context, m *message.Message) bool {
	if m == nil || m.IsBot {
		return false
	}
	text := strings.TrimSpace(m.Body)
	if text == "" || h.looksLikeCommand(text) {
		return false
	}
	chat, owner, quoted := m.From.String(), caiOwner(m), m.ContextInfo.GetStanzaID()

	if m.IsGroup {
		if quoted == "" {
			return false
		}
		if pick, ok := h.picks.Take(chat, owner, quoted, text, true); ok {
			h.choose(ctx, m, cai.GroupScope(chat), pick, "")
			return true
		}
		scope, characterID, ok, err := h.store.LookupMessage(ctx, chat, quoted)
		if err != nil {
			log.Printf("cai lookup: %v", err)
			return false
		}
		if !ok {
			return false
		}
		name := strings.TrimSpace(m.PushName)
		if name == "" {
			name = "Seseorang"
		}
		h.forward(ctx, m, scope, characterID, name+": "+text)
		return true
	}

	if pick, ok := h.picks.Take(chat, owner, quoted, text, false); ok {
		h.choose(ctx, m, cai.UserScope(owner), pick, owner)
		return true
	}
	active, ok, err := h.store.Active(ctx, owner)
	if err != nil {
		log.Printf("cai active: %v", err)
		return false
	}
	if !ok {
		return false
	}
	if err := h.store.Touch(ctx, owner); err != nil {
		log.Printf("cai touch: %v", err)
	}
	h.forward(ctx, m, cai.UserScope(owner), active.CharacterID, text)
	return true
}

// looksLikeCommand reports text such as ".yt lagu": the prefix directly followed
// by a letter or digit. "...iya" or ". halo" are ordinary chat and go through.
func (h *caiHandler) looksLikeCommand(text string) bool {
	if h.prefix == "" || !strings.HasPrefix(text, h.prefix) {
		return false
	}
	next, _ := utf8.DecodeRuneInString(text[len(h.prefix):])
	return unicode.IsLetter(next) || unicode.IsDigit(next)
}

func (h *caiHandler) command(ctx context.Context, m *message.Message) {
	query := strings.TrimSpace(m.Query)
	switch strings.ToLower(query) {
	case "stop":
		h.stop(ctx, m)
	case "reset":
		h.reset(ctx, m)
	default:
		h.search(ctx, m, query)
	}
}

func (h *caiHandler) search(ctx context.Context, m *message.Message, query string) {
	characters, err := h.api.CAISearch(ctx, query, caiSearchLimit)
	if err != nil {
		log.Printf("cai search: %v", err)
		m.Fail(ctx, "Pencarian karakter gagal. Coba lagi nanti.", err)
		return
	}
	if len(characters) == 0 {
		m.Fail(ctx, "Karakter tidak ditemukan. Coba kata kunci lain.", nil)
		return
	}
	var b strings.Builder
	if query == "" {
		b.WriteString("Karakter trending:\n")
	} else {
		fmt.Fprintf(&b, "Hasil %q:\n", query)
	}
	picks := make([]cai.Pick, 0, len(characters))
	for i, character := range characters {
		fmt.Fprintf(&b, "%d. %s", i+1, character.Name)
		if character.Author != "" {
			fmt.Fprintf(&b, " · by %s", character.Author)
		}
		fmt.Fprintf(&b, " · %s chat\n", caiCount(character.Interactions))
		picks = append(picks, cai.Pick{ID: character.ID, Name: character.Name})
	}
	b.WriteString("\nBalas angka untuk memilih.")
	resp, err := m.Reply(ctx, b.String())
	if err != nil {
		return
	}
	h.picks.Put(m.From.String(), caiOwner(m), string(resp.ID), picks)
}

// caiCount formats interaction counts the Indonesian way: 950, 12rb, 3,4jt.
func caiCount(n int64) string {
	format := func(value float64, unit string) string {
		if value < 10 && value != float64(int64(value)) {
			return strings.Replace(strconv.FormatFloat(value, 'f', 1, 64), ".", ",", 1) + unit
		}
		return strconv.FormatInt(int64(value), 10) + unit
	}
	switch {
	case n >= 1_000_000:
		return format(float64(n/100_000)/10, "jt")
	case n >= 1_000:
		return format(float64(n/100)/10, "rb")
	default:
		return strconv.FormatInt(n, 10)
	}
}

func (h *caiHandler) stop(ctx context.Context, m *message.Message) {
	if m.IsGroup {
		m.Fail(ctx, caiTextGroupStop, nil)
		return
	}
	cleared, err := h.store.ClearActive(ctx, caiOwner(m))
	if err != nil {
		log.Printf("cai stop: %v", err)
		m.Fail(ctx, caiTextFailed, err)
		return
	}
	if !cleared {
		m.Fail(ctx, caiTextNoMode, err)
		return
	}
	_, _ = m.Reply(ctx, "Mode karakter dimatikan. Ketik "+h.prefix+"cai untuk mencari karakter lagi.")
}

func (h *caiHandler) reset(ctx context.Context, m *message.Message) {
	if m.IsGroup {
		quoted := m.ContextInfo.GetStanzaID()
		scope, characterID, ok, err := "", "", false, error(nil)
		if quoted != "" {
			scope, characterID, ok, err = h.store.LookupMessage(ctx, m.From.String(), quoted)
		}
		if err != nil || !ok {
			m.FailText(ctx, "Reset karakter tanpa membalas pesannya", "Reply pesan karakter dengan "+h.prefix+"cai reset untuk memulai ulang obrolannya.", err)
			return
		}
		h.restart(ctx, m, scope, characterID, "")
		return
	}
	owner := caiOwner(m)
	active, ok, err := h.store.Active(ctx, owner)
	if err != nil || !ok {
		m.Fail(ctx, caiTextNoMode, err)
		return
	}
	h.restart(ctx, m, cai.UserScope(owner), active.CharacterID, owner)
}

// choose opens the picked character: an existing chat continues, otherwise a
// new one starts with the character's greeting. owner is set in private chats.
func (h *caiHandler) choose(ctx context.Context, m *message.Message, scope string, pick cai.Pick, owner string) {
	unlock, ok := h.gate.TryLock(scope + "|" + pick.ID)
	if !ok {
		h.refuse(ctx, m, caiTextBusy)
		return
	}
	defer unlock()
	release, ok := h.admit(ctx, m, scope, pick.ID)
	if !ok {
		return
	}
	defer release()
	chat, ok, err := h.store.Chat(ctx, scope, pick.ID)
	if err != nil {
		log.Printf("cai chat: %v", err)
		m.Fail(ctx, caiTextFailed, err)
		return
	}
	if !ok {
		h.startLocked(ctx, m, scope, pick.ID, owner)
		return
	}
	if owner != "" {
		if err := h.store.SetActive(ctx, owner, cai.Active{CharacterID: pick.ID, CharacterName: chat.CharacterName}); err != nil {
			log.Printf("cai set active: %v", err)
			m.Fail(ctx, caiTextFailed, err)
			return
		}
	}
	note := "(Melanjutkan obrolan sebelumnya. Kirim pesan untuk lanjut.)"
	if m.IsGroup {
		note = "(Melanjutkan obrolan sebelumnya. Reply pesan ini untuk lanjut.)"
	}
	h.sendCharacter(ctx, m, scope, pick.ID, chat.CharacterName, note)
}

func (h *caiHandler) restart(ctx context.Context, m *message.Message, scope, characterID, owner string) {
	unlock, ok := h.gate.TryLock(scope + "|" + characterID)
	if !ok {
		h.refuse(ctx, m, caiTextBusy)
		return
	}
	defer unlock()
	release, ok := h.admit(ctx, m, scope, characterID)
	if !ok {
		return
	}
	defer release()
	h.startLocked(ctx, m, scope, characterID, owner)
}

// admit applies the group cap before characterID speaks in scope. A character
// that spoke within caiGroupWindow always goes through; any other one only while
// fewer than caiGroupMaxCharacters did, and one at a time per group, so two
// people opening characters together cannot pass the cap. Private chats have
// no cap. On refusal admit has already replied.
func (h *caiHandler) admit(ctx context.Context, m *message.Message, scope, characterID string) (release func(), ok bool) {
	if !m.IsGroup {
		return func() {}, true
	}
	if recent, err := h.store.RecentCharacters(ctx, scope, caiGroupWindow); err != nil {
		log.Printf("cai recent characters: %v", err)
		m.Fail(ctx, caiTextFailed, err)
		return nil, false
	} else if caiHasCharacter(recent, characterID) {
		return func() {}, true
	}
	unlock, ok := h.gate.TryLock(scope + "|open")
	if !ok {
		h.refuse(ctx, m, caiTextOpening)
		return nil, false
	}
	// Read again under the lock: the previous opener has recorded its greeting.
	recent, err := h.store.RecentCharacters(ctx, scope, caiGroupWindow)
	if err != nil {
		unlock()
		log.Printf("cai recent characters: %v", err)
		m.Fail(ctx, caiTextFailed, err)
		return nil, false
	}
	if caiHasCharacter(recent, characterID) || len(recent) < caiGroupMaxCharacters {
		return unlock, true
	}
	unlock()
	names := make([]string, len(recent))
	for i, r := range recent {
		names[i] = r.CharacterName
	}
	m.FailText(ctx, "Karakter aktif di grup sudah penuh", fmt.Sprintf("Grup ini sudah punya %d karakter aktif: %s.\n"+
		"Reply pesan salah satunya untuk ngobrol. Karakter baru bisa dibuka setelah salah satunya sepi 24 jam.",
		len(recent), strings.Join(names, ", ")), nil)
	return nil, false
}

func caiHasCharacter(recent []cai.Recent, characterID string) bool {
	for _, r := range recent {
		if r.CharacterID == characterID {
			return true
		}
	}
	return false
}

// acquire takes an in-flight slot without waiting.
func (h *caiHandler) acquire() (release func(), ok bool) {
	if h.inflight == nil {
		return func() {}, true
	}
	select {
	case h.inflight <- struct{}{}:
		return func() { <-h.inflight }, true
	default:
		return nil, false
	}
}

// startLocked creates a new c.ai chat for scope and sends its greeting. The
// caller holds the scope's gate.
func (h *caiHandler) startLocked(ctx context.Context, m *message.Message, scope, characterID, owner string) {
	release, ok := h.acquire()
	if !ok {
		h.refuse(ctx, m, caiTextCrowded)
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, caiWorkTimeout)
	defer cancel()
	started, err := h.api.CAIStartChat(ctx, h.messageKey(m), characterID)
	if err != nil {
		h.replyFailure(ctx, m, err)
		return
	}
	if err := h.store.SaveChat(ctx, scope, characterID, cai.Chat{ChatID: started.ChatID, CharacterName: started.CharacterName}); err != nil {
		log.Printf("cai save chat: %v", err)
		m.Fail(ctx, caiTextFailed, err)
		return
	}
	if owner != "" {
		if err := h.store.SetActive(ctx, owner, cai.Active{CharacterID: characterID, CharacterName: started.CharacterName}); err != nil {
			log.Printf("cai set active: %v", err)
		}
	}
	greeting := started.Greeting
	if greeting == "" {
		greeting = "(Karakter siap. Kirim pesan untuk mulai.)"
		if m.IsGroup {
			greeting = "(Karakter siap. Reply pesan ini untuk mulai.)"
		}
	}
	h.sendCharacter(ctx, m, scope, characterID, started.CharacterName, greeting)
}

func (h *caiHandler) forward(ctx context.Context, m *message.Message, scope, characterID, text string) {
	if len(utf16.Encode([]rune(text))) > caiMaxText {
		h.refuse(ctx, m, caiTextTooLong)
		return
	}
	// The gate comes first, so a message refused as busy does not use the budget.
	unlock, ok := h.gate.TryLock(scope + "|" + characterID)
	if !ok {
		h.refuse(ctx, m, caiTextBusy)
		return
	}
	defer unlock()
	admitted, ok := h.admit(ctx, m, scope, characterID)
	if !ok {
		return
	}
	defer admitted()
	if !h.limit.Allow(caiOwner(m)) {
		h.refuse(ctx, m, caiTextRate)
		return
	}
	release, ok := h.acquire()
	if !ok {
		h.refuse(ctx, m, caiTextCrowded)
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, caiWorkTimeout)
	defer cancel()

	chat, ok, err := h.store.Chat(ctx, scope, characterID)
	if err != nil {
		log.Printf("cai chat: %v", err)
		m.Fail(ctx, caiTextFailed, err)
		return
	}
	key := h.messageKey(m)
	var reply string
	if ok {
		reply, err = h.api.CAISend(ctx, key, chat.ChatID, characterID, text)
	}
	var failure *api.CAIFailure
	if !ok || (errors.As(err, &failure) && failure.Code == "chat_not_found") {
		// The chat is gone on c.ai (or was never saved): start over once.
		started, startErr := h.api.CAIStartChat(ctx, key+"-c", characterID)
		if startErr != nil {
			h.replyFailure(ctx, m, startErr)
			return
		}
		chat = cai.Chat{ChatID: started.ChatID, CharacterName: started.CharacterName}
		if err := h.store.SaveChat(ctx, scope, characterID, chat); err != nil {
			log.Printf("cai save chat: %v", err)
		}
		reply, err = h.api.CAISend(ctx, key+"-r", chat.ChatID, characterID, text)
	}
	if err != nil {
		h.replyFailure(ctx, m, err)
		return
	}
	h.sendCharacter(ctx, m, scope, characterID, chat.CharacterName, reply)
}

// refuse sends a refusal unless the same one went to this user within a minute.
func (h *caiHandler) refuse(ctx context.Context, m *message.Message, text message.Reason) {
	m.Failed(text, nil)
	if h.notices == nil || h.notices.Allow(caiOwner(m)+"|"+string(text)) {
		_, _ = m.Reply(ctx, string(text))
	}
}

func (h *caiHandler) replyFailure(ctx context.Context, m *message.Message, err error) {
	var failure *api.CAIFailure
	if errors.As(err, &failure) {
		m.FailText(ctx, "c.ai menolak permintaan", failure.Error(), failure)
		return
	}
	log.Printf("cai request: %v", err)
	m.Fail(ctx, caiTextFailed, err)
}

// sendCharacter replies as the character. In groups the reply is recorded, so
// replying to it continues this character's chat.
func (h *caiHandler) sendCharacter(ctx context.Context, m *message.Message, scope, characterID, name, text string) {
	resp, err := m.Reply(ctx, "*"+name+"*\n"+text)
	if err != nil || !m.IsGroup || resp.ID == "" {
		return
	}
	if err := h.store.RecordMessage(ctx, m.From.String(), string(resp.ID), scope, characterID); err != nil {
		log.Printf("cai record message: %v", err)
	}
}

// caiFreeQuery reports subcommands that cost no quota: a user out of quota must
// still be able to leave character mode or restart the story.
func caiFreeQuery(query string) bool {
	switch strings.ToLower(strings.TrimSpace(query)) {
	case "stop", "reset":
		return true
	}
	return false
}

func init() {
	commands.Register(&commands.Command{
		FreeQuery:   caiFreeQuery,
		Name:        "cai",
		Tags:        "ai",
		Description: "Chat dengan karakter Character.AI (.cai <nama>, .cai stop, .cai reset)",
		IsPrefix:    true,
		Exec:        caiCmd,
	})
}
