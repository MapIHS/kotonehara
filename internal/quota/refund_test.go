package quota

import (
	"testing"

	"github.com/jmoiron/sqlx"
)

func used(t *testing.T) int {
	t.Helper()
	info, err := Global().GetIdentityUsageInfo(t.Context(), user, nil)
	if err != nil {
		t.Fatal(err)
	}
	return info.UsedCount
}

func use(t *testing.T, want bool) {
	t.Helper()
	if ok, _, err := Global().CheckIdentity(t.Context(), user, nil); ok != want || err != nil {
		t.Fatalf("allowed = %t, %v", ok, err)
	}
}

func refund(t *testing.T, jid string, want bool) {
	t.Helper()
	if got, err := Global().Refund(t.Context(), jid); got != want || err != nil {
		t.Fatalf("Refund(%q) = %t, %v, want %t", jid, got, err, want)
	}
}

func TestRefundGivesOneUseBack(t *testing.T) {
	Init(newTestDB(t, true), 3, nil, true)
	refund(t, user, false) // Nothing was used.
	use(t, true)
	use(t, true)
	refund(t, "628123456789:7@s.whatsapp.net", true) // Another device of the same person.
	if got := used(t); got != 1 {
		t.Fatalf("used %d after a refund, want 1", got)
	}
	refund(t, "628999@s.whatsapp.net", false)
	if got := used(t); got != 1 {
		t.Fatalf("someone else's refund changed the count to %d", got)
	}
}

func TestRefundCountsAfterRefusedAttempts(t *testing.T) {
	Init(newTestDB(t, true), 2, nil, true)
	use(t, true)
	use(t, true)
	for range 3 { // Tried while the second command was still working.
		use(t, false)
	}
	refund(t, user, true)
	use(t, true)
	use(t, false)
}

// A link that always fails must not give endless commands.
func TestRefundsPerDayAreLimited(t *testing.T) {
	db := newTestDB(t, true)
	Init(db, 2, nil, true)
	for range 2 {
		use(t, true)
		refund(t, user, true)
	}
	use(t, true)
	refund(t, user, false)
	if got := used(t); got != 1 {
		t.Fatalf("used %d, want 1", got)
	}
	Global().refundDay = "2026-01-01"
	refund(t, user, true)
}

func TestRefundOnlyTouchesWhatWasCountedToday(t *testing.T) {
	count := func(db *sqlx.DB) (n int) {
		if err := db.Get(&n, "SELECT usage_count FROM user_daily_usage WHERE jid = ?", user); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for name, prepare := range map[string]func(*sqlx.DB){
		"yesterday": func(db *sqlx.DB) {
			db.MustExec("UPDATE user_daily_usage SET reset_date = DATE('now', '+7 hours', '-1 day')")
		},
		"premium": func(*sqlx.DB) {
			if err := Global().AddPremium(t.Context(), user, "owner", 1); err != nil {
				t.Fatal(err)
			}
		},
		"owner":     func(db *sqlx.DB) { Init(db, 5, []string{user}, true) },
		"unlimited": func(db *sqlx.DB) { Init(db, 0, nil, true) },
	} {
		t.Run(name, func(t *testing.T) {
			db := newTestDB(t, true)
			Init(db, 5, nil, true)
			use(t, true)
			prepare(db)
			refund(t, user, false)
			if got := count(db); got != 1 {
				t.Errorf("the count is %d, want 1", got)
			}
		})
	}
	Init(newTestDB(t, false), 5, nil, true)
	if _, err := Global().Refund(t.Context(), user); err == nil {
		t.Error("a database error was dropped")
	}
}
