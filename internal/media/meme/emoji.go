package meme

import (
	"context"
	"image"
	"log"
	"strings"

	"github.com/MapIHS/kotonehara/internal/media/emoji"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// Inside a text, an emoji is one character of a private area of Unicode: the
// position of its picture after firstPicture. So lines never break inside it.
const (
	firstPicture = 0xf0000
	lastPicture  = 0xffffd
)

// withPictures replaces the emojis of the texts and returns their pictures.
// Emojis that cannot be drawn are left out.
func withPictures(ctx context.Context, texts ...string) ([]string, []image.Image, error) {
	face, err := memeFontFace(defaultMinDimension / 9)
	if err != nil {
		return nil, nil, err
	}
	inFont := func(r rune) bool {
		_, ok := face.GlyphAdvance(r)
		return ok
	}

	var emojis []string
	seen := map[string]bool{}
	found := make([][]emoji.Range, len(texts))
	for i, text := range texts {
		runes := []rune(text)
		found[i] = emoji.Find(runes, inFont)
		for _, r := range found[i] {
			if e := string(runes[r.Start:r.End]); !seen[e] {
				seen[e] = true
				emojis = append(emojis, e)
			}
		}
	}
	drawn, err := emoji.Pictures(ctx, emojis)
	if err != nil {
		log.Printf("meme: emoji tidak digambar: %v", err)
	}

	var pictures []image.Image
	replacement := map[string]string{}
	for _, e := range emojis {
		if picture := drawn[e]; picture != nil {
			replacement[e] = string(rune(firstPicture + len(pictures)))
			pictures = append(pictures, picture)
		}
	}
	replaced := make([]string, len(texts))
	for i, text := range texts {
		runes := []rune(text)
		var b strings.Builder
		end := 0
		for _, r := range found[i] {
			b.WriteString(withoutPrivate(runes[end:r.Start]))
			b.WriteString(replacement[string(runes[r.Start:r.End])])
			end = r.End
		}
		b.WriteString(withoutPrivate(runes[end:]))
		replaced[i] = b.String()
	}
	return replaced, pictures, nil
}

// withoutPrivate removes what would be taken for a picture.
func withoutPrivate(text []rune) string {
	return strings.Map(func(r rune) rune {
		if r >= firstPicture && r <= lastPicture {
			return -1
		}
		return r
	}, string(text))
}

// pictureFace is a font that leaves room for the pictures.
type pictureFace struct {
	font.Face
	pictures []image.Image
	size     int // Width and height of a picture in a line.
}

func (f pictureFace) picture(r rune) image.Image {
	if i := int(r) - firstPicture; i >= 0 && i < len(f.pictures) {
		return f.pictures[i]
	}
	return nil
}

func (f pictureFace) GlyphAdvance(r rune) (fixed.Int26_6, bool) {
	if f.picture(r) != nil {
		return fixed.I(f.size), true
	}
	return f.Face.GlyphAdvance(r)
}

func (f pictureFace) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	if f.picture(r) != nil {
		return image.Rectangle{}, nil, image.Point{}, fixed.I(f.size), true
	}
	return f.Face.Glyph(dot, r)
}

func (f pictureFace) Kern(a, b rune) fixed.Int26_6 {
	if f.picture(a) != nil || f.picture(b) != nil {
		return 0
	}
	return f.Face.Kern(a, b)
}

// drawPictures draws the pictures of a line that starts at x. They are centred
// on the capital letters.
func (f pictureFace) drawPictures(dst *image.RGBA, line string, x, baselineY int) {
	top := baselineY - (f.Metrics().CapHeight.Ceil()+f.size)/2
	for i, r := range line {
		picture := f.picture(r)
		if picture == nil {
			continue
		}
		left := x + textWidth(f, line[:i])
		area := image.Rect(left, top, left+f.size, top+f.size)
		xdraw.CatmullRom.Scale(dst, area, picture, picture.Bounds(), xdraw.Over, nil)
	}
}
