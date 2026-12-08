package rpg

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

// IssueTicket invalidates older, unused links for this player. Raw tickets and
// session tokens never enter the database or application logs.
func (s *Service) IssueTicket(ctx context.Context, player string) (string, error) {
	raw, err := token()
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = loadPlayer(ctx, tx, player); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, tx.Rebind(`DELETE FROM rpg_tickets WHERE player_id=? OR expires_at<=?`), player, s.now().Unix()); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, tx.Rebind(`INSERT INTO rpg_tickets(token_hash,player_id,expires_at) VALUES(?,?,?)`), digest(raw), player, s.now().Add(2*time.Minute).Unix()); err != nil {
		return "", err
	}
	return raw, tx.Commit()
}

// exchangeRetryWindow bounds how long a browser may repeat an exchange whose
// response it never received.
const exchangeRetryWindow = 10 * time.Minute

// ExchangeTicket turns a one-use ticket into a session. exchangeID is a random
// key the browser picks once per ticket: repeating the same ticket with the
// same key within exchangeRetryWindow rotates the session that exchange issued,
// so a lost response can be retried without accepting the ticket again for any
// other request. An empty exchangeID disables retries.
func (s *Service) ExchangeTicket(ctx context.Context, ticket, exchangeID string) (string, error) {
	if !tokenPattern.MatchString(ticket) {
		return "", fail(401, "ticket_invalid", "Link login tidak valid atau sudah kedaluwarsa. Minta .rpg lanjut di bot.")
	}
	if exchangeID != "" && !tokenPattern.MatchString(exchangeID) {
		return "", fail(400, "exchange_invalid", "Permintaan login tidak valid. Buka ulang link dari .rpg lanjut.")
	}
	raw, err := token()
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	now := s.now().Unix()
	if _, err = tx.ExecContext(ctx, tx.Rebind(`DELETE FROM rpg_ticket_exchanges WHERE expires_at<=?`), now); err != nil {
		return "", err
	}
	var player string
	err = tx.QueryRowContext(ctx, tx.Rebind(`DELETE FROM rpg_tickets WHERE token_hash=? AND expires_at>? RETURNING player_id`), digest(ticket), now).Scan(&player)
	if errors.Is(err, sql.ErrNoRows) {
		if exchangeID == "" {
			return "", errTicketInvalid
		}
		return s.retryExchange(ctx, tx, ticket, exchangeID, raw, now)
	}
	if err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, tx.Rebind(`DELETE FROM rpg_sessions WHERE expires_at<=?`), now); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, tx.Rebind(`INSERT INTO rpg_sessions(token_hash,player_id,expires_at,created_at) VALUES(?,?,?,?)`), digest(raw), player, s.now().Add(7*24*time.Hour).Unix(), now); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, tx.Rebind(`DELETE FROM rpg_sessions WHERE player_id=? AND token_hash NOT IN (SELECT token_hash FROM rpg_sessions WHERE player_id=? AND token_hash<>? ORDER BY created_at DESC,token_hash DESC LIMIT 9) AND token_hash<>?`), player, player, digest(raw), digest(raw)); err != nil {
		return "", err
	}
	if exchangeID != "" {
		if _, err = tx.ExecContext(ctx, tx.Rebind(`INSERT INTO rpg_ticket_exchanges(token_hash,exchange_hash,player_id,session_hash,expires_at) VALUES(?,?,?,?,?)`), digest(ticket), digest(exchangeID), player, digest(raw), s.now().Add(exchangeRetryWindow).Unix()); err != nil {
			return "", err
		}
	}
	return raw, tx.Commit()
}

var errTicketInvalid = fail(401, "ticket_invalid", "Link login sudah dipakai atau kedaluwarsa. Minta .rpg lanjut di bot.")

// retryExchange replaces the session issued by an earlier exchange of the same
// ticket and key. It fails once that session is gone, for example after logout.
func (s *Service) retryExchange(ctx context.Context, tx *sqlx.Tx, ticket, exchangeID, raw string, now int64) (string, error) {
	var player, previous string
	err := tx.QueryRowContext(ctx, tx.Rebind(`SELECT player_id,session_hash FROM rpg_ticket_exchanges WHERE token_hash=? AND exchange_hash=? AND expires_at>?`), digest(ticket), digest(exchangeID), now).Scan(&player, &previous)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errTicketInvalid
	}
	if err != nil {
		return "", err
	}
	result, err := tx.ExecContext(ctx, tx.Rebind(`UPDATE rpg_sessions SET token_hash=? WHERE token_hash=? AND player_id=? AND expires_at>?`), digest(raw), previous, player, now)
	if err != nil {
		return "", err
	}
	if rotated, err := result.RowsAffected(); err != nil {
		return "", err
	} else if rotated != 1 {
		return "", errTicketInvalid
	}
	if _, err = tx.ExecContext(ctx, tx.Rebind(`UPDATE rpg_ticket_exchanges SET session_hash=? WHERE token_hash=?`), digest(raw), digest(ticket)); err != nil {
		return "", err
	}
	return raw, tx.Commit()
}
func (s *Service) SessionPlayer(ctx context.Context, session string) (string, error) {
	if !tokenPattern.MatchString(session) {
		return "", fail(401, "session_required", "Buka link pribadi dari .rpg lanjut untuk masuk.")
	}
	var player string
	err := s.db.QueryRowContext(ctx, s.db.Rebind(`SELECT player_id FROM rpg_sessions WHERE token_hash=? AND expires_at>?`), digest(session), s.now().Unix()).Scan(&player)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fail(401, "session_expired", "Sesi berakhir. Minta link baru melalui .rpg lanjut.")
	}
	return player, err
}
func (s *Service) Logout(ctx context.Context, session string) error {
	_, err := s.db.ExecContext(ctx, s.db.Rebind(`DELETE FROM rpg_sessions WHERE token_hash=?`), digest(session))
	return err
}
