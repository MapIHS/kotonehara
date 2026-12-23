package quota

import (
	"context"
	"fmt"
)

// Images run on a paid GPU, so premium users have a limit here too.
const (
	freeDailyImages    = 3
	premiumDailyImages = 20
)

// ImageAllowance is how many images a user made today and may make in total.
type ImageAllowance struct{ Used, Limit int }

// Left returns the images still allowed today, never below zero.
func (a ImageAllowance) Left() int { return max(0, a.Limit-a.Used) }

// ImageAllowance reports today's image count without changing it. Unlike
// CheckIdentity it returns store errors regardless of the fail-open setting:
// the caller must not spend GPU credit it cannot account for.
func (c *Checker) ImageAllowance(ctx context.Context, jid string, aliases []string) (ImageAllowance, error) {
	jid = normalizeJID(jid)
	if err := c.reconcileAliases(ctx, jid, aliases); err != nil {
		return ImageAllowance{}, fmt.Errorf("image allowance: %w", err)
	}
	premium, err := c.store.IsPremium(ctx, jid)
	if err != nil {
		return ImageAllowance{}, fmt.Errorf("image allowance: %w", err)
	}
	used, _, err := c.store.getDaily(ctx, imagesTable, jid)
	if err != nil {
		return ImageAllowance{}, fmt.Errorf("image allowance: %w", err)
	}
	limit := freeDailyImages
	if premium {
		limit = premiumDailyImages
	}
	return ImageAllowance{Used: used, Limit: limit}, nil
}

// CountImage records one image that reached the user.
func (c *Checker) CountImage(ctx context.Context, jid string) error {
	_, err := c.store.incrementDaily(ctx, imagesTable, normalizeJID(jid))
	return err
}
