package meme

import (
	"context"
	"errors"
	"testing"

	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
	"github.com/MapIHS/kotonehara/internal/media/imgsafe/imgsafetest"
)

func TestMemeRejectsHugeCanvas(t *testing.T) {
	ctx := context.Background()
	if _, err := Render(ctx, imgsafetest.PNGHeader(17000, 17000), Options{TopText: "a"}); !errors.Is(err, imgsafe.ErrTooLarge) {
		t.Fatalf("Render: %v", err)
	}
	bomb := imgsafetest.AnimatedWebP(12000, 12000)
	if _, err := RenderAnimated(ctx, bomb, Options{TopText: "a"}); !errors.Is(err, imgsafe.ErrTooLarge) {
		t.Fatalf("RenderAnimated: %v", err)
	}
	if _, err := ExtractFirstFrame(ctx, bomb); !errors.Is(err, imgsafe.ErrTooLarge) {
		t.Fatalf("ExtractFirstFrame: %v", err)
	}
}
