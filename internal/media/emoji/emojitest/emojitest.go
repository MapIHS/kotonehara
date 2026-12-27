// Package emojitest helps tests that draw emojis.
package emojitest

import (
	"image"
	"os/exec"
	"strings"
	"testing"
)

// NeedFont skips a test on machines that cannot draw colourful emojis.
func NeedFont(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("magick"); err != nil {
		if _, err := exec.LookPath("convert"); err != nil {
			t.Skip("ImageMagick tidak tersedia")
		}
	}
	if font, _ := exec.Command("fc-match", "Noto Color Emoji").Output(); !strings.Contains(string(font), "Color Emoji") {
		t.Skip("font emoji berwarna tidak tersedia")
	}
}

// Colourful counts the clearly visible pixels that are not a shade of grey.
func Colourful(img image.Image, area image.Rectangle) int {
	count := 0
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			if a > 0x8000 && max(r, g, b)-min(r, g, b) > 0x4000 {
				count++
			}
		}
	}
	return count
}
