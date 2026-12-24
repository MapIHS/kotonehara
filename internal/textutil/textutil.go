// Package textutil prepares text for WhatsApp messages.
package textutil

import (
	"strings"
	"unicode/utf8"
)

// Truncate returns s as valid UTF-8 in at most max bytes. Text that had to be
// cut ends with suffix, and a character is never split.
func Truncate(s string, max int, suffix string) string {
	if len(s) <= max {
		s = strings.ToValidUTF8(s, "\uFFFD")
		if len(s) <= max {
			return s
		}
	}
	return clip(s, max-len(suffix)) + clip(suffix, max)
}

func clip(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) > max {
		s = s[:runeBoundary(s, max)]
	}
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) > max {
		s = s[:runeBoundary(s, max)]
	}
	return s
}

// runeBoundary moves cut back to the start of the character it falls in.
func runeBoundary(s string, cut int) int {
	for i := cut; i >= 0 && i > cut-utf8.UTFMax; i-- {
		if utf8.RuneStart(s[i]) {
			return i
		}
	}
	return cut
}
