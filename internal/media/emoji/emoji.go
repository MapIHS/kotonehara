// Package emoji finds emojis in texts and draws them. The fonts that the bot
// writes with have no emojis.
package emoji

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"strings"
	"unicode"

	exec "github.com/MapIHS/kotonehara/internal/service/mediaproc"
)

const (
	joiner      = 0x200d // Makes one emoji of several.
	asText      = 0xfe0e
	asPicture   = 0xfe0f
	keycap      = 0x20e3
	pictureSize = 136 // The size of the pictures in the font Noto Color Emoji.
	fontSize    = 109 // Draws them in that size.

	// ImageMagick may refuse pictures wider than 16,000 pixels.
	maxPictures = 100
)

// Range is an emoji in a text: the characters from Start up to End.
type Range struct{ Start, End int }

// Find returns the emojis of a text in their order. inFont tells which
// characters the font of the text has: a lone ™ is then a letter.
func Find(text []rune, inFont func(rune) bool) []Range {
	var found []Range
	for start := 0; start < len(text); {
		length := match(text[start:], inFont)
		if length > 0 {
			found = append(found, Range{start, start + length})
		}
		start += max(1, length)
	}
	return found
}

// match returns the length of the emoji at the start of the text, or 0.
func match(text []rune, inFont func(rune) bool) int {
	at := func(i int) rune {
		if i < len(text) {
			return text[i]
		}
		return 0
	}
	switch first := text[0]; {
	case first < 0x80:
		if strings.ContainsRune("0123456789#*", first) {
			if at(1) == keycap {
				return 2
			}
			if at(1) == asPicture && at(2) == keycap {
				return 3
			}
		}
		return 0
	case !unicode.Is(characters, first):
		return 0
	case isFlagLetter(first):
		if isFlagLetter(at(1)) {
			return 2
		}
		return 1
	}
	end := 1
	for {
		for r := at(end); r == asText || r == asPicture || isSkinTone(r) || isTag(r); r = at(end) {
			end++
		}
		if at(end) != joiner || !unicode.Is(characters, at(end+1)) {
			break
		}
		end += 2
	}
	if end == 1 && inFont(text[0]) {
		return 0
	}
	return end
}

func isFlagLetter(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }
func isSkinTone(r rune) bool   { return r >= 0x1f3fb && r <= 0x1f3ff }
func isTag(r rune) bool        { return r >= 0xe0020 && r <= 0xe007f } // For the flag of Scotland and others.

// Pictures draws emojis found by Find. The pictures are squares of equal size
// with a transparent background. Only the first 100 emojis get one.
func Pictures(ctx context.Context, emojis []string) (map[string]image.Image, error) {
	emojis = emojis[:min(len(emojis), maxPictures)]
	if len(emojis) == 0 {
		return nil, nil
	}
	magick := "magick"
	if _, err := exec.LookPath(magick); err != nil {
		magick = "convert"
	}

	// One row of pictures, so that a single process draws them all.
	args := []string{"-density", "72", "-background", "none", "-gravity", "center"}
	size := fmt.Sprintf("%dx%d", pictureSize, pictureSize)
	for _, emoji := range emojis {
		markup := fmt.Sprintf("pango:<span font='Noto Color Emoji %d'>%s</span>", fontSize, emoji)
		args = append(args, "(", markup, "-resize", size+">", "-extent", size, ")")
	}
	out, err := exec.CommandContext(ctx, magick, append(args, "+append", "PNG32:-")...).Output()
	if err != nil {
		return nil, fmt.Errorf("ImageMagick: %w", err)
	}
	row, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		return nil, fmt.Errorf("ImageMagick: %w", err)
	}
	if want := image.Rect(0, 0, pictureSize*len(emojis), pictureSize); row.Bounds() != want {
		return nil, fmt.Errorf("ImageMagick: gambar %v, seharusnya %v", row.Bounds(), want)
	}

	pictures := make(map[string]image.Image, len(emojis))
	for i, emoji := range emojis {
		picture := image.NewRGBA(image.Rect(0, 0, pictureSize, pictureSize))
		draw.Draw(picture, picture.Bounds(), row, image.Pt(i*pictureSize, 0), draw.Src)
		pictures[emoji] = picture
	}
	return pictures, nil
}
