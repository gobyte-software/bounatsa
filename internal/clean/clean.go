// Package clean makes text from outside safe to draw in a terminal.
//
// Status pages, IP services, certificates and error messages are written by
// other people. Drawn as they come, an escape sequence hidden in one could
// recolor the screen, retitle the window or, in some terminals, write to
// the clipboard. Everything that crosses into bounatsa goes through Text.
package clean

import (
	"strings"
	"unicode"
)

// Text returns s without control characters. Line breaks and tabs become
// spaces; escape and the other control codes are dropped, as are the
// Unicode controls that reorder or hide text.
func Text(s string) string {
	if strings.IndexFunc(s, unsafe) < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			b.WriteByte(' ')
		case unsafe(r):
			// dropped
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Texts cleans every string in list, in place.
func Texts(list []string) {
	for i := range list {
		list[i] = Text(list[i])
	}
}

func unsafe(r rune) bool {
	switch {
	case unicode.IsControl(r): // C0, DEL and C1, which includes ESC and CSI
		return true
	case r == unicode.ReplacementChar: // what invalid UTF-8 decodes to
		return true
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069: // bidi overrides
		return true
	case r == 0x200B, r == 0x200E, r == 0x200F, r == 0xFEFF: // invisible marks
		return true
	}
	return false
}
