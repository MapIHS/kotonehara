// Package stickertest makes animated stickers for tests.
package stickertest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// Animated returns a WebP of 64x64 pixels with some frames per second. It skips
// the test when FFmpeg is not installed.
func Animated(t *testing.T, frames, rate int) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg tidak tersedia")
	}
	path := filepath.Join(t.TempDir(), "animated.webp")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=s=64x64:r="+strconv.Itoa(rate),
		"-frames:v", strconv.Itoa(frames), "-c:v", "libwebp_anim", "-loop", "0", path).CombinedOutput(); err != nil {
		t.Fatalf("membuat stiker: %v: %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
