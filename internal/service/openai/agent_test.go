package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAgentRoundsAndBudget(t *testing.T) {
	count := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request chatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		count++
		if request.MaxTokens != 1536 || len(request.Messages) != 2*count-1 {
			t.Error("unexpected budget or history")
		}
		if count > 1 {
			last := request.Messages[len(request.Messages)-1]
			if last.Role != "tool" || last.ToolCallID != fmt.Sprint(count-1) || last.Content != "42" {
				t.Errorf("bad tool result %+v", last)
			}
		}
		if count == 4 {
			if len(request.Tools) > 0 {
				t.Error("tools still enabled")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"done"}}]}`)
			return
		}
		if len(request.Tools) != 1 {
			t.Error("missing schema")
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":null,"tool_calls":[{"type":"function","id":"%d","function":{"name":"lookup","arguments":"{\"query\":\"a\"}"}}]}}]}`, count)
	}))
	defer srv.Close()
	tool := QueryTool("lookup", "test", func(_ context.Context, q string) (string, error) {
		if q != "a" {
			t.Error(q)
		}
		return "42", nil
	})
	got, err := NewRouter([]Provider{{BaseURL: srv.URL, APIKey: "fake", Model: "test"}}, time.Second*5).Agent(t.Context(), "", []Message{{Role: "user", Content: "test"}}, []Tool{tool})
	if err != nil || got != "done" {
		t.Fatal(got, err)
	}
}

func TestAgentCompatibilityAndFailover(t *testing.T) {
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer down.Close()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatCompletionRequest
		json.NewDecoder(r.Body).Decode(&req)
		if len(req.Tools) > 0 {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"plain"}}]}`)
	}))
	defer up.Close()
	router := NewRouter([]Provider{{BaseURL: down.URL, APIKey: "a", Model: "one"}, {BaseURL: up.URL, APIKey: "b", Model: "two"}}, time.Second*5)
	got, err := router.Agent(t.Context(), "", []Message{{Role: "user", Content: "hello"}}, []Tool{QueryTool("x", "x", nil)})
	if err != nil || got != "plain" {
		t.Fatal(got, err)
	}
}

func TestToolRejectsUnknownAndMalformedCalls(t *testing.T) {
	tool := QueryTool("known", "", func(context.Context, string) (string, error) { t.Fatal("unexpected execution"); return "", nil })
	call := ToolCall{Type: "function"}
	call.Function.Arguments = `{"query":"abc"}`
	call.Function.Name = "other"
	invoke(t.Context(), []Tool{tool}, call)
	call.Function.Name = "known"
	call.Function.Arguments = "bad"
	invoke(t.Context(), []Tool{tool}, call)
}

func TestPreferredModelAndRequestLimit(t *testing.T) {
	attempts := make(chan string, 10)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatCompletionRequest
		json.NewDecoder(r.Body).Decode(&req)
		attempts <- req.Model
		w.WriteHeader(503)
	}))
	defer s.Close()
	var providers []Provider
	for i := range 7 {
		providers = append(providers, Provider{BaseURL: s.URL, Model: fmt.Sprint(i), APIKey: "fake"})
	}
	_, err := NewRouter(providers, 5*time.Second).Agent(t.Context(), "4", []Message{{Role: "user", Content: "test"}}, nil)
	if err == nil || len(attempts) != 5 || <-attempts != "4" {
		t.Fatal("wrong model or retry budget")
	}
}
