package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"time"
)

type AITurn struct{ Question, Answer string }
type AIMemory struct {
	Preference string
	Turns      []AITurn
}

func createAITable() {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS ai_memory (
 scope TEXT PRIMARY KEY, preference TEXT NOT NULL, turns TEXT NOT NULL, expires BIGINT NOT NULL)`); err != nil {
		log.Printf("ai memory init: %v", err)
	}
}

// CleanAIMemory drops inactive conversations but preserves explicitly saved preferences.
func CleanAIMemory(ctx context.Context) error {
	now := time.Now().Unix()
	if _, err := db.ExecContext(ctx, db.Rebind("DELETE FROM ai_memory WHERE expires <= ? AND preference = ''"), now); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, db.Rebind("UPDATE ai_memory SET turns = '[]' WHERE expires <= ? AND turns <> '[]'"), now)
	return err
}

func LoadAI(ctx context.Context, scope string) (AIMemory, error) {
	var m AIMemory
	var turns string
	var expires int64
	if db == nil || scope == "" {
		return m, errors.New("memory unavailable")
	}
	err := db.QueryRowContext(ctx, db.Rebind("SELECT preference, turns, expires FROM ai_memory WHERE scope = ?"), scope).Scan(&m.Preference, &turns, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return m, nil
	}
	if err != nil || expires <= time.Now().Unix() {
		return m, err
	}
	err = json.Unmarshal([]byte(turns), &m.Turns)
	return m, err
}

func SaveAI(ctx context.Context, scope string, m AIMemory) error {
	if db == nil || scope == "" {
		return errors.New("memory unavailable")
	}
	if len(m.Turns) == 0 && m.Preference == "" {
		_, err := db.ExecContext(ctx, db.Rebind("DELETE FROM ai_memory WHERE scope = ?"), scope)
		return err
	}
	if len(m.Turns) > 6 {
		m.Turns = m.Turns[len(m.Turns)-6:]
	}
	turns, err := json.Marshal(m.Turns)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, db.Rebind(`INSERT INTO ai_memory(scope,preference,turns,expires) VALUES (?,?,?,?)
 ON CONFLICT(scope) DO UPDATE SET preference=excluded.preference, turns=excluded.turns, expires=excluded.expires`), scope, m.Preference, string(turns), time.Now().Add(24*time.Hour).Unix())
	return err
}
