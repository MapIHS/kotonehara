package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFacebookReadsPhotos(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"thumbnail":"","videos":[],"photoCount":7,"images":[{"url":"https://scontent.xx.fbcdn.net/71.jpg","width":1080,"height":1350}]}}`))
	}))
	defer server.Close()

	res, err := New(server.URL, 5*time.Second).Facebook(context.Background(), "https://www.facebook.com/photo/?fbid=71")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Videos) != 0 || res.PhotoCount != 7 || len(res.Images) != 1 || res.Images[0].URL != "https://scontent.xx.fbcdn.net/71.jpg" {
		t.Fatalf("unexpected result: %+v", res)
	}
}
