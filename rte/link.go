package rte

import (
	"strings"
	"unicode"
)

// linkOK reports whether a link address may be kept. Only https:, http: and
// mailto: are, in any letter case; every other address loses its link and
// keeps its words. Anything else a browser will follow (javascript:, data:,
// vbscript:, a relative path that becomes one on some other page) is refused
// by default rather than listed.
//
// An address with a control character anywhere is refused before the scheme
// is read, because browsers delete tabs and newlines from inside a URL:
// "java\tscript:" is javascript: to them, and must not be "no scheme" here.
// The scheme is compared as ASCII, since a browser only accepts ASCII
// letters there and Unicode lowercasing maps some lookalikes (U+0130) onto
// them. The address itself is kept exactly as written.
func linkOK(href string) bool {
	for _, char := range href {
		if unicode.IsControl(char) {
			return false
		}
	}
	text := strings.TrimLeft(href, " ")
	colon := strings.IndexByte(text, ':')
	if colon < 0 {
		return false
	}
	switch asciiLower(text[:colon]) {
	case "https", "http", "mailto":
		return true
	}
	return false
}

func asciiLower(text string) string {
	data := []byte(text)
	for index, char := range data {
		if 'A' <= char && char <= 'Z' {
			data[index] = char + 'a' - 'A'
		}
	}
	return string(data)
}
