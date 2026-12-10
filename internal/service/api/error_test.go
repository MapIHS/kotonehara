package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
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
