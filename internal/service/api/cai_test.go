package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	caiTestChat      = "0508820d-2346-4b7e-9a94-b26693e755a5"
	caiTestCharacter = "character_1"
	caiTestKey       = "cai-0123456789abcdef0123456789abcdef01234567"
)

var caiTestJob = strings.Repeat("c", 48)

func writeJob(w http.ResponseWriter, status int, state string, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	job := map[string]any{"id": caiTestJob, "state": state, "pollAfterMs": 1}
	if data != nil {
		job["result"] = map[string]any{"kind": "data", "data": data}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": job})
}

func TestCAISearchDecodesCharacters(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/cai/characters" || r.URL.Query().Get("q") != "gojo" || r.URL.Query().Get("limit") != "10" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"characters": []any{
			map[string]any{"id": caiTestCharacter, "name": "Satoru Gojo", "title": "The strongest", "author": "xyz", "interactions": 12000000},
		}}})
	}))
	defer server.Close()

	characters, err := New(server.URL, time.Second).CAISearch(context.Background(), "gojo", 10)
	if err != nil {
		t.Fatal(err)
	}
	want := CAICharacter{ID: caiTestCharacter, Name: "Satoru Gojo", Title: "The strongest", Author: "xyz", Interactions: 12000000}
	if len(characters) != 1 || characters[0] != want {
		t.Fatalf("characters = %#v", characters)
	}
}

func TestCAISearchReportsHararestMessage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"status":"error","message":"Fitur c.ai belum dikonfigurasi."}`)
	}))
	defer server.Close()

	_, err := New(server.URL, time.Second).CAISearch(context.Background(), "", 10)
	if err == nil || !strings.Contains(err.Error(), "Fitur c.ai belum dikonfigurasi.") {
		t.Fatalf("err = %v", err)
	}
}

func TestCAIStartChatDecodesOutcome(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/cai/chats":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["characterId"] != caiTestCharacter || r.Header.Get("Idempotency-Key") != caiTestKey {
				t.Errorf("body %v key %q", body, r.Header.Get("Idempotency-Key"))
			}
			writeJob(w, http.StatusAccepted, "ready", map[string]any{"ok": true, "value": map[string]any{
				"chatId": caiTestChat, "characterName": "Satoru Gojo", "greeting": "Yo~",
			}})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	chat, err := New(server.URL, time.Second).CAIStartChat(context.Background(), caiTestKey, caiTestCharacter)
	if err != nil {
		t.Fatal(err)
	}
	if *chat != (CAIChat{ChatID: caiTestChat, CharacterName: "Satoru Gojo", Greeting: "Yo~"}) {
		t.Fatalf("chat = %#v", chat)
	}
}

func TestCAISendPollsUntilReady(t *testing.T) {
	var polls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/cai/chats/"+caiTestChat+"/messages":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["characterId"] != caiTestCharacter || body["text"] != "halo" {
				t.Errorf("body = %v", body)
			}
			writeJob(w, http.StatusAccepted, "processing", nil)
		case r.Method == http.MethodGet && r.URL.Path == "/api/jobs/"+caiTestJob:
			polls++
			if polls == 1 {
				writeJob(w, http.StatusOK, "processing", nil)
				return
			}
			writeJob(w, http.StatusOK, "ready", map[string]any{"ok": true, "value": map[string]any{"reply": "Halo juga"}})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
		}
	}))
	defer server.Close()

	reply, err := New(server.URL, time.Second).CAISend(context.Background(), caiTestKey, caiTestChat, caiTestCharacter, "halo")
	if err != nil || reply != "Halo juga" {
		t.Fatalf("reply %q err %v", reply, err)
	}
	if polls != 2 {
		t.Fatalf("polls = %d", polls)
	}
}

func TestCAISendReturnsFailureOutcome(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJob(w, http.StatusAccepted, "ready", map[string]any{"ok": false, "code": "chat_not_found", "message": "Obrolan tidak ditemukan di c.ai."})
	}))
	defer server.Close()

	_, err := New(server.URL, time.Second).CAISend(context.Background(), caiTestKey, caiTestChat, caiTestCharacter, "halo")
	var failure *CAIFailure
	if !errors.As(err, &failure) || failure.Code != "chat_not_found" || failure.Error() != "Obrolan tidak ditemukan di c.ai." {
		t.Fatalf("err = %#v", err)
	}
}

func TestCAISendReusesIdempotencyKeyOnRetry(t *testing.T) {
	var mu sync.Mutex
	var keys []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		attempt := len(keys)
		mu.Unlock()
		if attempt == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"status":"error","message":"busy"}`)
			return
		}
		writeJob(w, http.StatusAccepted, "ready", map[string]any{"ok": true, "value": map[string]any{"reply": "ok"}})
	}))
	defer server.Close()

	if _, err := New(server.URL, time.Second).CAISend(context.Background(), caiTestKey, caiTestChat, caiTestCharacter, "halo"); err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[0] != caiTestKey || keys[1] != caiTestKey {
		t.Fatalf("keys = %q", keys)
	}
}

func TestCAISendSendsAPIKey(t *testing.T) {
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-API-Key")
		writeJob(w, http.StatusAccepted, "ready", map[string]any{"ok": true, "value": map[string]any{"reply": "ok"}})
	}))
	defer server.Close()
	t.Setenv("BASEAPI_URL", server.URL+"/")
	t.Setenv("HARAREST_API_KEY", "0123456789abcdef0123456789abcdef")

	if _, err := New(server.URL, time.Second).CAISend(context.Background(), caiTestKey, caiTestChat, caiTestCharacter, "halo"); err != nil {
		t.Fatal(err)
	}
	if got != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("X-API-Key = %q", got)
	}
}
