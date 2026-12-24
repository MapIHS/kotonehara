package textutil

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateNeverSplitsACharacter(t *testing.T) {
	for _, char := range []string{"a", "é", "あ", "😀"} {
		text := strings.Repeat(char, 50)
		for max := 0; max <= len(text)+1; max++ {
			got := Truncate(text, max, "...")
			if len(got) > max {
				t.Fatalf("%q max=%d: %d bytes", char, max, len(got))
			}
			if !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) {
				t.Fatalf("%q max=%d: broken text %q", char, max, got)
			}
			if max >= len(text) && got != text {
				t.Fatalf("%q max=%d: text that fits was changed", char, max)
			}
		}
	}
}

func TestTruncateMarksTheCut(t *testing.T) {
	if got := Truncate("abcdefghij", 8, "..."); got != "abcde..." {
		t.Fatalf("got %q", got)
	}
	if got := Truncate("ああああ", 9, "..."); got != "ああ..." {
		t.Fatalf("got %q", got)
	}
	if got := Truncate("abcdef", 3, ""); got != "abc" {
		t.Fatalf("got %q", got)
	}
}

func TestTruncateRepairsInvalidBytes(t *testing.T) {
	if got := Truncate("caf\xe9 au lait", 100, "..."); got != "caf\uFFFD au lait" {
		t.Fatalf("got %q", got)
	}
	// Each invalid byte grows to three, which must still respect the limit.
	got := Truncate(strings.Repeat("a\xff", 50), 60, "...")
	if len(got) > 60 || !utf8.ValidString(got) || !strings.HasSuffix(got, "...") {
		t.Fatalf("%d bytes: %q", len(got), got)
	}
}
