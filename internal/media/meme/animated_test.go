package meme

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MapIHS/kotonehara/internal/media/sticker"
	"github.com/MapIHS/kotonehara/internal/media/sticker/stickertest"
)

// ImageMagick reads all frames at once and draws pictures from text: files of a
// few hundred bytes keep it busy for minutes, with hundreds of megabytes.
func TestRenderAnimatedDoesNotNeedImageMagick(t *testing.T) {
	usual, slow := stickertest.Animated(t, 10, 10), stickertest.Animated(t, 2, 1)
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	for _, name := range []string{"magick", "convert"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n: > '"+started+"'\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, animated := range [][]byte{usual, slow} {
		want, err := sticker.AnimationDuration(animated)
		if err != nil {
			t.Fatal(err)
		}
		out, err := RenderAnimated(t.Context(), animated, Options{TopText: "a"})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := sticker.AnimationDuration(out); err != nil || (got-want).Abs() > 100*time.Millisecond {
			t.Errorf("duration = %v, err = %v; want %v", got, err, want)
		}
	}
	if _, err := RenderAnimated(t.Context(), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`), Options{TopText: "a"}); err == nil {
		t.Error("text became a meme")
	}
	if _, err := os.Stat(started); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ImageMagick started: %v", err)
	}
}
