package rpg

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

// Every click leaves a receipt and every start a battle, in a small database.
func TestPruneKeepsOnlyWhatIsNeeded(t *testing.T) {
	db, s, p := fixture(t)
	ctx := t.Context()
	now := time.Now()
	s.now = func() time.Time { return now }
	other, err := s.EnsurePlayer(ctx, []string{"628222@s.whatsapp.net"}, "Lain")
	if err != nil {
		t.Fatal(err)
	}
	start := func(player, request string) *Battle {
		t.Helper()
		out, err := s.StartBattle(ctx, player, request, 0)
		if err != nil {
			t.Fatal(err)
		}
		return out.Battle
	}
	retreat := func(player string, b *Battle, request string) {
		t.Helper()
		if _, err := s.Retreat(ctx, player, b.ID, request, b.Revision); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(when string, receipts int, battles ...*Battle) {
		t.Helper()
		if err := s.Prune(ctx); err != nil {
			t.Fatal(err)
		}
		var got int
		if err := db.Get(&got, `SELECT COUNT(*) FROM rpg_requests`); err != nil || got != receipts {
			t.Errorf("%s: %d receipts left, want %d (%v)", when, got, receipts, err)
		}
		var left, want []string
		if err := db.Select(&left, `SELECT id FROM rpg_battles`); err != nil {
			t.Fatal(err)
		}
		for _, b := range battles {
			want = append(want, b.ID)
		}
		slices.Sort(left)
		slices.Sort(want)
		if !slices.Equal(left, want) {
			t.Errorf("%s: battles %q left, want %q", when, left, want)
		}
	}

	first := start(p.ID, "prune-start-1")
	retreat(p.ID, first, "prune-retreat-1")
	second := start(p.ID, "prune-start-2")
	retreat(p.ID, second, "prune-retreat-2")
	third := start(p.ID, "prune-start-3")
	theirs := start(other.ID, "prune-start-4")
	retreat(other.ID, theirs, "prune-retreat-4")
	drawn, err := s.Summon(ctx, p.ID, "prune-summon-1", BannerID, 1)
	if err != nil {
		t.Fatal(err)
	}
	// The page still shows the last battle of a player, also when it is over.
	expect("at once", 8, third, theirs)

	now = now.Add(23 * time.Hour)
	expect("within a day", 8, third, theirs)
	retreat(p.ID, third, "prune-retreat-3")
	now = now.Add(2 * time.Hour)
	expect("after a day", 2, third, theirs)

	// A page can repeat an action long after its receipt is gone.
	_, err = s.Retreat(ctx, p.ID, third.ID, "prune-retreat-late", third.Revision)
	requireCode(t, err, "stale_revision")
	_, err = s.Retreat(ctx, p.ID, first.ID, "prune-retreat-1", first.Revision)
	requireCode(t, err, "battle_missing")
	// A draw has no revision, so only its receipt stops it from costing twice.
	before, err := s.Snapshot(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.Summon(ctx, p.ID, "prune-summon-1", BannerID, 1)
	if err != nil || !reflect.DeepEqual(again.Results, drawn.Results) || again.Profile.Shards != before.Profile.Shards {
		t.Errorf("the repeated draw gave %v for %d shards, %v", again.Results, before.Profile.Shards-again.Profile.Shards, err)
	}
}
