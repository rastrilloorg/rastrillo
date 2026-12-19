// Package onscreen makes the browser fetch the images a reader sees
// first while it reads the page, not after.
//
// The browser's preload scanner fetches images while the HTML is still
// arriving, and skips one marked loading="lazy" until layout shows it
// is near the screen. On a page the reader has seen before, such an
// image paints blank for a frame and then appears: it looks like the
// image reloading in place. A script cannot undo it, since the scanner
// has decided before any script runs (measured on the
// eager-first-images branch). So Rastrillo sends the first images of a
// whole page as loading="eager". The cost is that they are fetched
// even when they sit below a long article, and the page's load event
// waits for them.
package onscreen

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	"golang.org/x/net/html"
)

// pageImages is how many of a page's first img tags WritePage loads
// eagerly: about a screen's worth of a feed or a grid. Lazy loading
// still saves the fetches further down.
const pageImages = 8

var eager = []byte("eager")

// WritePage writes a whole rendered page to writer with
// loading="lazy" made loading="eager" on its first eight img tags.
//
// Only a whole document changes, one that starts with a doctype, so a
// partial rendered for a live region or a poll keeps its lazy images.
// When writer is an HTTP response that says it is not HTML, or has
// fixed a Content-Length that "eager" would overrun, the page goes as
// rendered too. It writes as bytes.Buffer.WriteTo does: nothing for an
// empty page, and io.ErrShortWrite for a short write. page is never
// written to.
func WritePage(writer io.Writer, page []byte) error {
	var values []span
	head := page[:min(len(page), scanLimit)]
	if isDocument(head) && mayChange(writer, head) {
		values = lazyValues(page, pageImages)
	}
	from := 0
	for _, value := range values {
		if err := write(writer, page[from:value.start]); err != nil {
			return err
		}
		if err := write(writer, eager); err != nil {
			return err
		}
		from = value.end
	}
	return write(writer, page[from:])
}

func write(writer io.Writer, piece []byte) error {
	if len(piece) == 0 {
		return nil
	}
	written, err := writer.Write(piece)
	if err == nil && written != len(piece) {
		return io.ErrShortWrite
	}
	return err
}

// isDocument reports whether page starts with a doctype, after white
// space: a whole page, not a partial. A page that starts with a byte
// order mark is left alone, since net/http types an untyped one as
// text/plain.
func isDocument(page []byte) bool {
	return hasPrefixFold(bytes.TrimLeft(page, " \t\n\f\r"), "<!doctype")
}

// mayChange reports whether an HTTP response's headers let its page
// change: it is HTML, by its Content-Type or, with none, by what
// net/http will sniff from head, and no Content-Length is fixed. A
// writer that is not a response may change.
func mayChange(writer io.Writer, head []byte) bool {
	response, ok := writer.(interface{ Header() http.Header })
	if !ok {
		return true
	}
	header := response.Header()
	// A Content-Type set empty stops net/http from sniffing one, and
	// with Rastrillo's nosniff the browser will not take it for HTML.
	values, typed := header["Content-Type"]
	if typed && (len(values) == 0 || values[0] == "") {
		return false
	}
	contentType := header.Get("Content-Type")
	if contentType == "" {
		contentType = http.DetectContentType(head)
	}
	kind, _, _ := strings.Cut(contentType, ";")
	isHTML := strings.EqualFold(strings.TrimSpace(kind), "text/html")
	return isHTML && header.Get("Content-Length") == ""
}

// span is a run of bytes: a value to replace, or an attribute's name
// or value inside a tag.
type span struct{ start, end int }

// lazyValues finds the lazy loading values of the first limit img
// tags, each tag counting whether lazy or not. A page with no img and
// no loading attribute, most of them, skips the tokenizer, and only
// the first scanLimit bytes are read: the images a reader sees first
// are near the top, and a page with a long inline script and no lazy
// image would otherwise be read to its end on every request.
func lazyValues(markup []byte, limit int) []span {
	scanned := markup[:min(len(markup), scanLimit)]
	cut := len(scanned) < len(markup)
	if !mentionsFold(scanned, "loading") || !mentionsFold(scanned, "<img") {
		return nil
	}
	tokenizer := html.NewTokenizer(bytes.NewReader(scanned))
	var walk walker
	var values []span
	for walk.images < limit && !walk.lost {
		// CDATA sections are text only in SVG and MathML, as in
		// x/net/html's parser; elsewhere one is a bogus comment.
		tokenizer.AllowCDATA(len(walk.foreign) > 0)
		kind := tokenizer.Next()
		raw := tokenizer.Raw()
		// A token that runs into the cut may hold more than was read.
		if kind == html.ErrorToken || cut &&
			walk.offset+len(raw) == len(scanned) {
			break
		}
		if value, lazy := walk.step(tokenizer, kind, raw); lazy {
			values = append(values, value)
		}
		walk.offset += len(raw)
	}
	return values
}

// scanLimit is how much of a page lazyValues reads.
const scanLimit = 128 << 10

// named reports whether a raw tag's name, at the start of text, is
// name: read from the bytes, since the tokenizer's TagName allocates
// for every tag.
func named(text []byte, name string) bool {
	if !hasPrefixFold(text, name) {
		return false
	}
	if len(text) == len(name) {
		return true // the input ends inside the tag
	}
	end := text[len(name)]
	return isSpace(end) || end == '/' || end == '>'
}

// mentionsFold reports whether markup holds word in any case. It looks
// for the word's last letter, in each case, with IndexByte, whose
// vector search is several times faster than IndexAny's.
func mentionsFold(markup []byte, word string) bool {
	last := word[len(word)-1]
	return endsAnyFold(markup, word, last) ||
		endsAnyFold(markup, word, last-'a'+'A')
}

// endsAnyFold reports whether word, in any case, ends at some letter
// in markup.
func endsAnyFold(markup []byte, word string, letter byte) bool {
	for at := len(word) - 1; at < len(markup); at++ {
		next := bytes.IndexByte(markup[at:], letter)
		if next < 0 {
			return false
		}
		at += next
		if hasPrefixFold(markup[at+1-len(word):], word) {
			return true
		}
	}
	return false
}

// hasPrefixFold is bytes.HasPrefix ignoring ASCII case; prefix is
// lower case.
func hasPrefixFold(text []byte, prefix string) bool {
	if len(text) < len(prefix) {
		return false
	}
	for index := range len(prefix) {
		letter := text[index]
		if 'A' <= letter && letter <= 'Z' {
			letter += 'a' - 'A'
		}
		if letter != prefix[index] {
			return false
		}
	}
	return true
}
