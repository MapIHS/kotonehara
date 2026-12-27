package emoji

import (
	"context"
	"image"
	"slices"
	"strings"
	"testing"

	"github.com/MapIHS/kotonehara/internal/media/emoji/emojitest"
)

func TestFindTakesWholeEmojis(t *testing.T) {
	letters := func(r rune) bool { return r < 0x250 || r == '™' }
	for text, want := range map[string][]string{
		"tanpa emoji 123 #*": nil,
		"halo 😂🔥 ya":         {"😂", "🔥"},
		"❤️ dan ❤":           {"❤️", "❤"},
		"👩🏽‍💻👍🏿":             {"👩🏽‍💻", "👍🏿"},
		"👨‍👩‍👧‍👦x🏳️‍🌈":       {"👨‍👩‍👧‍👦", "🏳️‍🌈"},
		"🇮🇩🇯🇵🇮":              {"🇮🇩", "🇯🇵", "🇮"},
		"1️⃣2 #️⃣":           {"1️⃣", "#️⃣"},
		"🏴󠁧󠁢󠁥󠁮󠁧󠁿!":           {"🏴󠁧󠁢󠁥󠁮󠁧󠁿"},
		"© ™ ©️":             {"©️"}, // The font of the text has these letters.
		"😂\u200d":            {"😂"},
		"\u200d\ufe0f":       nil,
		"":                   nil,
	} {
		runes := []rune(text)
		var got []string
		for _, r := range Find(runes, letters) {
			got = append(got, string(runes[r.Start:r.End]))
		}
		if !slices.Equal(got, want) {
			t.Errorf("Find(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestPicturesAreColourful(t *testing.T) {
	emojitest.NeedFont(t)
	emojis := []string{"😂", "🇮🇩", "👩🏽‍💻", "#️⃣", "❤️"}
	pictures, err := Pictures(context.Background(), emojis)
	if err != nil {
		t.Fatal(err)
	}
	if len(pictures) != len(emojis) {
		t.Fatalf("%d pictures for %d emojis", len(pictures), len(emojis))
	}
	for _, emoji := range emojis {
		picture := pictures[emoji]
		b := picture.Bounds()
		if b.Dx() != b.Dy() {
			t.Errorf("%s: %v is not a square", emoji, b)
		}
		if colourful := emojitest.Colourful(picture, b); colourful < b.Dx()*b.Dy()/10 {
			t.Errorf("%s: only %d colourful pixels", emoji, colourful)
		}
		for _, corner := range []image.Point{b.Min, b.Max.Sub(image.Pt(1, 1))} {
			if _, _, _, a := picture.At(corner.X, corner.Y).RGBA(); a != 0 {
				t.Errorf("%s: the corner %v is not transparent", emoji, corner)
			}
		}
	}
}

func TestPicturesOfNothing(t *testing.T) {
	t.Setenv("PATH", "")
	if pictures, err := Pictures(context.Background(), nil); err != nil || len(pictures) != 0 {
		t.Fatalf("got %v, %v", pictures, err)
	}
	if _, err := Pictures(context.Background(), []string{"😂"}); err == nil {
		t.Fatal("no error without ImageMagick")
	}
}

// A long message must not become an endless command line.
func TestPicturesAreLimited(t *testing.T) {
	emojitest.NeedFont(t)
	var emojis []string
	for r := '🌀'; len(emojis) < maxPictures+20; r++ {
		if len(Find([]rune{r}, func(rune) bool { return false })) == 1 {
			emojis = append(emojis, string(r))
		}
	}
	pictures, err := Pictures(context.Background(), emojis)
	if err != nil {
		t.Fatal(err)
	}
	if len(pictures) != maxPictures || pictures[emojis[0]] == nil {
		t.Fatalf("%d pictures of %s", len(pictures), strings.Join(emojis, ""))
	}
}
