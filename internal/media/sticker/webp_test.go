package sticker

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"

	webpenc "github.com/chai2010/webp"
)

// decodeStill returns the colors as they are in the file, not multiplied with
// the alpha value.
func decodeStill(t *testing.T, data []byte) *image.NRGBA {
	t.Helper()
	raw, err := webpenc.DecodeRGBA(data)
	if err != nil {
		t.Fatal(err)
	}
	return &image.NRGBA{Pix: raw.Pix, Stride: raw.Stride, Rect: raw.Rect}
}

func near(a, b uint8) bool { return max(a, b)-min(a, b) <= 6 }

// The soft edge of a cut-out picture must not get darker.
func TestStillStickerKeepsTheColorsOfTransparentPixels(t *testing.T) {
	const size = 128
	want := color.NRGBA{R: 240, G: 120, B: 20, A: 128}
	cutout := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			cutout.SetNRGBA(x, y, want)
		}
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, cutout); err != nil {
		t.Fatal(err)
	}
	made, err := webpenc.EncodeLosslessRGBA(&image.RGBA{Pix: cutout.Pix, Stride: cutout.Stride, Rect: cutout.Rect})
	if err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		data    []byte
		sticker bool
		crop    Crop
	}{
		"picture":           {picture.Bytes(), false, CropDefault},
		"sticker, cropped":  {made, true, CropCenter},
		"sticker, repeated": {made, true, CropFit},
	} {
		data, err := BuildStickerWithCrop(context.Background(), tt.data, "", tt.sticker, false, tt.crop)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := decodeStill(t, data).NRGBAAt(256, 256); !near(got.R, want.R) || !near(got.G, want.G) || !near(got.B, want.B) || !near(got.A, want.A) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
}
