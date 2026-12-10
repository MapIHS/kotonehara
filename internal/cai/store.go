// Package cai keeps the bot's Character.AI sessions: which character a user is
// talking to in a private chat, the c.ai chat for each user or group and
// character, and which bot messages in groups belong to which character.
package cai

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"time"

	"github.com/jmoiron/sqlx"
)

const (
	// ActiveTTL ends private-chat character mode after a day without messages.
	ActiveTTL = 24 * time.Hour
	// MessageTTL bounds how long a group reply can still reach its character.
	MessageTTL = 7 * 24 * time.Hour
)

type Store struct {
	db  *sqlx.DB
	now func() time.Time
}

type Active struct{ CharacterID, CharacterName string }

type Chat struct{ ChatID, CharacterName string }

// Recent is a character that spoke in a scope lately.
type Recent struct{ CharacterID, CharacterName string }

var defaultStore atomic.Pointer[Store]

func SetDefault(s *Store) { defaultStore.Store(s) }
func Default() *Store     { return defaultStore.Load() }

// UserScope and GroupScope name whose c.ai chat a message continues.
func UserScope(owner string) string { return "user:" + owner }
func GroupScope(chat string) string { return "group:" + chat }

func New(ctx context.Context, db *sqlx.DB) (*Store, error) {
	if db == nil {
		return nil, errors.New("cai: database tidak tersedia")
	}
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, query := range []string{
		`CREATE TABLE IF NOT EXISTS cai_active (
   owner TEXT PRIMARY KEY, character_id TEXT NOT NULL, character_name TEXT NOT NULL, updated_at BIGINT NOT NULL
  )`,
		`CREATE TABLE IF NOT EXISTS cai_chats (
   scope TEXT NOT NULL, character_id TEXT NOT NULL, chat_id TEXT NOT NULL, character_name TEXT NOT NULL,
   updated_at BIGINT NOT NULL, PRIMARY KEY (scope, character_id)
  )`,
		`CREATE TABLE IF NOT EXISTS cai_messages (
   chat_jid TEXT NOT NULL, message_id TEXT NOT NULL, scope TEXT NOT NULL, character_id TEXT NOT NULL,
   created_at BIGINT NOT NULL, PRIMARY KEY (chat_jid, message_id)
  )`,
		`CREATE INDEX IF NOT EXISTS cai_messages_created_idx ON cai_messages (created_at)`,
		`CREATE INDEX IF NOT EXISTS cai_messages_scope_idx ON cai_messages (scope, created_at)`,
	} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Store{db: db, now: time.Now}, nil
}

// Active returns the character a user is chatting with in private. A mode idle
// for ActiveTTL is removed and reported as absent.
func (s *Store) Active(ctx context.Context, owner string) (Active, bool, error) {
	var row struct {
		CharacterID   string `db:"character_id"`
		CharacterName string `db:"character_name"`
		UpdatedAt     int64  `db:"updated_at"`
	}
	err := s.db.GetContext(ctx, &row, s.db.Rebind(`SELECT character_id, character_name, updated_at FROM cai_active WHERE owner = ?`), owner)
	if errors.Is(err, sql.ErrNoRows) {
		return Active{}, false, nil
	}
	if err != nil {
		return Active{}, false, err
	}
	if row.UpdatedAt+int64(ActiveTTL.Seconds()) <= s.now().Unix() {
		_, err = s.db.ExecContext(ctx, s.db.Rebind(`DELETE FROM cai_active WHERE owner = ? AND updated_at = ?`), owner, row.UpdatedAt)
		return Active{}, false, err
	}
	return Active{CharacterID: row.CharacterID, CharacterName: row.CharacterName}, true, nil
}

func (s *Store) SetActive(ctx context.Context, owner string, a Active) error {
	_, err := s.db.ExecContext(ctx, s.db.Rebind(`INSERT INTO cai_active (owner, character_id, character_name, updated_at) VALUES (?, ?, ?, ?)
  ON CONFLICT (owner) DO UPDATE SET character_id = excluded.character_id, character_name = excluded.character_name, updated_at = excluded.updated_at`),
		owner, a.CharacterID, a.CharacterName, s.now().Unix())
	return err
}

func (s *Store) Touch(ctx context.Context, owner string) error {
	_, err := s.db.ExecContext(ctx, s.db.Rebind(`UPDATE cai_active SET updated_at = ? WHERE owner = ?`), s.now().Unix(), owner)
	return err
}

func (s *Store) ClearActive(ctx context.Context, owner string) (bool, error) {
	result, err := s.db.ExecContext(ctx, s.db.Rebind(`DELETE FROM cai_active WHERE owner = ?`), owner)
	if err != nil {
		return false, err
	}
	removed, err := result.RowsAffected()
	return removed > 0, err
}

func (s *Store) Chat(ctx context.Context, scope, characterID string) (Chat, bool, error) {
	var row struct {
		ChatID        string `db:"chat_id"`
		CharacterName string `db:"character_name"`
	}
	err := s.db.GetContext(ctx, &row, s.db.Rebind(`SELECT chat_id, character_name FROM cai_chats WHERE scope = ? AND character_id = ?`), scope, characterID)
	if errors.Is(err, sql.ErrNoRows) {
		return Chat{}, false, nil
	}
	if err != nil {
		return Chat{}, false, err
	}
	return Chat{ChatID: row.ChatID, CharacterName: row.CharacterName}, true, nil
}

func (s *Store) SaveChat(ctx context.Context, scope, characterID string, c Chat) error {
	_, err := s.db.ExecContext(ctx, s.db.Rebind(`INSERT INTO cai_chats (scope, character_id, chat_id, character_name, updated_at) VALUES (?, ?, ?, ?, ?)
  ON CONFLICT (scope, character_id) DO UPDATE SET chat_id = excluded.chat_id, character_name = excluded.character_name, updated_at = excluded.updated_at`),
		scope, characterID, c.ChatID, c.CharacterName, s.now().Unix())
	return err
}

func (s *Store) RecordMessage(ctx context.Context, chat, messageID, scope, characterID string) error {
	_, err := s.db.ExecContext(ctx, s.db.Rebind(`INSERT INTO cai_messages (chat_jid, message_id, scope, character_id, created_at) VALUES (?, ?, ?, ?, ?)
  ON CONFLICT (chat_jid, message_id) DO NOTHING`), chat, messageID, scope, characterID, s.now().Unix())
	return err
}

func (s *Store) LookupMessage(ctx context.Context, chat, messageID string) (scope, characterID string, ok bool, err error) {
	var row struct {
		Scope       string `db:"scope"`
		CharacterID string `db:"character_id"`
	}
	err = s.db.GetContext(ctx, &row, s.db.Rebind(`SELECT scope, character_id FROM cai_messages WHERE chat_jid = ? AND message_id = ?`), chat, messageID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return row.Scope, row.CharacterID, true, nil
}

// Prune forgets group messages older than MessageTTL.
// RecentCharacters lists the characters whose messages were sent in scope
// within the last window, most recent first.
func (s *Store) RecentCharacters(ctx context.Context, scope string, window time.Duration) ([]Recent, error) {
	var rows []struct {
		CharacterID   string `db:"character_id"`
		CharacterName string `db:"character_name"`
		Last          int64  `db:"last"`
	}
	err := s.db.SelectContext(ctx, &rows, s.db.Rebind(`SELECT m.character_id, c.character_name, MAX(m.created_at) AS last
  FROM cai_messages m JOIN cai_chats c ON c.scope = m.scope AND c.character_id = m.character_id
  WHERE m.scope = ? AND m.created_at > ?
  GROUP BY m.character_id, c.character_name
  ORDER BY last DESC, c.character_name`), scope, s.now().Add(-window).Unix())
	if err != nil {
		return nil, err
	}
	recent := make([]Recent, 0, len(rows))
	for _, row := range rows {
		recent = append(recent, Recent{CharacterID: row.CharacterID, CharacterName: row.CharacterName})
	}
	return recent, nil
}

func (s *Store) Prune(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, s.db.Rebind(`DELETE FROM cai_messages WHERE created_at < ?`), s.now().Add(-MessageTTL).Unix())
	return err
}
