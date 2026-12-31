package store

import (
	"context"
	"testing"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite"
)

func initTestDB(t *testing.T) {
	t.Helper()
	conn, err := sqlx.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	previous := db
	InitDB(conn)
	t.Cleanup(func() { db = previous; _ = conn.Close() })
}

// The bot kept copies of messages for a few days in November 2026. Nothing reads
// them since, so they must not stay in the database of people who had them.
func TestRemovesOldCopiesOfMessages(t *testing.T) {
	initTestDB(t)
	db.MustExec("PRAGMA foreign_keys = 1")
	db.MustExec("CREATE TABLE bot_messages (id TEXT PRIMARY KEY, payload BLOB NOT NULL)")
	db.MustExec("CREATE TABLE bot_message_quotes (source TEXT PRIMARY KEY REFERENCES bot_messages(id))")
	db.MustExec("INSERT INTO bot_messages VALUES ('1', 'halo')")
	db.MustExec("INSERT INTO bot_message_quotes VALUES ('1')")
	if err := SetAFK(t.Context(), "628123456789@s.whatsapp.net", "makan"); err != nil {
		t.Fatal(err)
	}
	for start := range 2 { // The second start finds nothing to remove.
		InitDB(db)
		var left []string
		if err := db.Select(&left, "SELECT name FROM sqlite_master WHERE name LIKE 'bot_message%'"); err != nil || len(left) != 0 {
			t.Fatalf("start %d left %q, %v", start+1, left, err)
		}
	}
	if _, ok, err := GetAFK(t.Context(), "628123456789@s.whatsapp.net"); !ok || err != nil {
		t.Fatalf("other data is gone: %v", err)
	}
}

func TestNSFWToggle(t *testing.T) {
	initTestDB(t)
	const group = "120363000000000000@g.us"
	if IsNSFWEnabled(group) {
		t.Fatal("NSFW must default to disabled")
	}
	for _, want := range []bool{true, false, true} {
		got, err := ToggleNSFW(group)
		if err != nil {
			t.Fatal(err)
		}
		if got != want || IsNSFWEnabled(group) != want {
			t.Fatalf("toggle: got %t, stored %t, want %t", got, IsNSFWEnabled(group), want)
		}
	}
	if IsNSFWEnabled("other@g.us") {
		t.Fatal("setting leaked to another group")
	}
}

func TestAFKLifecycleAcrossAliases(t *testing.T) {
	initTestDB(t)
	ctx := context.Background()
	const pn, lid = "628123456789@s.whatsapp.net", "123456789012345@lid"

	if _, ok, err := GetAFK(ctx, pn, lid); ok || err != nil {
		t.Fatalf("unexpected AFK before set: ok=%t err=%v", ok, err)
	}
	// A stale row under the alias must be replaced by the canonical row.
	if err := SetAFK(ctx, lid, "lama"); err != nil {
		t.Fatal(err)
	}
	if err := SetAFK(ctx, pn, "makan", lid); err != nil {
		t.Fatal(err)
	}
	// Callers pass every known alias; the state is found whichever comes first.
	state, ok, err := GetAFK(ctx, lid, pn)
	if err != nil || !ok || state.Reason != "makan" || state.JID != pn {
		t.Fatalf("lookup by aliases: %+v ok=%t err=%v", state, ok, err)
	}
	if _, ok, _ := GetAFK(ctx, lid); ok {
		t.Fatal("stale alias row survived SetAFK")
	}
	if state.Time.IsZero() {
		t.Fatal("AFK time not stored")
	}
	cleared, ok, err := ClearAFK(ctx, lid, pn)
	if err != nil || !ok || cleared.Reason != "makan" {
		t.Fatalf("clear: %+v ok=%t err=%v", cleared, ok, err)
	}
	if _, ok, _ := GetAFK(ctx, pn, lid); ok {
		t.Fatal("AFK still present after clear")
	}
}

func TestNilDBIsSafe(t *testing.T) {
	previous := db
	db = nil
	t.Cleanup(func() { db = previous })
	if IsNSFWEnabled("x@g.us") {
		t.Fatal("nil DB reported enabled")
	}
	if _, err := ToggleNSFW("x@g.us"); err != nil {
		t.Fatal(err)
	}
}
