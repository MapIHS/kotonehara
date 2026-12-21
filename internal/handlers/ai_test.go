package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/infra/store"
	"github.com/MapIHS/kotonehara/internal/message"
	"github.com/MapIHS/kotonehara/internal/service/openai"
	"github.com/jmoiron/sqlx"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	_ "modernc.org/sqlite"
)

func TestAIAgentConversation(t *testing.T) {
	db, err := sqlx.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	store.InitDB(db)
	requests := make(chan []openai.Message, 5)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/brave/search" {
			if r.URL.Query().Get("q") != "cuaca" {
				t.Error("unexpected search query")
			}
			fmt.Fprint(w, `{"data":{"results":[{"link":"https://example.org/report","snippet":"cerah"}]}}`)
			return
		}
		var req struct{ Messages []openai.Message }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		requests <- req.Messages
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()
	cfg := config.Config{OpenAIBaseURL: srv.URL, BASEApiURL: srv.URL, OpenAIModel: "test", OpenAIAPIKey: "fake"}
	sender := types.NewJID("111", types.DefaultUserServer)
	m := &message.Message{From: sender, Sender: sender}
	reply := ""
	m.Reply = func(_ context.Context, text string, _ ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		reply = text
		return whatsmeow.SendResponse{}, nil
	}
	send := func(q string) {
		m.Query = q
		reply = ""
		aiCmd(t.Context(), nil, m, cfg)
		if !memoryCommand(q) && reply != "ok" {
			t.Fatal(reply)
		}
	}
	send("/ingat ringkas")
	send("Halo")
	first := <-requests
	if len(first) != 3 || !strings.Contains(first[1].Content, "ringkas") {
		t.Fatal(first)
	}
	send("/web cuaca")
	second := <-requests
	if len(second) != 5 || second[2].Content != "Halo" || !strings.Contains(second[4].Content, "example.org/report") {
		t.Fatal(second)
	}
	m.IsGroup = true
	m.From = types.NewJID("123", types.GroupServer)
	send("grup")
	if len(<-requests) != 2 {
		t.Fatal("DM leaked to group")
	}
	m.Sender = types.NewJID("222", types.DefaultUserServer)
	send("orang lain")
	if len(<-requests) != 2 {
		t.Fatal("group members shared context")
	}
	m.Sender = sender
	m.From = sender
	m.IsGroup = false
	send("/reset")
	send("baru")
	if len(<-requests) != 2 {
		t.Fatal("reset failed")
	}
}

func TestCalculatorAndHelp(t *testing.T) {
	if got, e := calculate(t.Context(), "6 * 7"); e != nil || got != "42" {
		t.Fatal(got, e)
	}
	if _, e := calculate(t.Context(), "3 / 0"); e == nil {
		t.Fatal("division by zero")
	}
	help, e := aiTools(false, ".")[1].Run(t.Context(), "brave")
	if e != nil || !strings.Contains(help, ".brave") {
		t.Fatal(help, e)
	}
}
