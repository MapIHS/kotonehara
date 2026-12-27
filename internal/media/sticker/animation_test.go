package sticker

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	webpenc "github.com/chai2010/webp"

	"github.com/MapIHS/kotonehara/internal/media/imgsafe/imgsafetest"
	"github.com/MapIHS/kotonehara/internal/media/sticker/stickertest"
)

var (
	red         = color.NRGBA{255, 0, 0, 255}
	blue        = color.NRGBA{0, 0, 255, 255}
	halfGreen   = color.NRGBA{0, 255, 0, 128}
	transparent = color.NRGBA{}
)

const (
	dispose = 1 << iota
	doNotBlend
)

// webpFrame returns the content of an ANMF chunk with one color.
func webpFrame(t *testing.T, area image.Rectangle, c color.Color, ms int, flags byte) []byte {
	return encodeFrame(t, area, c, ms, flags, &webpenc.Options{Lossless: true, Exact: true})
}

func encodeFrame(t *testing.T, area image.Rectangle, c color.Color, ms int, flags byte, options *webpenc.Options) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rectangle{Max: area.Size()})
	draw.Draw(img, img.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	// The encoder would store the colors of an NRGBA multiplied with alpha.
	raw := &image.RGBA{Pix: img.Pix, Stride: img.Stride, Rect: img.Rect}
	var still bytes.Buffer
	if err := webpenc.Encode(&still, raw, options); err != nil {
		t.Fatal(err)
	}
	picture := still.Bytes()[12:]
	if string(picture[:4]) == "VP8X" {
		picture = picture[18:]
	}
	var out []byte
	for _, v := range []int{area.Min.X / 2, area.Min.Y / 2, area.Dx() - 1, area.Dy() - 1, ms} {
		out = append(out, byte(v), byte(v>>8), byte(v>>16))
	}
	return append(append(out, flags), picture...)
}

func animatedWebP(width, height uint32, frames ...[]byte) []byte {
	out := imgsafetest.AnimatedWebP(width, height)
	out = out[:len(out)-8] // Its only frame is broken.
	for _, frame := range frames {
		out = appendWebPChunk(out, []byte("ANMF"), frame)
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	return out
}

func needFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg tidak tersedia")
	}
}

func TestFFmpegGetsEveryFrameOfAnAnimation(t *testing.T) {
	needFFmpeg(t)
	all, middle, corner := image.Rect(0, 0, 8, 8), image.Rect(2, 2, 6, 6), image.Rect(0, 0, 2, 2)
	data := animatedWebP(8, 8,
		webpFrame(t, middle, blue, 40, 0),
		webpFrame(t, all, red, 33, 0),
		webpFrame(t, middle, blue, 500, dispose),
		webpFrame(t, middle, halfGreen, 16, 0),
		webpFrame(t, corner, halfGreen, 100, 0),
		webpFrame(t, corner, halfGreen, 70_000, doNotBlend),
	)
	path := filepath.Join(t.TempDir(), "input")
	if err := WriteInput(t.Context(), path, data); err != nil {
		t.Fatal(err)
	}

	pixels, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-fps_mode", "passthrough", "-pix_fmt", "rgba", "-f", "rawvideo", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	// The colors in the corner, in the middle and at the end.
	want := [][3]color.NRGBA{
		{transparent, blue, transparent},
		{red, red, red},
		{red, blue, red},
		{red, halfGreen, red},
		{{127, 128, 0, 255}, halfGreen, red},
		{halfGreen, halfGreen, red},
	}
	if size := 8 * 8 * 4; len(pixels) != len(want)*size {
		t.Fatalf("%d bytes, want %d frames of %d", len(pixels), len(want), size)
	}
	for i, colors := range want {
		frame := image.NRGBA{Pix: pixels[i*8*8*4:][:8*8*4], Stride: 8 * 4, Rect: all}
		got := [3]color.NRGBA{frame.NRGBAAt(1, 1), frame.NRGBAAt(3, 3), frame.NRGBAAt(7, 7)}
		if got != colors {
			t.Errorf("frame %d = %v, want %v", i, got, colors)
		}
	}

	delays, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "packet=duration_time", "-of", "csv=p=0", path).Output()
	if got, want := strings.Fields(string(delays)), []string{"0.040000", "0.033000", "0.500000", "0.016000", "0.100000", "65.535000"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("delays = %q, err = %v; want %q", got, err, want)
	}
}

func TestFFmpegGetsLossyFrames(t *testing.T) {
	needFFmpeg(t)
	all := image.Rect(0, 0, 64, 64)
	for _, c := range []color.NRGBA{red, halfGreen} {
		path := filepath.Join(t.TempDir(), "input")
		if err := WriteInput(t.Context(), path, animatedWebP(64, 64, encodeFrame(t, all, c, 40, 0, &webpenc.Options{Quality: 80}))); err != nil {
			t.Errorf("%v: %v", c, err)
			continue
		}
		pixels, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-fps_mode", "passthrough", "-pix_fmt", "rgba", "-f", "rawvideo", "-").Output()
		if err != nil || len(pixels) != 64*64*4 {
			t.Errorf("%v: %d bytes, err = %v", c, len(pixels), err)
			continue
		}
		for i, want := range []uint8{c.R, c.G, c.B, c.A} {
			if got := pixels[i]; max(got, want)-min(got, want) > 4 {
				t.Errorf("%v became %v", c, pixels[:4])
				break
			}
		}
	}
}

func TestWriteInputLeavesOtherMediaAlone(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("text"), imgsafetest.GIF(64, 64)} {
		path := filepath.Join(t.TempDir(), "input")
		if err := WriteInput(t.Context(), path, data); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
			t.Errorf("wrote %q, want %q", got, data)
		}
	}
}

func TestWriteInputRefusesBrokenAnimations(t *testing.T) {
	area := image.Rect(0, 0, 8, 8)
	whole := webpFrame(t, area, red, 40, 0)
	small := slices.Clone(whole)
	small[6], small[9] = 0, 0 // The frame says 1x1, its picture 8x8.
	for name, data := range map[string][]byte{
		"no frames":            animatedWebP(8, 8),
		"short frame":          imgsafetest.AnimatedWebP(8, 8),
		"frame without a body": animatedWebP(8, 8, whole[:16]),
		"cut off":              animatedWebP(8, 8, whole)[:50],
		"cut off picture":      animatedWebP(8, 8, whole[:len(whole)-8]),
		"outside the canvas":   animatedWebP(8, 8, webpFrame(t, area.Add(image.Pt(2, 0)), red, 40, 0)),
		"larger than it says":  animatedWebP(8, 8, small),
	} {
		if err := WriteInput(t.Context(), filepath.Join(t.TempDir(), "input"), data); err == nil || errors.Is(err, ErrAnimationTooLarge) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// A file of a few hundred bytes can declare many large frames.
func TestWriteInputLimitsAnimations(t *testing.T) {
	for name, tt := range map[string]struct {
		width, height uint32
		frames        int
		tooLarge      bool
	}{
		"longest sticker":   {512, 512, 300, false},
		"longer":            {512, 512, 301, true},
		"many small frames": {1, 1, 301, true},
		"full HD":           {1920, 1080, 37, false},
		"long full HD":      {1920, 1080, 38, true},
		"larger canvas":     {2048, 1025, 1, true},
		"impossible canvas": {1 << 24, 1 << 24, 1 << 16, true},
	} {
		frames := slices.Repeat([][]byte{make([]byte, 16)}, tt.frames)
		err := WriteInput(t.Context(), filepath.Join(t.TempDir(), "input"), animatedWebP(tt.width, tt.height, frames...))
		if err == nil || errors.Is(err, ErrAnimationTooLarge) != tt.tooLarge {
			t.Errorf("%s: err = %v, want too large = %t", name, err, tt.tooLarge)
		}
	}
}

func TestWriteInputStopsWithTheCommand(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	data := animatedWebP(8, 8, webpFrame(t, image.Rect(0, 0, 8, 8), red, 40, 0))
	if err := WriteInput(ctx, filepath.Join(t.TempDir(), "input"), data); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want %v", err, context.Canceled)
	}
}

func TestCroppedAnimationKeepsItsLength(t *testing.T) {
	for _, animated := range [][]byte{stickertest.Animated(t, 10, 10), stickertest.Animated(t, 2, 1)} {
		want, err := AnimationDuration(animated)
		if err != nil {
			t.Fatal(err)
		}
		out, err := BuildStickerWithCrop(t.Context(), animated, "", true, false, CropCenter)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := AnimationDuration(out); err != nil || (got-want).Abs() > 100*time.Millisecond {
			t.Errorf("duration = %v, err = %v; want %v", got, err, want)
		}
	}
}
