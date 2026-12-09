package cai

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// PickTTL is how long a search result list accepts a number.
const PickTTL = 10 * time.Minute

// sweepAt bounds the in-memory maps: past this many keys, stale entries are dropped.
const sweepAt = 4096

type Pick struct{ ID, Name string }

type pickList struct {
	listID  string
	items   []Pick
	expires time.Time
}

// Picks remembers each sender's latest search results per chat. Lists live in
// memory only: after a restart the user simply searches again.
type Picks struct {
	mu    sync.Mutex
	lists map[string]pickList
	now   func() time.Time
}

func NewPicks() *Picks { return &Picks{lists: map[string]pickList{}, now: time.Now} }

func (p *Picks) Put(chat, sender, listID string, items []Pick) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if len(p.lists) >= sweepAt {
		for key, list := range p.lists {
			if !now.Before(list.expires) {
				delete(p.lists, key)
			}
		}
	}
	p.lists[chat+"|"+sender] = pickList{listID: listID, items: append([]Pick(nil), items...), expires: now.Add(PickTTL)}
}

// Take returns the item a number refers to and forgets the list. In groups the
// number must be a reply to the list, so numbers typed in conversation are ignored.
func (p *Picks) Take(chat, sender, quotedID, text string, group bool) (Pick, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := chat + "|" + sender
	list, ok := p.lists[key]
	if !ok {
		return Pick{}, false
	}
	if !p.now().Before(list.expires) {
		delete(p.lists, key)
		return Pick{}, false
	}
	if quotedID != list.listID && (group || quotedID != "") {
		return Pick{}, false
	}
	n, ok := pickNumber(text)
	if !ok || n < 1 || n > len(list.items) {
		return Pick{}, false
	}
	delete(p.lists, key)
	return list.items[n-1], true
}

func pickNumber(text string) (int, bool) {
	text = strings.TrimSuffix(strings.TrimSpace(text), ".")
	if text == "" || len(text) > 3 || strings.IndexFunc(text, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return 0, false
	}
	n, err := strconv.Atoi(text)
	return n, err == nil
}

// Gate lets one message per scope reach c.ai at a time. The zero value is ready.
type Gate struct {
	mu      sync.Mutex
	holders map[string]*struct{}
}

// TryLock claims scope. The returned unlock only releases this claim, so calling
// it twice cannot free a later holder's lock.
func (g *Gate) TryLock(scope string) (unlock func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.holders == nil {
		g.holders = map[string]*struct{}{}
	}
	if _, busy := g.holders[scope]; busy {
		return nil, false
	}
	token := &struct{}{}
	g.holders[scope] = token
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.holders[scope] == token {
			delete(g.holders, scope)
		}
	}, true
}

// Limiter allows max messages per owner in any sliding window.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	sent   map[string][]time.Time
	now    func() time.Time
}

func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{max: max, window: window, sent: map[string][]time.Time{}, now: time.Now}
}

func (l *Limiter) Allow(owner string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.window)
	if len(l.sent) >= sweepAt {
		for key, times := range l.sent {
			if len(times) == 0 || !times[len(times)-1].After(cutoff) {
				delete(l.sent, key)
			}
		}
	}
	times := l.sent[owner]
	kept := times[:0]
	for _, at := range times {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) >= l.max {
		l.sent[owner] = kept
		return false
	}
	l.sent[owner] = append(kept, now)
	return true
}
