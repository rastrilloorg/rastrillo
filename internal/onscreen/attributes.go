package onscreen

import (
	"bytes"
	"strings"

	"golang.org/x/net/html"
)

// lazyValue finds the value of a raw img tag's loading attribute when
// it says lazy and may be made eager. The tag starts at offset in the
// page. Only the value changes, so every byte around it, and so every
// other attribute, reads as it did.
func lazyValue(raw []byte, offset int, inPicture bool) (span, bool) {
	found := imageAttributes(raw)
	loading, sizes := found.loading, found.sizes
	if loading == nil || !isLazy(raw[loading.start:loading.end]) {
		return span{}, false
	}
	// sizes="auto" takes the width from layout, which the browser
	// allows only for a lazy image. Made eager, the image would fall
	// back to the full viewport width and could fetch a far larger
	// file from its srcset.
	if sizes != nil && isAuto(raw[sizes.start:sizes.end]) {
		return span{}, false
	}
	// A script loader finds its images by img[loading="lazy"] and
	// copies a data attribute into src; made eager, the image is never
	// found, and shows its placeholder, or nothing, for good.
	if found.scripted {
		return span{}, false
	}
	// Outside a picture, an img with no source of its own has nothing
	// for eager to fetch, and a loader with an attribute of its own
	// may need it lazy to find it.
	if !inPicture && !found.hasSource {
		return span{}, false
	}
	return span{offset + loading.start, offset + loading.end}, true
}

// image is what a raw img tag says about how it loads: the values of
// its first loading and sizes attributes, the ones the browser reads,
// or nil for one it lacks; whether a script fills in its source; and
// whether it has a src or srcset of its own.
type image struct {
	loading, sizes      *span
	scripted, hasSource bool
}

func imageAttributes(raw []byte) image {
	reader := tagReader{raw: raw}
	reader.skipName()
	var found image
	for {
		reader.skipSpace()
		letter, ok := reader.next()
		if !ok || letter == '>' {
			return found
		}
		reader.at--
		key := reader.key()
		value := reader.value(key.end)
		switch {
		case found.loading == nil && reader.is(key, "loading"):
			found.loading = &value
		case found.sizes == nil && reader.is(key, "sizes"):
			found.sizes = &value
		case namesASource(raw[key.start:key.end]):
			found.scripted = true
		case reader.is(key, "src") || reader.is(key, "srcset"):
			found.hasSource = found.hasSource || value.end > value.start
		}
	}
}

// declaresShadowRoot reports whether a raw template tag declares a
// shadow root, whose content the browser shows: shadowrootmode is
// open or closed.
func declaresShadowRoot(raw []byte) bool {
	reader := tagReader{raw: raw}
	reader.skipName()
	for {
		reader.skipSpace()
		letter, ok := reader.next()
		if !ok || letter == '>' {
			return false
		}
		reader.at--
		key := reader.key()
		value := reader.value(key.end)
		if reader.is(key, "shadowrootmode") {
			mode := strings.ToLower(html.UnescapeString(
				string(raw[value.start:value.end])))
			return mode == "open" || mode == "closed"
		}
	}
}

// slashInValue reports whether a raw tag ends "/>" with the slash in
// an unquoted value. HTML then reads the tag as open, but x/net/html's
// tokenizer can call it self-closing when it dropped a repeated
// attribute, so the walker cannot tell what the parser has open.
func slashInValue(raw []byte) bool {
	if !bytes.HasSuffix(raw, []byte("/>")) {
		return false
	}
	reader := tagReader{raw: raw}
	reader.skipName()
	last := span{}
	for {
		reader.skipSpace()
		letter, ok := reader.next()
		if !ok || letter == '>' {
			break
		}
		reader.at--
		key := reader.key()
		last = reader.value(key.end)
	}
	unquoted := last.start > 0 && raw[last.start-1] != '"' &&
		raw[last.start-1] != '\''
	return unquoted && last.end == len(raw)-1
}

// namesASource reports whether an attribute name is one a script
// loader keeps a source in: a data attribute with "src" in its name
// (data-src, data-srcset, data-lazy-src), or jQuery Lazy's
// data-original.
func namesASource(name []byte) bool {
	lower := strings.ToLower(string(name))
	return strings.HasPrefix(lower, "data-") &&
		(strings.Contains(lower, "src") || lower == "data-original")
}

func isLazy(value []byte) bool {
	return strings.EqualFold(html.UnescapeString(string(value)), "lazy")
}

// isAuto reports whether a sizes value allows auto sizes, as HTML
// defines it: the value is "auto", or starts "auto,", in any case.
func isAuto(value []byte) bool {
	text := strings.ToLower(html.UnescapeString(string(value)))
	return text == "auto" || strings.HasPrefix(text, "auto,")
}

// tagReader reads one raw tag the way golang.org/x/net/html's
// tokenizer does (readTag and the functions it calls), so the
// attributes it finds are the ones the tokenizer and the browser read.
// The tokenizer has already decided the tag is a tag; this only finds
// where each attribute starts and ends inside it.
type tagReader struct {
	raw []byte
	at  int
}

func (reader *tagReader) next() (byte, bool) {
	if reader.at >= len(reader.raw) {
		return 0, false
	}
	letter := reader.raw[reader.at]
	reader.at++
	return letter, true
}

func isSpace(letter byte) bool {
	switch letter {
	case ' ', '\n', '\r', '\t', '\f':
		return true
	}
	return false
}

func (reader *tagReader) skipSpace() {
	for reader.at < len(reader.raw) && isSpace(reader.raw[reader.at]) {
		reader.at++
	}
}

// skipName moves past "<" and the tag name.
func (reader *tagReader) skipName() {
	reader.at = 2
	for reader.at < len(reader.raw) {
		letter := reader.raw[reader.at]
		if isSpace(letter) || letter == '/' || letter == '>' {
			return
		}
		reader.at++
	}
}

// key reads an attribute name, which may start with "=".
func (reader *tagReader) key() span {
	start := reader.at
	for {
		letter, ok := reader.next()
		if !ok {
			return span{start, reader.at}
		}
		if letter == '=' && reader.at == start+1 {
			continue
		}
		if letter == '=' || letter == '/' || letter == '>' ||
			isSpace(letter) {
			reader.at--
			return span{start, reader.at}
		}
	}
}

// value reads the value after a name ending at keyEnd. With no "=",
// the attribute is the name alone and its value is empty.
func (reader *tagReader) value(keyEnd int) span {
	reader.skipSpace()
	letter, ok := reader.next()
	if !ok || letter == '/' {
		return span{keyEnd, keyEnd}
	}
	if letter != '=' {
		reader.at--
		return span{keyEnd, keyEnd}
	}
	reader.skipSpace()
	quote, ok := reader.next()
	switch {
	case !ok:
		return span{reader.at, reader.at}
	case quote == '>':
		reader.at--
		return span{reader.at, reader.at}
	case quote == '\'' || quote == '"':
		return reader.quoted(quote)
	}
	return reader.unquoted()
}

func (reader *tagReader) quoted(quote byte) span {
	start := reader.at
	for {
		letter, ok := reader.next()
		if !ok {
			return span{start, reader.at}
		}
		if letter == quote {
			return span{start, reader.at - 1}
		}
	}
}

func (reader *tagReader) unquoted() span {
	start := reader.at - 1
	for {
		letter, ok := reader.next()
		if !ok {
			return span{start, reader.at}
		}
		if isSpace(letter) || letter == '>' {
			reader.at--
			return span{start, reader.at}
		}
	}
}

// is reports whether the name at key is name, ignoring ASCII case as
// the tokenizer's lowering does.
func (reader *tagReader) is(key span, name string) bool {
	return key.end-key.start == len(name) &&
		hasPrefixFold(reader.raw[key.start:key.end], name)
}
