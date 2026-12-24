package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jmoiron/sqlx"
)

func createImageModelTable() {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS user_image_models (
 jid TEXT PRIMARY KEY, model TEXT NOT NULL, updated BIGINT NOT NULL)`); err != nil {
		log.Printf("image model init: %v", err)
	}
}

// ImageModel returns the image model a person chose, or "" without a choice.
// aliases are all identities of that person (phone number and LID).
func ImageModel(ctx context.Context, aliases ...string) (string, error) {
	aliases = uniqueNonEmpty(aliases)
	if db == nil || len(aliases) == 0 {
		return "", errors.New("image model unavailable")
	}
	query, args, err := sqlx.In(`SELECT model FROM user_image_models WHERE jid IN (?) ORDER BY updated DESC LIMIT 1`, aliases)
	if err != nil {
		return "", err
	}
	var model string
	err = db.GetContext(ctx, &model, db.Rebind(query), args...)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return model, err
}

// SetImageModel saves a choice under jid and drops the rows of its aliases.
func SetImageModel(ctx context.Context, model, jid string, aliases ...string) error {
	if db == nil || jid == "" {
		return errors.New("image model unavailable")
	}
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("save image model: %w", err)
	}
	defer tx.Rollback()
	query, args, err := sqlx.In(`DELETE FROM user_image_models WHERE jid IN (?)`, uniqueNonEmpty(append(aliases, jid)))
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, tx.Rebind(query), args...); err != nil {
		return fmt.Errorf("save image model: %w", err)
	}
	if _, err := tx.ExecContext(ctx, tx.Rebind(`INSERT INTO user_image_models (jid, model, updated) VALUES (?, ?, ?)
 ON CONFLICT(jid) DO UPDATE SET model = excluded.model, updated = excluded.updated`), jid, model, time.Now().UnixMilli()); err != nil {
		return fmt.Errorf("save image model: %w", err)
	}
	return tx.Commit()
}
