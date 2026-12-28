package sticker

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"os"

	webpenc "github.com/chai2010/webp"
)

// A file of a few hundred bytes can declare many large frames. These limits
// allow the longest sticker of WhatsApp, ten seconds, with 30 frames per second,
// and a canvas of 1920x1080, which is in memory up to four times.
const (
	stickerPixels      = 512 * 512
	maxCanvasPixels    = 8 * stickerPixels
	maxAnimationPixels = 300 * stickerPixels
)

// ErrAnimationTooLarge means that decoding an animation would take too long.
var ErrAnimationTooLarge error = animationTooLargeError{}

type animationTooLargeError struct{}

func (animationTooLargeError) Error() string {
	return "animasinya terlalu panjang atau resolusinya terlalu besar"
}

func (animationTooLargeError) LogReason() string { return "animasi terlalu besar" }

// WriteInput writes media to a file for FFmpeg. An animated WebP, which FFmpeg
// cannot read, becomes an APNG.
func WriteInput(ctx context.Context, name string, data []byte) error {
	if !IsAnimatedWebP(data) {
		return os.WriteFile(name, data, 0600)
	}
	frames, err := animationFrames(data)
	if err != nil {
		return err
	}
	if len(frames) == 0 {
		return errors.New("WebP tidak memiliki frame")
	}
	width, height := 1+uint24(data[24:]), 1+uint24(data[27:])
	if pixels := width * height; pixels > maxCanvasPixels || max(pixels, stickerPixels) > maxAnimationPixels/uint64(len(frames)) {
		return ErrAnimationTooLarge
	}

	file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	canvas := image.NewRGBA(image.Rect(0, 0, int(width), int(height)))
	out := newAPNG(file, canvas.Rect.Size(), len(frames))
	for _, frame := range frames {
		if err := ctx.Err(); err != nil {
			return err
		}
		img, err := decodeFrame(frame, canvas.Rect)
		if err != nil {
			return err
		}
		const dispose, doNotBlend = 1, 2
		op := draw.Over
		if frame[15]&doNotBlend != 0 {
			op = draw.Src
		}
		draw.Draw(canvas, img.Rect, img, img.Rect.Min, op)
		if err := out.add(canvas, uint24(frame[12:])); err != nil {
			return err
		}
		if frame[15]&dispose != 0 {
			draw.Draw(canvas, img.Rect, image.Transparent, image.Point{}, draw.Src)
		}
	}
	if err := out.close(); err != nil {
		return err
	}
	return file.Close()
}

// decodeFrame returns the picture of an ANMF chunk at its place on the canvas.
func decodeFrame(frame []byte, canvas image.Rectangle) (*image.NRGBA, error) {
	at := image.Pt(2*int(uint24(frame)), 2*int(uint24(frame[3:])))
	size := image.Pt(1+int(uint24(frame[6:])), 1+int(uint24(frame[9:])))
	area := image.Rectangle{Min: at, Max: at.Add(size)}
	if !area.In(canvas) {
		return nil, errors.New("frame WebP di luar kanvas")
	}
	// The decoder refuses a picture that has another size than this header.
	header := append(make([]byte, 4), frame[6:12]...)
	still := appendWebPChunk([]byte("RIFF\x00\x00\x00\x00WEBP"), []byte("VP8X"), header)
	still = append(still, frame[16:]...)
	binary.LittleEndian.PutUint32(still[4:], uint32(len(still)-8))
	raw, err := webpenc.DecodeRGBA(still)
	if err != nil {
		return nil, fmt.Errorf("frame WebP invalid: %w", err)
	}
	// Its colors are not multiplied with the alpha value, unlike in image.RGBA.
	return &image.NRGBA{Pix: raw.Pix, Stride: raw.Stride, Rect: area}, nil
}
