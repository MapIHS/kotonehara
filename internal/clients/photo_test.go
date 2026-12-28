package clients

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
	webpenc "github.com/chai2010/webp"
)

// webpPicture is a red rectangle in the middle of a background.
func webpPicture(t *testing.T, width, height int, background color.Color, lossless bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Rect, image.NewUniform(background), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(width/4, height/4, width*3/4, height*3/4), image.NewUniform(color.RGBA{200, 30, 30, 255}), image.Point{}, draw.Src)
	var out bytes.Buffer
	if err := webpenc.Encode(&out, img, &webpenc.Options{Lossless: lossless, Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestTransparentWebPStaysTransparentAsPhoto(t *testing.T) {
	c := &Client{}
	for name, tc := range map[string]struct {
		width, height         int
		background            color.Color
		lossless              bool
		mime                  string
		wantWidth, wantHeight int
		alpha                 uint32
	}{
		"transparent":          {512, 512, color.Transparent, false, "image/png", 512, 512, 0},
		"transparent lossless": {512, 300, color.Transparent, true, "image/png", 512, 300, 0},
		"large transparent":    {1000, 2000, color.Transparent, false, "image/png", 800, 1600, 0},
		"opaque":               {512, 512, color.White, false, "image/jpeg", 512, 512, 0xffff},
		"opaque lossless":      {512, 512, color.White, true, "image/jpeg", 512, 512, 0xffff},
		"large opaque":         {1000, 2000, color.White, false, "image/jpeg", 1000, 2000, 0xffff},
	} {
		t.Run(name, func(t *testing.T) {
			data := c.photo(webpPicture(t, tc.width, tc.height, tc.background, tc.lossless))
			mime, width, height, err := c.DetectImageInfo(data)
			if err != nil || mime != tc.mime || width != tc.wantWidth || height != tc.wantHeight {
				t.Fatalf("%s %dx%d, %v", mime, width, height, err)
			}
			img, err := imgsafe.Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, _, a := img.At(2, 2).RGBA(); a != tc.alpha {
				t.Errorf("alpha of the background = %d, want %d", a, tc.alpha)
			}
			if r, g, _, a := img.At(width/2, height/2).RGBA(); r>>8 < 180 || g>>8 > 60 || a != 0xffff {
				t.Errorf("the picture itself is %d %d %d", r>>8, g>>8, a>>8)
			}
		})
	}
}

func TestOtherPhotosAreSentAsTheyAre(t *testing.T) {
	img := image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{color.White, color.Black})
	var asPNG, asJPEG, asGIF bytes.Buffer
	if err := errors.Join(png.Encode(&asPNG, img), jpeg.Encode(&asJPEG, img, nil), gif.Encode(&asGIF, img, nil)); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"PNG": asPNG.Bytes(), "JPEG": asJPEG.Bytes(), "GIF": asGIF.Bytes(),
		"broken WebP": []byte("RIFF\x00\x00\x00\x00WEBPVP8 broken"), "nothing": nil,
	} {
		if got := (&Client{}).photo(data); !bytes.Equal(got, data) {
			t.Errorf("%s became %.20q", name, got)
		}
	}
}
