package brat

import (
	"bytes"
	"errors"
	"image"
	"log"
	"os/exec"
	"strings"
	"testing"

	"github.com/MapIHS/kotonehara/internal/media/emoji/emojitest"
)

func TestRender(t *testing.T) {
	out, err := Render(Options{Text: "ihsan si malas"})
	if err != nil {
		t.Fatal(err)
	}
	img, format, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if format != "png" {
		t.Fatalf("format = %q, want png", format)
	}
	if img.Bounds().Dx() != canvasSize || img.Bounds().Dy() != canvasSize {
		t.Fatalf("bounds = %v, want %dx%d", img.Bounds(), canvasSize, canvasSize)
	}
}

// The other way of drawing has no emojis, so the log must tell when it is
// used, but not what somebody wrote.
func TestFallbackIsLogged(t *testing.T) {
	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(previous) })
	t.Setenv("PATH", "")

	if _, err := Render(Options{Text: "halo rahasia"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged.String(), "brat: ImageMagick") || strings.Contains(logged.String(), "rahasia") {
		t.Fatalf("log = %q", logged.String())
	}
}

// ImageMagick gives percent signs and backslashes a meaning of their own.
func TestTextIsDrawnAsWritten(t *testing.T) {
	render := func(lines ...string) []byte {
		t.Helper()
		out, err := renderWithMagick(lines, 60)
		if errors.Is(err, exec.ErrNotFound) {
			t.Skip("ImageMagick tidak tersedia")
		}
		if err != nil {
			t.Fatalf("%q: %v", lines, err)
		}
		return out
	}
	for written, wrong := range map[string][]string{
		"%w":        {"0"},
		"%[fx:1+1]": {"2"},
		"50%%":      {"50%"},
		`a\nb`:      {"a", "b"},
		`a\\b`:      {`a\b`},
		"&lt;":      {"<"},
		"<b>i</b>":  {"i"},
	} {
		if bytes.Equal(render(written), render(wrong...)) {
			t.Errorf("%q is drawn as %q", written, wrong)
		}
	}
}

// The emoji font has digits and spaces too, wide and grey.
func TestOnlyEmojisUseTheEmojiFont(t *testing.T) {
	emojitest.NeedFont(t)
	const size = 60
	render := func(text string) image.Image {
		t.Helper()
		out, err := renderWithMagick([]string{text}, size)
		if err != nil {
			t.Fatal(err)
		}
		img, _, err := image.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		return img
	}

	const digits = "50 50 50"
	face, err := fontFace(size)
	if err != nil {
		t.Fatal(err)
	}
	img := render(digits)
	left, right := canvasSize, 0
	for y := range canvasSize {
		for x := range canvasSize {
			if r, _, _, _ := img.At(x, y).RGBA(); r < 0x8000 {
				left, right = min(left, x), max(right, x)
			}
		}
	}
	if got, want := right-left, textWidth(face, digits); got < want*8/10 || got > want*12/10 {
		t.Errorf("%q is %d pixels wide, want about %d", digits, got, want)
	}

	for _, text := range []string{"50 😂", "50 ❤️", "50 ❤", "5️⃣"} {
		if img := render(text); emojitest.Colourful(img, img.Bounds()) < 500 {
			t.Errorf("%q has no colourful emoji", text)
		}
	}
}
