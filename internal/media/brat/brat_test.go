package brat

import (
	"bytes"
	"image"
	"log"
	"strings"
	"testing"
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
