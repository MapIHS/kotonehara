package brat

import (
	"bytes"
	"errors"
	"image"
	"log"
	"os/exec"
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
