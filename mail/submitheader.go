package mail

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// The line lengths of RFC 5322 §2.1.1: lines should fit in 78
// characters and must fit in 998, without the CRLF. SES refuses a raw
// message with a longer line.
const (
	foldWidth     = 78
	maxHeaderLine = 998
	// RFC 2047 §2 counts the field name on the first line and the
	// leading space on each continuation toward the 76 characters.
	maxWordLine    = 76
	maxEncodedWord = maxWordLine - 1
	// maxPlainText is the longest header text written as it is. Plain
	// text is never folded, so longer text is encoded, and encoded words
	// can always be.
	maxPlainText = 900
)

// Changing the first word's length on existing mail would change its
// wire bytes. Only HTML list mail starts with the RFC 2047 line limit.
type headerEncoder struct{ maxEncodedLine int }

// foldPoint marks, in a header this package builds, the one kind of
// place it may fold: after an encoded word, where the folding white
// space is not part of the value. A space anywhere else may be
// meaningful (two spaces in a quoted local part, or in a Subject), and
// unfolding would not give it back. Inputs never hold a control byte,
// so the mark cannot come from a caller.
const foldPoint = "\x01"

// plainText reports whether text can go in a header as it is: ASCII,
// short enough never to need folding, and with no "=?", which a reader
// would try to decode as an encoded word.
func plainText(text string) bool {
	return ascii(text) && len(text) <= maxPlainText &&
		!strings.Contains(text, "=?")
}

// A fold inside a character makes both encoded words invalid. The
// narrower alphabet of RFC 2047 §5(3) also works in display names.
func (encoder headerEncoder) encodedWords(field, text string) string {
	const prefix, suffix = "=?utf-8?q?", "?="
	const overhead = len(prefix) + len(suffix)
	first := encoder.maxEncodedLine - len(field) - len(": ")
	room := min(maxEncodedWord, first) - overhead
	var words []string
	var word strings.Builder
	for _, char := range text {
		piece := qChar(char)
		if word.Len()+len(piece) > room {
			words = append(words, prefix+word.String()+suffix)
			word.Reset()
			room = maxEncodedWord - overhead
		}
		word.WriteString(piece)
	}
	words = append(words, prefix+word.String()+suffix)
	return strings.Join(words, foldPoint)
}

// qChar is one character in Q encoding: a space is "_", the safe ASCII
// set is itself, and everything else is its UTF-8 bytes as =XX.
func qChar(char rune) string {
	switch {
	case char == ' ':
		return "_"
	case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z',
		char >= '0' && char <= '9', strings.ContainsRune("!*+-/", char):
		return string(char)
	}
	var out strings.Builder
	var buffer [utf8.UTFMax]byte
	for _, octet := range buffer[:utf8.EncodeRune(buffer[:], char)] {
		fmt.Fprintf(&out, "=%02X", octet)
	}
	return out.String()
}

// Only encoded words introduce fold points. A mailbox that moves to
// its own line must stay whole, even if it is longer than 76 characters.
func (encoder headerEncoder) foldHeader(header []byte) ([]byte, error) {
	lines := strings.Split(string(header), "\r\n")
	wrapAt := min(foldWidth, encoder.maxEncodedLine)
	for index, line := range lines {
		field, _, _ := strings.Cut(line, ":")
		lines[index] = foldLine(line, wrapAt)
		for _, physical := range strings.Split(lines[index], "\r\n") {
			limit := encoder.lineLimit(field, physical)
			if len(physical) > limit {
				return nil, headerTooLong(field, len(physical), limit)
			}
		}
	}
	return []byte(strings.Join(lines, "\r\n")), nil
}

// Our encoder puts encoded words first. Looking for =? anywhere on
// the line would also match literal text inside a mailbox or URL.
func (encoder headerEncoder) lineLimit(field, line string) int {
	value := strings.TrimPrefix(line, field+":")
	first, _, _ := strings.Cut(strings.TrimPrefix(value, " "), " ")
	if strings.HasPrefix(first, "=?") && strings.HasSuffix(first, "?=") {
		return encoder.maxEncodedLine
	}
	return maxHeaderLine
}

func headerTooLong(field string, length, limit int) error {
	target := field + " value"
	switch field {
	case "From", "To", "Reply-To":
		target = field + " address"
	case "List-Unsubscribe":
		target = field + " URL"
	}
	return fmt.Errorf("rastrillo/mail: shorten the %s; its header line "+
		"has %d characters and the limit is %d", target, length, limit)
}

// pieces[0] holds the field name and the first word. Folding straight
// after the colon would leave the first line without a value.
func foldLine(line string, wrapAt int) string {
	pieces := strings.Split(line, foldPoint)
	var out strings.Builder
	out.WriteString(pieces[0])
	width := len(pieces[0])
	for _, piece := range pieces[1:] {
		if width+1+len(piece) > wrapAt {
			out.WriteString("\r\n")
			width = 0
		}
		out.WriteString(" " + piece)
		width += 1 + len(piece)
	}
	return out.String()
}
