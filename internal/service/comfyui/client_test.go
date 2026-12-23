package comfyui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var png = append([]byte("\x89PNG\r\n\x1a\n"), "gambar"...)

func authorized(r *http.Request) bool {
	return r.Header.Get("Modal-Key") == "wk-id" && r.Header.Get("Modal-Secret") == "ws-secret"
}

func serve(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return New(server.URL+"/", "wk-id", "ws-secret", 5*time.Second)
}

func TestGenerateSendsPromptAndTokens(t *testing.T) {
	client := serve(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if r.Method != http.MethodPost || r.URL.Path != "/" || !authorized(r) || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		if body["prompt"] != "kucing \"oranye\"" || body["width"] != 832.0 || body["height"] != 1216.0 || len(body) != 3 {
			t.Errorf("unexpected body: %v", body)
		}
		w.Write(png)
	})
	got, err := client.Generate(context.Background(), "kucing \"oranye\"", 832, 1216)
	if err != nil || !bytes.Equal(got, png) {
		t.Fatalf("got %q, %v", got, err)
	}
}

// Modal answers 303 to a result URL on the same host after 150 seconds.
func TestGenerateFollowsResultRedirect(t *testing.T) {
	hops := 0
	client := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost || hops < 2 {
			hops++
			http.Redirect(w, r, "/?call=1", http.StatusSeeOther)
			return
		}
		w.Write(png)
	})
	got, err := client.Generate(context.Background(), "x", 1024, 1024)
	if err != nil || !bytes.Equal(got, png) || hops != 2 {
		t.Fatalf("got %q after %d hops, %v", got, hops, err)
	}
}

func TestGenerateRefusesForeignRedirect(t *testing.T) {
	visited := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		visited = true
		w.Write(png)
	}))
	defer other.Close()
	client := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusSeeOther)
	})
	if got, err := client.Generate(context.Background(), "x", 1024, 1024); err == nil || got != nil || visited {
		t.Fatalf("followed a foreign redirect: %q, %v, visited=%t", got, err, visited)
	}
}

func TestGenerateRejectsNonPNG(t *testing.T) {
	client := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("<html>ok</html>")) })
	if got, err := client.Generate(context.Background(), "x", 1024, 1024); err == nil || got != nil {
		t.Fatalf("accepted a non-image answer: %q", got)
	}
}

func TestGenerateLimitsResponseSize(t *testing.T) {
	client := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write(png)
		w.Write(make([]byte, maxImageBytes))
	})
	if got, err := client.Generate(context.Background(), "x", 1024, 1024); err == nil || got != nil {
		t.Fatalf("accepted %d bytes", len(got))
	}
}

// Errors are logged, so they must carry the status but neither the address nor the answer.
func TestGenerateErrorsRevealNothing(t *testing.T) {
	client := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "rahasia dari server", http.StatusInternalServerError)
	})
	_, err := client.Generate(context.Background(), "prompt pribadi", 1024, 1024)
	var status *StatusError
	if !errors.As(err, &status) || status.Status != http.StatusInternalServerError {
		t.Fatalf("err = %v, want StatusError 500", err)
	}
	offline := New("http://127.0.0.1:1", "wk-id", "ws-secret", time.Second)
	_, dialErr := offline.Generate(context.Background(), "prompt pribadi", 1024, 1024)
	if dialErr == nil {
		t.Fatal("expected a connection error")
	}
	for _, text := range []string{err.Error(), dialErr.Error()} {
		for _, secret := range []string{"rahasia", "pribadi", "http://", "ws-secret", "wk-id"} {
			if strings.Contains(text, secret) {
				t.Errorf("error %q reveals %q", text, secret)
			}
		}
	}
}

func TestGenerateHonorsCancellation(t *testing.T) {
	release := make(chan struct{})
	client := serve(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := client.Generate(ctx, "x", 1024, 1024); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
}
