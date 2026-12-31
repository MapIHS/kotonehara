package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFacebookReturnsTypedHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"status":"error","message":"Video ini dibatasi umur atau privat di Facebook, jadi tidak bisa diunduh."}`))
	}))
	defer server.Close()

	_, err := New(server.URL, 5*time.Second).Facebook(context.Background(), "https://www.facebook.com/reel/1/")
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("error %T %v is not *HTTPError", err, err)
	}
	if httpErr.Status != http.StatusForbidden || httpErr.Message != "Video ini dibatasi umur atau privat di Facebook, jadi tidak bisa diunduh." {
		t.Fatalf("got %+v", httpErr)
	}
	// The text logs and other callers already rely on stays the same.
	if err.Error() != "facebook api http 403: Video ini dibatasi umur atau privat di Facebook, jadi tidak bisa diunduh." {
		t.Fatalf("Error() = %q", err.Error())
	}
}

func TestHTTPErrorWithoutBody(t *testing.T) {
	err := apiHTTPStatusError("facebook", http.StatusBadGateway, nil)
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != http.StatusBadGateway || httpErr.Message != "" {
		t.Fatalf("got %T %+v", err, err)
	}
	if err.Error() != "facebook api http 502" {
		t.Fatalf("Error() = %q", err.Error())
	}
}

// blamesServer says whether err counts as the fault of a server, not of the user.
func blamesServer(err error) bool {
	var own interface{ ServerFault() bool }
	return errors.As(err, &own) && own.ServerFault()
}

func TestStatusTellsWhoseFaultItIs(t *testing.T) {
	for status, want := range map[int]bool{
		400: false, 403: false, 404: false, 413: false, 422: false,
		401: true, // The key of the bot.
		410: true, // A job that was lost when Hararest restarted.
		408: true, 429: true, 500: true, 502: true, 503: true, 504: true,
	} {
		if got := blamesServer(apiHTTPStatusError("x", status, nil)); got != want {
			t.Errorf("HTTP %d: blames the server = %t, want %t", status, got, want)
		}
	}
}

// Hararest hides why a job failed, except for its status.
func TestFailedJobsTellWhoseFaultItIs(t *testing.T) {
	const noStatus = 0 // From an older Hararest.
	for status, want := range map[int]bool{422: false, 502: true, 504: true, noStatus: false} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusAccepted)
			_, _ = fmt.Fprintf(w, `{"data":{"id":%q,"state":"failed","error":"Gagal menyiapkan media.","errorStatus":%d}}`, strings.Repeat("a", 48), status)
		}))
		client := New(server.URL, time.Second)
		_, media := client.runMediaJob(t.Context(), "/api/youtube/jobs", nil, time.Second)
		_, lens := client.GoogleLens(t.Context(), "visual", []byte("\x89PNG\r\n\x1a\nimage-data"))
		server.Close()
		for err, text := range map[error]string{media: "Job Hararest gagal: Gagal menyiapkan media.", lens: "Job Google Lens gagal: Gagal menyiapkan media."} {
			if err == nil || err.Error() != text || blamesServer(err) != want {
				t.Errorf("HTTP %d: %v, blames the server = %t, want %t", status, err, blamesServer(err), want)
			}
			reason := fmt.Sprintf("HTTP %d", status)
			if status == noStatus {
				reason = ""
			}
			var named interface{ LogReason() string }
			if !errors.As(err, &named) || named.LogReason() != reason {
				t.Errorf("HTTP %d: %v is not logged as %q", status, err, reason)
			}
		}
	}
}

func TestCharacterAITellsWhoseFaultItIs(t *testing.T) {
	for code, want := range map[string]bool{
		"chat_not_found": false, "filtered": false,
		"rate_limited": true, "timeout": true, "account": true, "unavailable": true,
	} {
		if got := blamesServer(&CAIFailure{Code: code}); got != want {
			t.Errorf("%s: blames the server = %t, want %t", code, got, want)
		}
	}
}

type answer struct {
	status int
	body   string
}

func (a answer) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: a.status, Body: io.NopCloser(strings.NewReader(a.body)), Request: r}, nil
}

// These services are asked directly and send whole pages when they are down.
func TestOtherServicesKeepTheirStatus(t *testing.T) {
	client := New("https://hararest.example", time.Second)
	client.HTTP.Transport = answer{503, "<html>" + strings.Repeat("down ", 1000)}
	_, trace := client.SearchTraceMoe(t.Context(), nil)
	_, anilist := client.FetchAnilistInfo(t.Context(), 1)
	_, yandere := client.Yandere(t.Context(), "a", 1)
	for name, err := range map[string]error{"trace.moe": trace, "anilist": anilist, "yandere": yandere} {
		if !blamesServer(err) || len(err.Error()) > 250 || !strings.HasPrefix(err.Error(), name+" api http 503") {
			t.Errorf("%s: %.300v", name, err)
		}
	}
}
