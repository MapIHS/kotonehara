package handlers

import (
	"errors"
	"fmt"
	"testing"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/service/api"
)

func TestFacebookFailureText(t *testing.T) {
	restricted := &api.HTTPError{Service: "facebook", Status: 403, Message: "Video ini dibatasi umur atau privat di Facebook, jadi tidak bisa diunduh."}
	noVideo := &api.HTTPError{Service: "facebook", Status: 404, Message: "Tidak ada video atau foto yang bisa diunduh di postingan ini."}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{restricted, restricted.Message},
		{fmt.Errorf("wrapped: %w", restricted), restricted.Message},
		{noVideo, noVideo.Message},
		{&api.HTTPError{Service: "facebook", Status: 403}, "Gagal."},
		{&api.HTTPError{Service: "facebook", Status: 404}, "Gagal."},
		{&api.HTTPError{Service: "facebook", Status: 502, Message: "Facebook video could not be retrieved from either extractor."}, "Gagal."},
		{errors.New("dial tcp: timeout"), "Gagal."},
	} {
		if got := facebookFailureText(tc.err); got != tc.want {
			t.Errorf("facebookFailureText(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func facebookResult(videos, images, photoCount int) *api.FacebookResult {
	res := &api.FacebookResult{PhotoCount: photoCount}
	for i := range videos {
		res.Videos = append(res.Videos, api.FacebookVideo{URL: fmt.Sprintf("https://video.example/%d.mp4", i)})
	}
	for i := range images {
		res.Images = append(res.Images, api.FacebookImage{URL: fmt.Sprintf("https://photo.example/%d.jpg", i)})
	}
	return res
}

func TestFacebookAlbumSendsVideosThenPhotosInOrder(t *testing.T) {
	medias, note := facebookAlbum(facebookResult(1, 2, 2))
	want := []struct {
		url   string
		video bool
	}{{"https://video.example/0.mp4", true}, {"https://photo.example/0.jpg", false}, {"https://photo.example/1.jpg", false}}
	if len(medias) != len(want) || note != "" {
		t.Fatalf("got %d medias and note %q", len(medias), note)
	}
	for i, w := range want {
		if medias[i].URL != w.url || medias[i].IsVideo != w.video {
			t.Errorf("media %d = %q video=%v, want %q video=%v", i, medias[i].URL, medias[i].IsVideo, w.url, w.video)
		}
	}
}

func TestFacebookAlbumSaysWhenPhotosAreMissing(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		videos, images, photoCount int
		sent                       int
		note                       string
	}{
		{"fits exactly", 0, clients.MaxAlbumItems, clients.MaxAlbumItems, clients.MaxAlbumItems, ""},
		{"longer than a WhatsApp album", 0, 35, 35, clients.MaxAlbumItems, "Postingan ini punya 35 foto, yang terkirim 20 foto pertama."},
		{"videos take up slots", 2, 20, 20, clients.MaxAlbumItems, "Postingan ini punya 20 foto, yang terkirim 18 foto pertama."},
		{"some could not be read", 0, 5, 7, 5, "Postingan ini punya 7 foto, yang terkirim 5 foto pertama."},
		{"older hararest without a count", 0, 1, 0, 1, ""},
		{"video only", 2, 0, 0, 2, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			medias, note := facebookAlbum(facebookResult(tc.videos, tc.images, tc.photoCount))
			if len(medias) != tc.sent || note != tc.note {
				t.Errorf("sent %d, note %q; want %d, %q", len(medias), note, tc.sent, tc.note)
			}
		})
	}
}
