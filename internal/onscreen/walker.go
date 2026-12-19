package onscreen

import (
	"strings"

	"golang.org/x/net/html"
)

// walker follows the tokens of a page: where it is, how many images
// it has passed, which templates are open and how many of them are
// inert, whether the open picture has a source a script fills in, and
// which SVG and MathML elements are open.
//
// The tokenizer alone does not know that inside SVG or MathML a title
// is not raw text and CDATA is text; x/net/html's parser tells it, from
// its stack of open elements. The walker keeps that stack only while
// the nesting is the plain kind an icon or a chart has, where each end
// tag closes the element on top. Anything else, such as HTML inside a
// foreignObject or a stray end tag, sets lost and the walk stops,
// leaving every later image as it was: guessing there could rewrite
// text a reader sees (review round 2 on the eager-first-images branch).
type walker struct {
	offset, images, inert, pictures int
	templates                       []bool
	foreign                         []string
	scriptedSource, lost            bool
}

// step reads one token and returns the lazy loading value of an img
// that counts. An img inside a template is inert until a script copies
// it out, so it neither counts nor changes; one in a declarative
// shadow root is shown, and counts.
func (walk *walker) step(
	tokenizer *html.Tokenizer, kind html.TokenType, raw []byte,
) (span, bool) {
	switch {
	case kind == html.EndTagToken && len(walk.foreign) > 0:
		walk.endForeign(tagName(raw[2:]))
	case kind == html.EndTagToken && named(raw[2:], "template"):
		walk.closeTemplate()
	case kind == html.EndTagToken && named(raw[2:], "picture"):
		walk.closePicture()
	case kind != html.StartTagToken && kind != html.SelfClosingTagToken:
	case len(walk.foreign) > 0:
		walk.startForeign(tokenizer, raw, kind)
	default:
		return walk.startHTML(raw, kind)
	}
	return span{}, false
}

// startHTML opens SVG or MathML, or a template, which an HTML parser
// opens even when its tag ends "/>"; or it counts an img.
func (walk *walker) startHTML(
	raw []byte, kind html.TokenType,
) (span, bool) {
	opensForeign := named(raw[1:], "svg") || named(raw[1:], "math")
	switch {
	case opensForeign && slashInValue(raw):
		walk.lost = true
	case opensForeign && kind == html.StartTagToken:
		walk.foreign = append(walk.foreign, tagName(raw[1:]))
	case named(raw[1:], "template"):
		inert := !declaresShadowRoot(raw)
		walk.templates = append(walk.templates, inert)
		walk.inert += boolean(inert)
	case walk.inert == 0 && named(raw[1:], "picture"):
		walk.pictures++
		walk.scriptedSource = false
	case walk.pictures > 0 && walk.inert == 0 && named(raw[1:], "source"):
		// A loader that fills a picture's source finds the picture by
		// its img's loading="lazy", which must then stay.
		walk.scriptedSource = walk.scriptedSource ||
			imageAttributes(raw).scripted
	case walk.inert == 0 && named(raw[1:], "img"):
		walk.images++
		if walk.scriptedSource {
			return span{}, false
		}
		return lazyValue(raw, walk.offset, walk.pictures > 0)
	}
	return span{}, false
}

// closePicture ends a picture outside any inert template. Pictures do
// not nest, so one flag serves.
func (walk *walker) closePicture() {
	if walk.pictures == 0 || walk.inert > 0 {
		return
	}
	walk.pictures--
	walk.scriptedSource = false
}

func (walk *walker) closeTemplate() {
	last := len(walk.templates) - 1
	if last < 0 {
		return
	}
	walk.inert -= boolean(walk.templates[last])
	walk.templates = walk.templates[:last]
}

func boolean(value bool) int {
	if value {
		return 1
	}
	return 0
}

// startForeign opens an SVG or MathML element, whose content is never
// raw text. A tag that breaks out to HTML, or any tag inside an
// element whose content is HTML, is past what the walker follows.
func (walk *walker) startForeign(
	tokenizer *html.Tokenizer, raw []byte, kind html.TokenType,
) {
	name := tagName(raw[1:])
	top := walk.foreign[len(walk.foreign)-1]
	if breakout[name] || name == "font" || holdsHTML[top] ||
		slashInValue(raw) {
		walk.lost = true
		return
	}
	tokenizer.NextIsNotRawText()
	if kind == html.StartTagToken {
		walk.foreign = append(walk.foreign, name)
	}
}

func (walk *walker) endForeign(name string) {
	last := len(walk.foreign) - 1
	if walk.foreign[last] != name {
		walk.lost = true
		return
	}
	walk.foreign = walk.foreign[:last]
}

// tagName is the lower-case name at the start of a raw tag's text.
func tagName(text []byte) string {
	end := 0
	for end < len(text) && !isSpace(text[end]) &&
		text[end] != '/' && text[end] != '>' {
		end++
	}
	return strings.ToLower(string(text[:end]))
}

// holdsHTML is the SVG and MathML elements whose content the parser
// reads as HTML: x/net/html's htmlIntegrationPoint and
// mathMLTextIntegrationPoint.
var holdsHTML = map[string]bool{
	"foreignobject": true, "desc": true, "title": true,
	"mi": true, "mo": true, "mn": true, "ms": true, "mtext": true,
	"annotation-xml": true,
}

// breakout is x/net/html's list of start tags that end SVG or MathML
// content and are read as HTML.
var breakout = map[string]bool{
	"b": true, "big": true, "blockquote": true, "body": true, "br": true,
	"center": true, "code": true, "dd": true, "div": true, "dl": true,
	"dt": true, "em": true, "embed": true, "h1": true, "h2": true,
	"h3": true, "h4": true, "h5": true, "h6": true, "head": true,
	"hr": true, "i": true, "img": true, "li": true, "listing": true,
	"menu": true, "meta": true, "nobr": true, "ol": true, "p": true,
	"pre": true, "ruby": true, "s": true, "small": true, "span": true,
	"strong": true, "strike": true, "sub": true, "sup": true,
	"table": true, "tt": true, "u": true, "ul": true, "var": true,
}
