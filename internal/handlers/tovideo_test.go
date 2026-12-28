package handlers

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/MapIHS/kotonehara/internal/media/sticker"
	"github.com/MapIHS/kotonehara/internal/media/sticker/stickertest"
)

func TestAnimatedStickerBecomesAVideoOfTheSameLength(t *testing.T) {
	stickers := map[string][]byte{
		"usual": stickertest.Animated(t, 10, 10),
		"fast":  stickertest.Animated(t, 30, 60),
		"slow":  stickertest.Animated(t, 2, 1),
	}
	audio, err := extractOpusAudio(t.Context(), makeStickerAudioTestVideo(t, "mp4", true), 1e9)
	if err != nil {
		t.Fatal(err)
	}
	for name, animated := range stickers {
		length, err := sticker.AnimationDuration(animated)
		if err != nil {
			t.Fatal(err)
		}
		for _, sound := range [][]byte{nil, audio} {
			out, gif, err := convertToVideo(t.Context(), animated, sound)
			if err != nil || gif != (sound == nil) {
				t.Errorf("%s, sound %t: gif = %t, err = %v", name, sound != nil, gif, err)
				continue
			}
			path := filepath.Join(t.TempDir(), "out.mp4")
			if err := os.WriteFile(path, out, 0o600); err != nil {
				t.Fatal(err)
			}
			probe := func(entries string) string {
				out, _ := exec.Command("ffprobe", "-v", "error", "-count_frames", "-show_entries", entries, "-of", "csv=p=0", path).Output()
				return strings.Join(strings.Fields(string(out)), " ")
			}
			// WhatsApp plays up to 30 frames per second.
			frames, _ := strconv.Atoi(strings.Split(probe("stream=nb_read_frames"), " ")[0])
			seconds, _ := strconv.ParseFloat(probe("format=duration"), 64)
			if want := length.Seconds(); seconds < want-0.05 || seconds > want+0.05 || frames == 0 || frames > int(want*30)+1 {
				t.Errorf("%s, sound %t: %d frames in %v s, want %v s", name, sound != nil, frames, seconds, want)
			}
			if got := strings.Count(probe("stream=codec_type"), "audio"); (got == 1) != (sound != nil) {
				t.Errorf("%s, sound %t: %d audio streams", name, sound != nil, got)
			}
		}
	}
}
