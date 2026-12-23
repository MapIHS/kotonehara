package quota

import (
	"context"
	"testing"
)

func allowance(t *testing.T) ImageAllowance {
	t.Helper()
	got, err := Global().ImageAllowance(context.Background(), user, nil)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestImageAllowanceCountsPerDay(t *testing.T) {
	db := newTestDB(t, true)
	Init(db, 10, nil, true)
	ctx := context.Background()
	if got := allowance(t); got.Limit != 3 || got.Left() != 3 {
		t.Fatalf("new free user: %+v", got)
	}
	for range 4 {
		if err := Global().CountImage(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	if got := allowance(t); got.Used != 4 || got.Left() != 0 {
		t.Fatalf("after four images: %+v, left %d", got, got.Left())
	}
	if _, err := db.Exec(`UPDATE user_daily_images SET reset_date = '2026-01-01'`); err != nil {
		t.Fatal(err)
	}
	if got := allowance(t); got.Left() != 3 {
		t.Fatalf("yesterday's images still count: %+v", got)
	}
}

func TestImageAllowanceForPremium(t *testing.T) {
	Init(newTestDB(t, true), 10, nil, true)
	if err := Global().AddPremium(context.Background(), user, "owner@s.whatsapp.net", 1); err != nil {
		t.Fatal(err)
	}
	if got := allowance(t); got.Limit != 20 {
		t.Fatalf("premium allowance: %+v", got)
	}
}

func TestImagesAndCommandsAreCountedSeparately(t *testing.T) {
	Init(newTestDB(t, true), 10, nil, true)
	ctx := context.Background()
	if err := Global().CountImage(ctx, user); err != nil {
		t.Fatal(err)
	}
	if info, err := Global().GetUsageInfo(ctx, user); err != nil || info.UsedCount != 0 {
		t.Fatalf("an image used the command quota: %+v, %v", info, err)
	}
	if ok, _, err := Global().CheckIdentity(ctx, user, nil); !ok || err != nil {
		t.Fatal(err)
	}
	if got := allowance(t); got.Used != 1 {
		t.Fatalf("a command used the image allowance: %+v", got)
	}
}

// Every image costs GPU credit, so QUOTA_FAIL_OPEN does not apply here.
func TestImageAllowanceReportsStoreErrors(t *testing.T) {
	Init(newTestDB(t, false), 10, nil, true)
	if got, err := Global().ImageAllowance(context.Background(), user, nil); err == nil || got.Left() != 0 {
		t.Fatalf("store error allowed an image: %+v, %v", got, err)
	}
	if err := Global().CountImage(context.Background(), user); err == nil {
		t.Fatal("CountImage hid a store error")
	}
}

func TestImageAllowanceMergesAliases(t *testing.T) {
	const lid = "123456789012345@lid"
	Init(newTestDB(t, true), 10, nil, true)
	ctx := context.Background()
	for _, jid := range []string{lid, lid, user} {
		if err := Global().CountImage(ctx, jid); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Global().ImageAllowance(ctx, user, []string{user, lid})
	if err != nil || got.Used != 3 {
		t.Fatalf("merged allowance: %+v, %v", got, err)
	}
	if old, err := Global().ImageAllowance(ctx, lid, nil); err != nil || old.Used != 0 {
		t.Fatalf("LID row still counts: %+v, %v", old, err)
	}
}
