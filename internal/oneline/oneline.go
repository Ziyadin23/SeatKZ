// Package oneline holds the rule for texts that are shown on one line: the names of
// people and clubs, and the titles and places of events.
package oneline

import (
	"strings"
	"unicode"
)

// Tidy makes each run of white space in s, tabs and line breaks too, one space, and
// drops it at the ends. It can't be seen which kind of space is there, or how many,
// so nobody is refused for a pasted tab and no two names differ only in that.
func Tidy(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// Strip takes out of s what such a text can't hold: line breaks and other control
// characters, and bytes that aren't UTF-8.
func Strip(s string) string {
	return strings.Map(func(r rune) rune {
		// The two Unicode line breaks aren't filed under control characters.
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

// OK reports whether s can be shown as it is: there is nothing to strip, and at
// least one character of it can be seen. Invisible characters beside visible ones
// are fine, because joined emoji and some scripts are written with them.
func OK(s string) bool {
	return Strip(s) == s && strings.ContainsFunc(s, visible)
}

// visible reports whether r shows up on its own. Letters, digits, punctuation and
// symbols do; spaces, accents and characters like the zero-width space don't.
// Unicode files a few blank characters under letters and symbols, so those are
// named.
func visible(r rune) bool {
	return unicode.In(r, unicode.L, unicode.N, unicode.P, unicode.S) &&
		!unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) && r != '\u2800' // empty braille
}
