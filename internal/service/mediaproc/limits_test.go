package mediaproc

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MapIHS/kotonehara/internal/media/imgsafe/imgsafetest"
)

func TestFFmpegInputsGetAPixelLimit(t *testing.T) {
	cmd := CommandContext(context.Background(), "ffmpeg", "-y", "-i", "a.gif", "-t", "2", "-i", "b.png", "out.mp4")
	defer cmd.cancel()
	want := []string{"ffmpeg", "-y", "-max_pixels", "20000000", "-i", "a.gif", "-t", "2", "-max_pixels", "20000000", "-i", "b.png", "out.mp4"}
	if !slices.Equal(cmd.Args, want) {
		t.Fatalf("args = %q", cmd.Args)
	}
	other := CommandContext(context.Background(), "webpmux", "-i", "x")
	defer other.cancel()
	if !slices.Equal(other.Args, []string{"webpmux", "-i", "x"}) {
		t.Fatalf("other tools must keep their arguments: %q", other.Args)
	}
}

func TestFFmpegRefusesHugeCanvas(t *testing.T) {
	if _, err := LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg tidak tersedia")
	}
	dir := t.TempDir()
	convert := func(name string, data []byte) error {
		in := filepath.Join(dir, name)
		if err := os.WriteFile(in, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return Command("ffmpeg", "-v", "error", "-y", "-i", in, "-frames:v", "1", "-vf", "scale=64:64", in+".png").Run()
	}
	if err := convert("small.gif", imgsafetest.GIF(320, 240)); err != nil {
		t.Fatalf("normal GIF refused: %v", err)
	}
	// 6000x6000 is over the limit but still harmless if the limit is missing.
	if err := convert("huge.gif", imgsafetest.GIF(6000, 6000)); err == nil {
		t.Fatal("ffmpeg decoded a canvas over the limit")
	}
}
