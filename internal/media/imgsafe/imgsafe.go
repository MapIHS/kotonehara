// Package imgsafe decodes images from chats and URLs without letting a small
// file claim a canvas that would exhaust the bot's memory.
package imgsafe

import (
	"bytes"
	"fmt"
	"image"
	"runtime/debug"

	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/webp"
)

// MaxPixels fits phone photos (12-16 megapixels). Decoding one image of this
// size can take 300 MB in the worst case, a progressive JPEG.
const MaxPixels = 20_000_000

// largePixels is the size from which decodes run one at a time.
const largePixels = 4_000_000

var (
	ErrTooLarge error = tooLargeError{}
	largeSlot         = make(chan struct{}, 1)
)

func tooLarge(width, height int) bool {
	return width > 0 && height > 0 && int64(width) > MaxPixels/int64(height)
}

type tooLargeError struct{}

func (tooLargeError) Error() string {
	return fmt.Sprintf("resolusi gambar melebihi %d megapiksel", MaxPixels/1_000_000)
}

func (tooLargeError) LogReason() string { return "resolusi terlalu besar" }

// Check reads only the header and reports ErrTooLarge for images over
// MaxPixels. Unknown formats, such as videos, are left to their own decoder.
func Check(data []byte) error {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err == nil && tooLarge(cfg.Width, cfg.Height) {
		return ErrTooLarge
	}
	return nil
}

// Decode is image.Decode for untrusted data.
func Decode(data []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if tooLarge(cfg.Width, cfg.Height) {
		return nil, ErrTooLarge
	}
	if cfg.Width*cfg.Height > largePixels {
		largeSlot <- struct{}{}
		defer func() {
			// Return the decoder's buffers before the next large image starts.
			debug.FreeOSMemory()
			<-largeSlot
		}()
	}
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	// The decoder of chai2010/webp, which sticker links in, returns colors that
	// are not multiplied with the alpha value in a type that says they are.
	if raw, ok := img.(*image.RGBA); ok && format == "webp" {
		return &image.NRGBA{Pix: raw.Pix, Stride: raw.Stride, Rect: raw.Rect}, nil
	}
	return img, nil
}
