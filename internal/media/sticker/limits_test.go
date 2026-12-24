package sticker

import (
	"context"
	"errors"
	"testing"

	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
	"github.com/MapIHS/kotonehara/internal/media/imgsafe/imgsafetest"
)

func TestStickerRejectsHugeCanvas(t *testing.T) {
	if _, err := toWebP512(imgsafetest.PNGHeader(17000, 17000), CropDefault); !errors.Is(err, imgsafe.ErrTooLarge) {
		t.Fatalf("still image: %v", err)
	}
	bomb := imgsafetest.AnimatedWebP(12000, 12000)
	if !IsAnimatedWebP(bomb) {
		t.Fatal("fixture is not an animated WebP")
	}
	// ImageMagick decodes these, so the check has to come before it.
	if _, err := videoToWebP(context.Background(), bomb, nil, true, CropDefault); !errors.Is(err, imgsafe.ErrTooLarge) {
		t.Fatalf("animated WebP: %v", err)
	}
}
