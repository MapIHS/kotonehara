package cai

import (
	"sync"
	"testing"
	"time"
)

var testPicks = []Pick{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}, {ID: "c", Name: "C"}}

func TestTakeAcceptsNumberInPrivateChat(t *testing.T) {
	for _, text := range []string{" 2 ", "2."} {
		picks := NewPicks()
		picks.Put("628@s.whatsapp.net", "628@s.whatsapp.net", "LIST", testPicks)
		pick, ok := picks.Take("628@s.whatsapp.net", "628@s.whatsapp.net", "", text, false)
		if !ok || pick != testPicks[1] {
			t.Fatalf("%q: %#v %v", text, pick, ok)
		}
		if _, ok = picks.Take("628@s.whatsapp.net", "628@s.whatsapp.net", "", "1", false); ok {
			t.Fatalf("%q: list not consumed after a pick", text)
		}
	}
	picks := NewPicks()
	picks.Put("628@s.whatsapp.net", "628@s.whatsapp.net", "LIST", testPicks)
	for _, text := range []string{"0", "4", "11", "dua", "", "1 2", "-1"} {
		if _, ok := picks.Take("628@s.whatsapp.net", "628@s.whatsapp.net", "", text, false); ok {
			t.Fatalf("%q accepted", text)
		}
	}
	if pick, ok := picks.Take("628@s.whatsapp.net", "628@s.whatsapp.net", "LIST", "3", false); !ok || pick != testPicks[2] {
		t.Fatal("reply to the list in a private chat rejected")
	}
}

func TestTakeInGroupRequiresReplyToList(t *testing.T) {
	picks := NewPicks()
	picks.Put("g@g.us", "andi", "LIST", testPicks)
	if _, ok := picks.Take("g@g.us", "andi", "", "1", true); ok {
		t.Fatal("plain number accepted in a group")
	}
	if _, ok := picks.Take("g@g.us", "andi", "OTHER", "1", true); ok {
		t.Fatal("reply to another message accepted")
	}
	if pick, ok := picks.Take("g@g.us", "andi", "LIST", "1", true); !ok || pick != testPicks[0] {
		t.Fatal("reply to the list rejected")
	}
}

func TestTakeIgnoresOtherSender(t *testing.T) {
	picks := NewPicks()
	picks.Put("g@g.us", "andi", "LIST", testPicks)
	if _, ok := picks.Take("g@g.us", "budi", "LIST", "1", true); ok {
		t.Fatal("another sender picked from andi's list")
	}
	if _, ok := picks.Take("other@g.us", "andi", "LIST", "1", true); ok {
		t.Fatal("list leaked to another chat")
	}
	if _, ok := picks.Take("g@g.us", "andi", "LIST", "1", true); !ok {
		t.Fatal("failed attempts consumed the list")
	}
}

func TestTakeExpiresAfterTenMinutes(t *testing.T) {
	picks := NewPicks()
	now := time.Unix(1_800_000_000, 0)
	picks.now = func() time.Time { return now }
	picks.Put("c", "s", "LIST", testPicks)
	now = now.Add(10*time.Minute - time.Second)
	if _, ok := picks.Take("c", "s", "", "1", false); !ok {
		t.Fatal("list expired early")
	}
	picks.Put("c", "s", "LIST", testPicks)
	now = now.Add(10 * time.Minute)
	if _, ok := picks.Take("c", "s", "", "1", false); ok {
		t.Fatal("expired list accepted")
	}
}

func TestPutReplacesPreviousList(t *testing.T) {
	picks := NewPicks()
	picks.Put("c", "s", "OLD", testPicks)
	picks.Put("c", "s", "NEW", testPicks[:1])
	if _, ok := picks.Take("c", "s", "OLD", "1", true); ok {
		t.Fatal("old list still accepted")
	}
	if _, ok := picks.Take("c", "s", "NEW", "2", true); ok {
		t.Fatal("number beyond the new list accepted")
	}
}

func TestGateAllowsOneMessagePerScope(t *testing.T) {
	var gate Gate
	unlock, ok := gate.TryLock("user:a")
	if !ok {
		t.Fatal("first lock refused")
	}
	if _, ok = gate.TryLock("user:a"); ok {
		t.Fatal("second lock on the same scope granted")
	}
	otherUnlock, ok := gate.TryLock("group:g")
	if !ok {
		t.Fatal("another scope blocked")
	}
	otherUnlock()
	unlock()
	unlock() // a second unlock must not release someone else's lock
	again, ok := gate.TryLock("user:a")
	if !ok {
		t.Fatal("scope not released")
	}
	if _, ok = gate.TryLock("user:a"); ok {
		t.Fatal("stale unlock released the new holder")
	}
	again()
}

func TestGateIsSafeForConcurrentUse(t *testing.T) {
	var gate Gate
	var wg sync.WaitGroup
	granted := make(chan func(), 50)
	for range 50 {
		wg.Go(func() {
			if unlock, ok := gate.TryLock("user:a"); ok {
				granted <- unlock
			}
		})
	}
	wg.Wait()
	close(granted)
	if len(granted) != 1 {
		t.Fatalf("%d concurrent holders", len(granted))
	}
}

func TestLimiterAllowsTwentyPerTenMinutes(t *testing.T) {
	limiter := NewLimiter(20, 10*time.Minute)
	now := time.Unix(1_800_000_000, 0)
	limiter.now = func() time.Time { return now }
	for i := range 20 {
		if !limiter.Allow("owner") {
			t.Fatalf("message %d refused", i+1)
		}
		now = now.Add(time.Second)
	}
	if limiter.Allow("owner") {
		t.Fatal("21st message allowed")
	}
	if !limiter.Allow("someone-else") {
		t.Fatal("limit shared between users")
	}
	// The first message leaves the window 10 minutes after it was sent.
	now = time.Unix(1_800_000_000, 0).Add(10 * time.Minute)
	if !limiter.Allow("owner") {
		t.Fatal("not allowed again after the window moved")
	}
	if limiter.Allow("owner") {
		t.Fatal("window freed more than one slot")
	}
}
