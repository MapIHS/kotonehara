package meme

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"strings"
	"testing"

	"github.com/MapIHS/kotonehara/internal/media/emoji/emojitest"
)

func greyPNG(t *testing.T) []byte {
	t.Helper()
	src := image.NewRGBA(image.Rect(0, 0, 512, 512))
	draw.Draw(src, src.Bounds(), image.NewUniform(color.Gray{Y: 120}), image.Point{}, draw.Src)
	var out bytes.Buffer
	if err := png.Encode(&out, src); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func decode(t *testing.T, data []byte, err error) image.Image {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestEmojisAreDrawnInColour(t *testing.T) {
	emojitest.NeedFont(t)
	top, bottom := image.Rect(0, 0, 512, 256), image.Rect(0, 256, 512, 512)
	opts := Options{TopText: "halo 😂🔥", BottomText: "tanpa emoji"}

	still, err := Render(context.Background(), greyPNG(t), opts)
	overlay, overlayErr := RenderOverlay(context.Background(), opts)
	for name, img := range map[string]image.Image{"still": decode(t, still, err), "overlay": decode(t, overlay, overlayErr)} {
		if got := emojitest.Colourful(img, top); got < 1500 {
			t.Errorf("%s: %d colourful pixels at the top, want two emojis", name, got)
		}
		if got := emojitest.Colourful(img, bottom); got != 0 {
			t.Errorf("%s: %d colourful pixels at the bottom, want none", name, got)
		}
	}
}

func TestEmojisStayInsideThePicture(t *testing.T) {
	emojitest.NeedFont(t)
	const count = 40
	text := strings.Repeat("😂", count) // One word that must be cut between emojis.
	overlay, err := RenderOverlay(context.Background(), Options{TopText: text})
	img := decode(t, overlay, err)
	if got := emojitest.Colourful(img, img.Bounds()); got < count*200 {
		t.Fatalf("%d colourful pixels, want %d emojis", got, count)
	}
	for _, edge := range []image.Rectangle{image.Rect(0, 0, 8, 512), image.Rect(504, 0, 512, 512), image.Rect(0, 200, 512, 512)} {
		if got := emojitest.Colourful(img, edge); got != 0 {
			t.Errorf("%d colourful pixels in %v", got, edge)
		}
	}
}

// Without ImageMagick the letters must still be drawn, without gaps, and the
// log must tell about the missing emojis but not what somebody wrote.
func TestMissingEmojisAreLogged(t *testing.T) {
	t.Setenv("PATH", "")
	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(previous) })

	ctx := context.Background()
	got, err := RenderOverlay(ctx, Options{TopText: "halo 😂 rahasia"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged.String(), "meme: emoji") || strings.Contains(strings.ToLower(logged.String()), "rahasia") {
		t.Errorf("log = %q", logged.String())
	}
	logged.Reset()
	want, err := RenderOverlay(ctx, Options{TopText: "halo rahasia"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("the missing emoji leaves a trace in the picture")
	}
	if logged.Len() != 0 {
		t.Errorf("text without emojis logged %q", logged.String())
	}
}
