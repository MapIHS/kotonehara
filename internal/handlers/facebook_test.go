package handlers

import (
	"errors"
	"fmt"
	"testing"

	"github.com/MapIHS/kotonehara/internal/service/api"
)

func TestFacebookFailureText(t *testing.T) {
	restricted := &api.HTTPError{Service: "facebook", Status: 403, Message: "Video ini dibatasi umur atau privat di Facebook, jadi tidak bisa diunduh."}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{restricted, restricted.Message},
		{fmt.Errorf("wrapped: %w", restricted), restricted.Message},
		{&api.HTTPError{Service: "facebook", Status: 403}, "Gagal."},
		{&api.HTTPError{Service: "facebook", Status: 502, Message: "Facebook video could not be retrieved from either extractor."}, "Gagal."},
		{errors.New("dial tcp: timeout"), "Gagal."},
	} {
		if got := facebookFailureText(tc.err); got != tc.want {
			t.Errorf("facebookFailureText(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}
