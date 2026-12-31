package rpg

import (
	"context"
	"fmt"
	"time"
)

// receiptLife leaves time for a page to repeat an action whose answer got lost,
// for example on a phone that was locked for the night.
const receiptLife = 24 * time.Hour

// Prune removes receipts of old actions, and battles that are over unless the
// player's page still shows them. An action that is repeated even later does
// not count twice, because it names the revision it expects. A draw does not:
// its receipt, the only kind with results in it, stays.
func (s *Service) Prune(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, tx.Rebind(`DELETE FROM rpg_requests WHERE response='{}' AND created_at<?`), s.now().Add(-receiptLife).Unix()); err != nil {
		return fmt.Errorf("receipts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM rpg_battles WHERE status<>'active' AND NOT EXISTS (
		SELECT 1 FROM rpg_players p WHERE p.id=rpg_battles.player_id AND p.state LIKE '%"last_battle":"' || rpg_battles.id || '"%')`); err != nil {
		return fmt.Errorf("battles: %w", err)
	}
	return tx.Commit()
}
