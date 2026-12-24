package imgsafe

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"testing"

	"github.com/MapIHS/kotonehara/internal/media/imgsafe/imgsafetest"
)

func TestDecodeRejectsHugeCanvasFromTinyFile(t *testing.T) {
	// Only the header is needed to tell the size, so the file stays tiny.
	bomb := imgsafetest.PNGHeader(17000, 17000)
	if len(bomb) > 1024 {
		t.Fatalf("fixture is %d bytes, want a tiny file", len(bomb))
	}
	if _, err := Decode(bomb); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Decode err = %v, want ErrTooLarge", err)
	}
	if err := Check(bomb); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Check err = %v, want ErrTooLarge", err)
	}
}

func TestPixelLimitBoundary(t *testing.T) {
	if err := Check(imgsafetest.PNGHeader(5000, MaxPixels/5000)); err != nil {
		t.Fatalf("image at the limit rejected: %v", err)
	}
	if err := Check(imgsafetest.PNGHeader(5000, MaxPixels/5000+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("image over the limit: %v", err)
	}
	// 70000*70000 does not fit in 32 bits.
	if err := Check(imgsafetest.PNGHeader(70000, 70000)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("overflowing size: %v", err)
	}
	if _, err := Decode(imgsafetest.PNGHeader(1<<30, 1<<30)); err == nil {
		t.Fatal("impossible size decoded")
	}
}

func TestDecodeKeepsNormalImages(t *testing.T) {
	// The second size is over largePixels and has to take and return the slot.
	for _, size := range []image.Point{{40, 30}, {2100, 2000}} {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewGray(image.Rectangle{Max: size})); err != nil {
			t.Fatal(err)
		}
		img, err := Decode(buf.Bytes())
		if err != nil || img.Bounds().Size() != size {
			t.Fatalf("%v: err=%v", size, err)
		}
		if len(largeSlot) != 0 {
			t.Fatalf("%v: decode slot leaked", size)
		}
	}
}

func TestCheckLeavesUnknownFormatsToTheirDecoder(t *testing.T) {
	if err := Check([]byte("\x00\x00\x00\x18ftypmp42 not an image")); err != nil {
		t.Fatalf("video rejected as image: %v", err)
	}
	if _, err := Decode([]byte("plain text")); err == nil || errors.Is(err, ErrTooLarge) {
		t.Fatalf("unknown format: %v", err)
	}
}
