package cai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	_ "modernc.org/sqlite"
)

// openTestDB returns a temporary SQLite database, or a throwaway schema in a
// disposable local PostgreSQL database named cai_test when CAI_TEST_POSTGRES_URL
// is set. Never point it at DATABASE_URL.
func openTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("CAI_TEST_POSTGRES_URL")
	if dsn == "" {
		db, err := sqlx.Open("sqlite", filepath.Join(t.TempDir(), "cai.db")+"?_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Path != "/cai_test" ||
		(u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		t.Fatal("CAI_TEST_POSTGRES_URL must target a disposable local database named cai_test")
	}
	admin, err := sqlx.Connect("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	suffix := make([]byte, 8)
	_, _ = rand.Read(suffix)
	schema := "cai_test_" + hex.EncodeToString(suffix)
	if _, err = admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sqlx.Connect("postgres", u.String())
	if err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		_, _ = admin.Exec(`DROP SCHEMA IF EXISTS ` + schema + ` CASCADE`)
		_ = admin.Close()
	})
	return db
}

func newTestStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	store, err := New(context.Background(), openTestDB(t))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	store.now = func() time.Time { return now }
	return store, &now
}

func TestActiveExpiresAfter24Hours(t *testing.T) {
	store, now := newTestStore(t)
	ctx := context.Background()
	if err := store.SetActive(ctx, "628111@s.whatsapp.net", Active{CharacterID: "gojo_1", CharacterName: "Gojo"}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(24*time.Hour - time.Second)
	active, ok, err := store.Active(ctx, "628111@s.whatsapp.net")
	if err != nil || !ok || active != (Active{CharacterID: "gojo_1", CharacterName: "Gojo"}) {
		t.Fatalf("before expiry: %#v %v %v", active, ok, err)
	}
	*now = now.Add(2 * time.Second)
	if _, ok, err = store.Active(ctx, "628111@s.whatsapp.net"); err != nil || ok {
		t.Fatalf("after expiry: ok=%v err=%v", ok, err)
	}
	// Expiry removes the row, so going back in time does not revive it.
	*now = now.Add(-time.Hour)
	if _, ok, _ = store.Active(ctx, "628111@s.whatsapp.net"); ok {
		t.Fatal("expired mode came back")
	}
}

func TestTouchKeepsActiveAlive(t *testing.T) {
	store, now := newTestStore(t)
	ctx := context.Background()
	if err := store.SetActive(ctx, "owner", Active{CharacterID: "gojo_1", CharacterName: "Gojo"}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(20 * time.Hour)
	if err := store.Touch(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(20 * time.Hour)
	if _, ok, err := store.Active(ctx, "owner"); err != nil || !ok {
		t.Fatalf("touched mode expired: ok=%v err=%v", ok, err)
	}
}

func TestClearActive(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	if cleared, err := store.ClearActive(ctx, "owner"); err != nil || cleared {
		t.Fatalf("clear without mode: %v %v", cleared, err)
	}
	_ = store.SetActive(ctx, "owner", Active{CharacterID: "gojo_1", CharacterName: "Gojo"})
	if cleared, err := store.ClearActive(ctx, "owner"); err != nil || !cleared {
		t.Fatalf("clear: %v %v", cleared, err)
	}
	if _, ok, _ := store.Active(ctx, "owner"); ok {
		t.Fatal("mode still active")
	}
}

func TestSaveChatUpsertsPerScopeAndCharacter(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	user, group := UserScope("628111@s.whatsapp.net"), GroupScope("1203@g.us")
	if user != "user:628111@s.whatsapp.net" || group != "group:1203@g.us" {
		t.Fatalf("scopes %q %q", user, group)
	}
	if _, ok, err := store.Chat(ctx, user, "gojo_1"); err != nil || ok {
		t.Fatalf("empty store: %v %v", ok, err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(store.SaveChat(ctx, user, "gojo_1", Chat{ChatID: "chat-user", CharacterName: "Gojo"}))
	must(store.SaveChat(ctx, group, "gojo_1", Chat{ChatID: "chat-group", CharacterName: "Gojo"}))
	must(store.SaveChat(ctx, user, "gojo_1", Chat{ChatID: "chat-user-new", CharacterName: "Satoru Gojo"}))

	if chat, ok, err := store.Chat(ctx, user, "gojo_1"); err != nil || !ok || chat != (Chat{ChatID: "chat-user-new", CharacterName: "Satoru Gojo"}) {
		t.Fatalf("user chat: %#v %v %v", chat, ok, err)
	}
	if chat, ok, err := store.Chat(ctx, group, "gojo_1"); err != nil || !ok || chat.ChatID != "chat-group" {
		t.Fatalf("group chat: %#v %v %v", chat, ok, err)
	}
}

func TestLookupMessage(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	if err := store.RecordMessage(ctx, "1203@g.us", "MSG1", GroupScope("1203@g.us"), "gojo_1"); err != nil {
		t.Fatal(err)
	}
	scope, character, ok, err := store.LookupMessage(ctx, "1203@g.us", "MSG1")
	if err != nil || !ok || scope != "group:1203@g.us" || character != "gojo_1" {
		t.Fatalf("lookup: %q %q %v %v", scope, character, ok, err)
	}
	if _, _, ok, err = store.LookupMessage(ctx, "other@g.us", "MSG1"); err != nil || ok {
		t.Fatalf("other chat: %v %v", ok, err)
	}
	// Recording the same message twice is harmless.
	if err := store.RecordMessage(ctx, "1203@g.us", "MSG1", GroupScope("1203@g.us"), "gojo_1"); err != nil {
		t.Fatal(err)
	}
}

func TestPruneDropsOldMessages(t *testing.T) {
	store, now := newTestStore(t)
	ctx := context.Background()
	start := *now
	_ = store.RecordMessage(ctx, "g@g.us", "OLD", GroupScope("g@g.us"), "gojo_1")
	*now = start.Add(24 * time.Hour)
	_ = store.RecordMessage(ctx, "g@g.us", "NEW", GroupScope("g@g.us"), "gojo_1")
	*now = start.Add(7*24*time.Hour + time.Second)
	if err := store.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := store.LookupMessage(ctx, "g@g.us", "OLD"); ok {
		t.Fatal("message older than 7 days kept")
	}
	if _, _, ok, _ := store.LookupMessage(ctx, "g@g.us", "NEW"); !ok {
		t.Fatal("6-day-old message removed")
	}
}

func TestNewIsIdempotent(t *testing.T) {
	db := openTestDB(t)
	for range 2 {
		if _, err := New(context.Background(), db); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecentCharacters(t *testing.T) {
	store, now := newTestStore(t)
	ctx := context.Background()
	group, other := GroupScope("1203@g.us"), GroupScope("9999@g.us")
	for _, c := range []struct{ id, name string }{{"gojo_1", "Gojo"}, {"sukuna_1", "Sukuna"}, {"nobara_1", "Nobara"}} {
		if err := store.SaveChat(ctx, group, c.id, Chat{ChatID: "chat-" + c.id, CharacterName: c.name}); err != nil {
			t.Fatal(err)
		}
	}
	record := func(scope, id, msg string) {
		t.Helper()
		if err := store.RecordMessage(ctx, "1203@g.us", msg, scope, id); err != nil {
			t.Fatal(err)
		}
	}
	record(group, "nobara_1", "M1") // goes stale below
	*now = now.Add(2 * time.Hour)
	record(group, "gojo_1", "M2")
	*now = now.Add(time.Minute)
	record(group, "sukuna_1", "M3")
	record(group, "gojo_1", "M4")
	record(other, "gojo_1", "M5")
	*now = now.Add(23 * time.Hour)

	got, err := store.RecentCharacters(ctx, group, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	want := []Recent{{CharacterID: "gojo_1", CharacterName: "Gojo"}, {CharacterID: "sukuna_1", CharacterName: "Sukuna"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("recent = %+v, want %+v", got, want)
	}
}
