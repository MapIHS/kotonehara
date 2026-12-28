package meme

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"

	"github.com/MapIHS/kotonehara/internal/media/sticker"
	webpenc "github.com/chai2010/webp"
)

func TestRender(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < src.Bounds().Dy(); y++ {
		for x := 0; x < src.Bounds().Dx(); x++ {
			src.SetRGBA(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 80, A: 255})
		}
	}

	var in bytes.Buffer
	if err := png.Encode(&in, src); err != nil {
		t.Fatal(err)
	}

	out, err := Render(context.Background(), in.Bytes(), Options{
		TopText:    "hello from kotonehara",
		BottomText: "local meme renderer",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatal("rendered meme is empty")
	}

	img, format, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if format != "png" {
		t.Fatalf("format = %q, want png", format)
	}
	if img.Bounds().Dx() < defaultMinDimension && img.Bounds().Dy() < defaultMinDimension {
		t.Fatalf("rendered image too small: %v", img.Bounds())
	}
}

func TestRenderStaticWebPSticker(t *testing.T) {
	input := testPNG(t)
	webpSticker, err := sticker.BuildSticker(context.Background(), input, "tester", false, false)
	if err != nil {
		t.Fatal(err)
	}

	out, err := Render(context.Background(), webpSticker, Options{
		TopText:    "from sticker",
		BottomText: "works",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatal("rendered meme is empty")
	}
}

// The bot reads the sticker, writes a picture with text and makes a sticker of
// that. Soft edges must survive all three.
func TestRenderKeepsTheColorsOfTransparentStickers(t *testing.T) {
	want := color.NRGBA{R: 240, G: 120, B: 20, A: 128}
	soft := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	draw.Draw(soft, soft.Rect, image.NewUniform(want), image.Point{}, draw.Src)
	data, err := webpenc.EncodeLosslessRGBA(&image.RGBA{Pix: soft.Pix, Stride: soft.Stride, Rect: soft.Rect})
	if err != nil {
		t.Fatal(err)
	}
	picture, err := Render(context.Background(), data, Options{TopText: "a", MaxDimension: 512})
	if err != nil {
		t.Fatal(err)
	}
	if data, err = sticker.BuildSticker(context.Background(), picture, "", false, false); err != nil {
		t.Fatal(err)
	}
	raw, err := webpenc.DecodeRGBA(data)
	if err != nil {
		t.Fatal(err)
	}
	got := raw.Pix[raw.PixOffset(256, 256):][:4]
	for i, value := range []uint8{want.R, want.G, want.B, want.A} {
		if max(got[i], value)-min(got[i], value) > 6 {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestRenderAnimatedWebPError(t *testing.T) {
	// fakeAnimatedWebP is not a real image, so decoding should fail.
	_, err := Render(context.Background(), fakeAnimatedWebP(), Options{TopText: "nope"})
	if err == nil {
		t.Fatal("expected error for invalid animated WebP data")
	}
}

func testPNG(t *testing.T) []byte {
	t.Helper()

	src := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < src.Bounds().Dy(); y++ {
		for x := 0; x < src.Bounds().Dx(); x++ {
			src.SetRGBA(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 80, A: 255})
		}
	}

	var in bytes.Buffer
	if err := png.Encode(&in, src); err != nil {
		t.Fatal(err)
	}
	return in.Bytes()
}

func fakeAnimatedWebP() []byte {
	return []byte{
		'R', 'I', 'F', 'F', 22, 0, 0, 0, 'W', 'E', 'B', 'P',
		'V', 'P', '8', 'X', 10, 0, 0, 0, 0x02, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		'A', 'N', 'I', 'M', 0, 0, 0, 0,
	}
}
