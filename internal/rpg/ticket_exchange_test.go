package rpg

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTicketExchangeRetryRotatesTheSameSession(t *testing.T) {
	_, s, p := fixture(t)
	ctx := context.Background()
	now := time.Now()
	s.now = func() time.Time { return now }
	exchangeID := strings.Repeat("a", 64)
	ticket, err := s.IssueTicket(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.ExchangeTicket(ctx, ticket, exchangeID)
	if err != nil {
		t.Fatal(err)
	}
	// The first response was lost: the same browser retries the same exchange.
	retried, err := s.ExchangeTicket(ctx, ticket, exchangeID)
	if err != nil {
		t.Fatal("retry of the same exchange rejected:", err)
	}
	if retried == first {
		t.Fatal("retry must issue a fresh session token")
	}
	if player, err := s.SessionPlayer(ctx, retried); err != nil || player != p.ID {
		t.Fatal("retried session belongs to", player, err)
	}
	_, err = s.SessionPlayer(ctx, first)
	requireCode(t, err, "session_expired")
	var sessions int
	if err = s.db.Get(&sessions, s.db.Rebind(`SELECT COUNT(*) FROM rpg_sessions WHERE player_id=?`), p.ID); err != nil || sessions != 1 {
		t.Fatal("retry must rotate the session, not add one:", sessions, err)
	}

	_, err = s.ExchangeTicket(ctx, ticket, strings.Repeat("b", 64))
	requireCode(t, err, "ticket_invalid")
	_, err = s.ExchangeTicket(ctx, ticket, "")
	requireCode(t, err, "ticket_invalid")

	now = now.Add(10*time.Minute + time.Second)
	_, err = s.ExchangeTicket(ctx, ticket, exchangeID)
	requireCode(t, err, "ticket_invalid")
}

func TestTicketExchangeRetryEndsWithLogout(t *testing.T) {
	_, s, p := fixture(t)
	ctx := context.Background()
	exchangeID := strings.Repeat("c", 64)
	ticket, err := s.IssueTicket(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.ExchangeTicket(ctx, ticket, exchangeID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Logout(ctx, session); err != nil {
		t.Fatal(err)
	}
	_, err = s.ExchangeTicket(ctx, ticket, exchangeID)
	requireCode(t, err, "ticket_invalid")
}

func TestTicketExchangeWithoutIDCannotBeRetried(t *testing.T) {
	_, s, p := fixture(t)
	ctx := context.Background()
	ticket, err := s.IssueTicket(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ExchangeTicket(ctx, ticket, ""); err != nil {
		t.Fatal(err)
	}
	_, err = s.ExchangeTicket(ctx, ticket, "")
	requireCode(t, err, "ticket_invalid")
	_, err = s.ExchangeTicket(ctx, ticket, strings.Repeat("d", 64))
	requireCode(t, err, "ticket_invalid")
}

func TestTicketExchangeRejectsMalformedID(t *testing.T) {
	_, s, p := fixture(t)
	ctx := context.Background()
	ticket, err := s.IssueTicket(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.ExchangeTicket(ctx, ticket, "not-hex")
	requireCode(t, err, "exchange_invalid")
	// A malformed retry key must not burn the ticket.
	if _, err = s.ExchangeTicket(ctx, ticket, strings.Repeat("e", 64)); err != nil {
		t.Fatal(err)
	}
}

func TestHTTPTicketExchangeRetry(t *testing.T) {
	_, s, p := fixture(t)
	cfg := HTTPConfig{PublicURL: "https://rpg.example", GatewaySecret: strings.Repeat("x", 32), ListenAddr: "127.0.0.1:0"}
	handler, err := NewHTTPHandler(s, cfg)
	if err != nil {
		t.Fatal(err)
	}
	exchange := func(body map[string]string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "https://internal/rpg/api/session/exchange", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", cfg.PublicURL)
		req.Header.Set("X-RPG-Gateway", cfg.GatewaySecret)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	ticket, err := s.IssueTicket(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("f", 64)
	if w := exchange(map[string]string{"ticket": ticket, "exchange_id": id}); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := exchange(map[string]string{"ticket": ticket, "exchange_id": id})
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatal("retry", w.Code, w.Body.String())
	}
	if player, err := s.SessionPlayer(context.Background(), w.Result().Cookies()[0].Value); err != nil || player != p.ID {
		t.Fatal(player, err)
	}
	if w := exchange(map[string]string{"ticket": ticket, "exchange_id": strings.Repeat("0", 64)}); w.Code != 401 {
		t.Fatal("foreign exchange id accepted", w.Code)
	}
	if w := exchange(map[string]string{"ticket": ticket, "exchange_id": "short"}); w.Code != 400 {
		t.Fatal("malformed exchange id", w.Code)
	}
	if w := exchange(map[string]string{"ticket": ticket}); w.Code != 401 {
		t.Fatal("legacy body replay accepted", w.Code)
	}
}
