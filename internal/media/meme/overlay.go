package meme

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"

	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
	"github.com/MapIHS/kotonehara/internal/media/sticker"
	exec "github.com/MapIHS/kotonehara/internal/service/mediaproc"
)

// RenderOverlay creates a 512x512 transparent PNG with meme text.
func RenderOverlay(ctx context.Context, opts Options) ([]byte, error) {
	dst := image.NewRGBA(image.Rect(0, 0, 512, 512))
	draw.Draw(dst, dst.Bounds(), image.Transparent, image.Point{}, draw.Src)

	if err := drawMemeTexts(ctx, dst, opts); err != nil {
		return nil, err
	}

	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// RenderAnimated creates an animated WebP meme (512x512) by compositing the meme text over the animated media.
func RenderAnimated(ctx context.Context, data []byte, opts Options) ([]byte, error) {
	if err := imgsafe.Check(data); err != nil {
		return nil, err
	}
	overlay, err := RenderOverlay(ctx, opts)
	if err != nil {
		return nil, err
	}

	dir, err := os.MkdirTemp("", "memeanim")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	inFile := filepath.Join(dir, "input")
	overlayFile := filepath.Join(dir, "overlay.png")
	outFile := filepath.Join(dir, "output.webp")

	if err := sticker.WriteInput(ctx, inFile, data); err != nil {
		return nil, err
	}
	if err := os.WriteFile(overlayFile, overlay, 0600); err != nil {
		return nil, err
	}

	crop := opts.Crop
	if crop == sticker.CropDefault {
		crop = sticker.CropFit
	}
	filter := "[0:v]fps=15," + crop.ScaleFilter() + "[bg];[bg][1:v]overlay=0:0:format=auto[outv]"
	err = exec.CommandContext(ctx, "ffmpeg",
		"-hide_banner",
		"-loglevel", "error",
		"-y",
		"-hwaccel", "auto",
		"-t", "10",
		"-i", inFile,
		"-i", overlayFile,
		"-an", "-sn", "-dn",
		"-vcodec", "libwebp",
		"-filter_complex", filter,
		"-map", "[outv]",
		"-lossless", "0",
		"-q:v", "45",
		"-compression_level", "4",
		"-loop", "0",
		"-preset", "default",
		outFile,
	).Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("medianya rusak atau formatnya tidak didukung: %w", err)
	}
	return os.ReadFile(outFile)
}
