package rte

import (
	"strings"

	"golang.org/x/net/html"
)

// voidElements never have content, so a tag of theirs opens nothing.
var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr":  true,
	"img": true, "input": true, "link": true, "meta": true, "param": true,
	"source": true, "track": true, "wbr": true,
}

// headContent are the start tags the tree builder routes into the head while
// no body content has arrived, before and after an explicit </head>. Those
// that hold text (title and noframes are raw text to the tokenizer) or
// markup (template, and the dropped script and style) are skipped by name;
// the rest are empty.
var headContent = map[string]bool{
	"base": true, "basefont": true, "bgsound": true, "link": true, "meta": true,
	"title": true, "noframes": true, "script": true, "style": true,
	"template": true,
}

// stopAt are the start tags after which the token path reads nothing more.
// Each opens a context in which the browser decides by tree state, not by
// tag name, what the tokenizer does next: in SVG and MathML, whether <style>
// is raw text and <![CDATA[ is text depends on integration points, and
// which element </svg> closes depends on what is open; a </noscript> is
// ignored while a special element (div, p, li…) is open inside it; after
// <frameset> the browser draws no text at all. This path has no tree, so it
// cannot know. Three rounds of counting tags through those contexts each
// ended the same way: an input on which this tokenizer and the browser's
// disagreed about where a </svg> or </template> was, and a word the browser
// had put inside a <style> came out as text. Reading nothing after the tag
// cannot show such a word, whatever follows. It loses the rest of the
// document, which is accepted for this path: it is reached only by input
// nested past 512 elements, which no editor writes.
var stopAt = map[string]bool{
	"svg":      true,
	"math":     true,
	"noscript": true,
	"frameset": true,
}

// parseHTMLTokens reads a value the tree builder refused, driving the same
// reader from the tokenizer, which has no depth limit. It keeps a stack of
// open elements and only a few of the tree builder's repairs: an end tag
// closes the nearest open element of its name and everything inside it; an
// end tag with nothing to close is ignored, except </br> and </p>; head
// content before the first body content goes with the head; the slash is
// honoured only on void elements. Marks, links, line kinds and the drop list
// all apply as on the normal path. Where the browser's next step depends on
// the tree (stopAt), reading stops.
//
// What makes this sound without a tree: until a stopAt tag, the browser's
// tokenizer and this one are in the same state at every byte, because in
// plain HTML context a tag's name alone decides whether it is raw text
// (script, style, iframe, title, textarea, xmp, noembed, noframes,
// plaintext) and <![CDATA[ is never text, so both see the same tags; the
// dropped elements' extents are then decided by the tokenizer (raw text) or
// by the nearest end tag of the same name (template, head), which the name
// count reproduces. A stopAt tag is the first token at which that stops
// being true, and both tokenizers see it as a tag for the same reason.
//
// Atoms are not read here: their tags are spans and divs like any other,
// so an atom keeps its words and stops being an atom. Reading them would mean
// collecting an element's words from the token stream, with every rule above
// applied a second time inside it, for input no editor writes; failing to
// words is the safe side for app atoms. An enabled picture must instead
// stop the import because a successful save would discard its reference.
//
// The browser has no depth limit, so this path has no shared fixture.
// TestHTMLTokenPathMatchesTreePath holds it to the tree path on every shared
// fixture instead; FuzzNormalizeHTML fuzzes it, and FuzzDeepPathHidesDropped
// checks that no text the tree path hides comes out of it.
func parseHTMLTokens(text string, field Field) ([]line, error) {
	stream := tokenReader{
		pictures: field.Pictures != nil,
		opened:   map[string]int{},
		inHead:   true,
		input:    html.NewTokenizer(strings.NewReader(text)),
	}
	for stream.next() {
		if stream.err != nil {
			return nil, stream.err
		}
	}
	for len(stream.stack) > 0 {
		stream.pop()
	}
	stream.flush(false, kParagraph)
	return stream.doc, nil
}

type openElement struct {
	name  string
	frame frame
}

type tokenReader struct {
	htmlReader
	input *html.Tokenizer
	stack []openElement
	// Counting open tags keeps the work linear for many stray end tags
	// inside deeply nested spans. A scan only passes tags it then closes.
	opened   map[string]int
	inHead   bool
	pictures bool
	// Only a matching end tag can close the element being skipped.
	skip  string
	depth int
}

func (stream *tokenReader) pop() {
	last := len(stream.stack) - 1
	entry := stream.stack[last]
	stream.leave(entry.frame)
	stream.opened[entry.name]--
	stream.stack = stream.stack[:last]
}

func (stream *tokenReader) top() scope {
	if len(stream.stack) == 0 {
		return scope{}
	}
	return stream.stack[len(stream.stack)-1].frame.sc
}

type htmlToken struct {
	kind           html.TokenType
	name, text     string
	start, hasAttr bool
}

func (stream *tokenReader) next() bool {
	token := htmlToken{kind: stream.input.Next()}
	switch token.kind {
	case html.ErrorToken:
		return false
	case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
		name, more := stream.input.TagName()
		token.name, token.hasAttr = string(name), more
		token.start = token.kind != html.EndTagToken
	case html.TextToken:
		token.text = string(stream.input.Text())
	}
	// Even in a skipped template, foreign content can change which
	// bytes the browser reads as tags. Only SVG and MathML honour "/>".
	if token.start && stopAt[token.name] {
		if token.kind == html.StartTagToken ||
			token.name == "noscript" || token.name == "frameset" {
			return false
		}
		if stream.skip == "" {
			stream.inHead = false
		}
		return true
	}
	if stream.skip != "" {
		stream.skipContent(token)
	} else if !stream.inHead || stream.startsBody(&token) {
		stream.inHead = false
		stream.body(token)
	}
	return true
}

func (stream *tokenReader) skipContent(token htmlToken) {
	if token.name != stream.skip {
		return
	}
	if token.kind != html.EndTagToken {
		stream.depth++
		return
	}
	stream.depth--
	if stream.depth == 0 {
		stream.skip = ""
	}
}

// Until body content arrives, even after an explicit </head>, the tree
// builder treats a title as the page name and discards leading spaces.
func (stream *tokenReader) startsBody(token *htmlToken) bool {
	name := token.name
	switch {
	case token.start && headContent[name]:
		if name == "title" || name == "noframes" || dropped[name] {
			stream.skip, stream.depth = name, 1
		}
		return false
	case token.start:
		return name != "html" && name != "head"
	case token.kind == html.EndTagToken:
		return name == "body" || name == "html" || name == "br"
	case token.kind == html.TextToken:
		token.text = strings.TrimLeft(token.text, htmlSpace)
		return token.text != ""
	}
	return false
}

func (stream *tokenReader) body(token htmlToken) {
	sc := stream.top()
	switch token.kind {
	case html.TextToken:
		stream.text(token.text, sc)
	case html.StartTagToken, html.SelfClosingTagToken:
		if token.name != "head" {
			stream.startTag(token, sc)
		}
	case html.EndTagToken:
		stream.endTag(token.name, sc)
	}
}

func (stream *tokenReader) attr(token htmlToken, name string) (string, bool) {
	for more := token.hasAttr; more; {
		var key, value []byte
		key, value, more = stream.input.TagAttr()
		if string(key) == name {
			return string(value), true
		}
	}
	return "", false
}

func (stream *tokenReader) startTag(token htmlToken, sc scope) {
	href := func() (string, bool) { return stream.attr(token, "href") }
	name := token.name
	if stream.pictures && (name == "div" || name == "span") {
		atom, _ := stream.attr(token, "data-rst-atom")
		if atom == pictureAtom.Name {
			stream.err = ErrPicture
			return
		}
	}
	element := stream.enter(name, false, href, sc)
	switch {
	case element.role == roleDrop:
		// HTML ignores the slash on <template/>. It still opens.
		stream.skip, stream.depth = name, 1
	case element.role == roleBreak, voidElements[name]:
	default:
		stream.stack = append(stream.stack, openElement{name, element})
		stream.opened[name]++
	}
}

func (stream *tokenReader) endTag(name string, sc scope) {
	if stream.opened[name] == 0 {
		// The tree builder reads a stray </br> as <br> and a stray
		// </p> as an empty paragraph.
		if name == "br" || name == "p" {
			stream.leave(stream.enter(name, false, nil, sc))
		}
		return
	}
	for stream.stack[len(stream.stack)-1].name != name {
		stream.pop()
	}
	stream.pop()
}
