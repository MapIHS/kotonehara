package clients

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
	exec "github.com/MapIHS/kotonehara/internal/service/mediaproc"
	"golang.org/x/image/draw"
)

// maxTransparentSide is the longest side of a transparent photo in pixels. The
// PNG of a larger one takes seconds to write and too much memory.
const maxTransparentSide = 1600

// photo returns a picture in a format that WhatsApp shows as a photo, which
// WebP is not: JPEG, or PNG when parts of it are transparent, because JPEG
// makes them black. A WebP that cannot be read stays as it is.
func (c *Client) photo(data []byte) []byte {
	if http.DetectContentType(data) != "image/webp" {
		return data
	}
	img, err := imgsafe.Decode(data)
	if err != nil {
		return data
	}
	var out bytes.Buffer
	if known, ok := img.(interface{ Opaque() bool }); ok && !known.Opaque() {
		err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, shrink(img, maxTransparentSide))
	} else {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 85})
	}
	if err != nil {
		return data
	}
	return out.Bytes()
}

// shrink returns img with at most maxSide pixels on its longer side.
func shrink(img image.Image, maxSide int) image.Image {
	b := img.Bounds()
	longer := max(b.Dx(), b.Dy())
	if longer <= maxSide {
		return img
	}
	small := image.NewRGBA(image.Rect(0, 0, max(1, b.Dx()*maxSide/longer), max(1, b.Dy()*maxSide/longer)))
	// The better scalers need 32 bytes for each pixel of the original height.
	draw.ApproxBiLinear.Scale(small, small.Rect, img, b, draw.Src, nil)
	return small
}

func (c *Client) ConvertGifToMP4(ctx context.Context, src []byte) ([]byte, error) {
	return c.convertGifToMP4(ctx, src, 0)
}

func (c *Client) convertGifToMP4(ctx context.Context, src []byte, maxBytes int64) ([]byte, error) {
	dir, err := os.MkdirTemp("", "gif2mp4")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	inFile := filepath.Join(dir, "input.gif")
	outFile := filepath.Join(dir, "output.mp4")

	if err := os.WriteFile(inFile, src, 0600); err != nil {
		return nil, err
	}

	args := []string{"-y", "-i", inFile, "-movflags", "faststart", "-pix_fmt", "yuv420p", "-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2"}
	if maxBytes > 0 {
		args = append(args, "-fs", strconv.FormatInt(maxBytes, 10))
	}
	args = append(args, outFile)
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	if err := cmd.Run(); err != nil {
		return nil, err
	}

	if maxBytes > 0 {
		info, err := os.Stat(outFile)
		if err != nil {
			return nil, err
		}
		if info.Size() >= maxBytes {
			return nil, ErrAlbumLimit
		}
	}
	return os.ReadFile(outFile)
}

func (c *Client) MakeJPEGThumb(src []byte, maxW, maxH int) ([]byte, error) {
	img, err := imgsafe.Decode(src)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()

	ratio := float64(w) / float64(h)
	nw, nh := maxW, int(float64(maxW)/ratio)
	if nh > maxH {
		nh = maxH
		nw = int(float64(maxH) * ratio)
	}

	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)

	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 60}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func (c *Client) DetectImageInfo(src []byte) (string, int, int, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return "", 0, 0, err
	}
	return "image/" + format, cfg.Width, cfg.Height, nil
}

func (c *Client) MakeVideoThumb(ctx context.Context, src []byte, maxW, maxH int) ([]byte, error) {
	dir, err := os.MkdirTemp("", "vidthumb")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	inFile := filepath.Join(dir, "input.mp4")
	outFile := filepath.Join(dir, "thumb.jpg")

	if err := os.WriteFile(inFile, src, 0600); err != nil {
		return nil, err
	}

	return c.makeVideoThumbFile(ctx, inFile, outFile, maxW, maxH)
}

func (c *Client) makeVideoThumbFile(ctx context.Context, inFile, outFile string, maxW, maxH int) ([]byte, error) {
	scale := "scale=320:-2"
	if maxW > 0 && maxH > 0 {
		scale = "scale=" + strconv.Itoa(maxW) + ":" + strconv.Itoa(maxH) + ":force_original_aspect_ratio=decrease"
	}

	// Try at 1s first to skip black intro frames, fallback to 0s
	for _, ss := range []string{"1", "0"} {
		cmd := exec.CommandContext(ctx, "ffmpeg",
			"-y",
			"-ss", ss,
			"-i", inFile,
			"-frames:v", "1",
			"-vf", scale,
			"-q:v", "3",
			outFile,
		)
		if err := cmd.Run(); err != nil {
			continue
		}
		data, err := os.ReadFile(outFile)
		if err == nil && len(data) > 0 {
			return data, nil
		}
	}

	return nil, fmt.Errorf("failed to generate video thumbnail")
}

// VideoMeta holds basic video metadata extracted by ffprobe.
type VideoMeta struct {
	Width    uint32
	Height   uint32
	Duration uint32 // seconds
}

// ProbeVideoInfo extracts width, height, and duration from raw video bytes
// using ffprobe. Returns zero-value VideoMeta on any error (best-effort).
func ProbeVideoInfo(ctx context.Context, data []byte) VideoMeta {
	dir, err := os.MkdirTemp("", "videoprobe")
	if err != nil {
		return VideoMeta{}
	}
	defer os.RemoveAll(dir)

	inFile := filepath.Join(dir, "input.mp4")
	if err := os.WriteFile(inFile, data, 0600); err != nil {
		return VideoMeta{}
	}

	return probeVideoFile(ctx, inFile)
}

func probeVideoFile(ctx context.Context, inFile string) VideoMeta {
	out, err := exec.CommandContext(ctx, "ffprobe",
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height,duration",
		"-show_entries", "format=duration",
		"-of", "csv=p=0:s=,",
		inFile,
	).Output()
	if err != nil {
		return VideoMeta{}
	}

	var meta VideoMeta
	// ffprobe outputs lines like "1280,720,123.456" (stream) and "123.456" (format)
	for _, line := range bytes.Split(bytes.TrimSpace(out), []byte("\n")) {
		parts := bytes.Split(line, []byte(","))
		if len(parts) >= 3 {
			w, _ := strconv.ParseUint(string(parts[0]), 10, 32)
			h, _ := strconv.ParseUint(string(parts[1]), 10, 32)
			if w > 0 && h > 0 {
				meta.Width = uint32(w)
				meta.Height = uint32(h)
			}
			if d, err := strconv.ParseFloat(string(parts[2]), 64); err == nil && d > 0 {
				meta.Duration = uint32(d)
			}
		} else if len(parts) == 1 && meta.Duration == 0 {
			if d, err := strconv.ParseFloat(string(parts[0]), 64); err == nil && d > 0 {
				meta.Duration = uint32(d)
			}
		}
	}
	return meta
}
