package rte

import (
	"strings"
	"unicode"

	"golang.org/x/net/html"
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
	for _, c := range href {
		if unicode.IsControl(c) {
			return false
		}
	}
	s := strings.TrimLeft(href, " ")
	colon := strings.IndexByte(s, ':')
	if colon < 0 {
		return false
	}
	switch asciiLower(s[:colon]) {
	case "https", "http", "mailto":
		return true
	}
	return false
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// dropped are elements whose content is never words a person wrote: code,
// styling, embedded documents and the document head. Their whole subtree goes,
// in any namespace, since SVG has its own script and style.
var dropped = map[string]bool{
	"script": true, "style": true, "template": true, "iframe": true,
	"object": true, "noscript": true, "head": true,
}

// parseHTML reads a stored HTML value into a document. It is absolute, unlike
// the paste mapper in rte-paste.js: an h2 is a heading wherever it appears and
// blank lines are kept, so reading what the writer wrote gives back the same
// document and a save with no edits changes nothing.
//
// It parses as a whole document with scripting off, the way the browser's
// DOMParser does, because the JS codec must build the same tree from the same
// bytes and the two parsers only agree when both follow the HTML5 tree
// builder from the same starting point.
func parseHTML(s string, f Field) []line {
	// The browser decodes invalid UTF-8 to U+FFFD before parsing; doing the
	// same keeps both sides' text identical and keeps stray bytes out of
	// storage.
	s = strings.ToValidUTF8(s, "\uFFFD")
	root, err := html.ParseWithOptions(strings.NewReader(s), html.ParseOptionEnableScripting(false))
	if err != nil {
		// x/net/html refuses a tree nested deeper than 512 elements, and a
		// strings.Reader cannot fail, so this is that. No editor writes such
		// a thing, but storing "" for it would silently lose a person's words.
		return parseHTMLWords(s)
	}
	body := findBody(root)
	if body == nil {
		// A frameset document has no body and so no words.
		return nil
	}
	r := &reader{}
	r.walk(body, scope{})
	r.flush(false, kParagraph)
	return r.doc
}

// lineTags end a line when parseHTMLWords meets them, open or closing, so
// the words of two blocks do not run together.
var lineTags = map[string]bool{
	"p": true, "div": true, "h1": true, "h2": true, "h3": true, "h4": true,
	"h5": true, "h6": true, "ul": true, "ol": true, "li": true, "br": true,
}

// parseHTMLWords reads a value the tree builder refused: its words only, as
// paragraphs, with no marks or links. It runs the tokenizer, which has no
// depth limit, and keeps the dropped elements' content out as parseHTML does,
// except head's: without a tree nothing closes a head left open, and
// skipping to its end tag would skip every word after it.
// The JS side has no such limit, so this path has no parity fixture.
func parseHTMLWords(s string) []line {
	r := &reader{}
	z := html.NewTokenizer(strings.NewReader(s))
	skip := 0
	for {
		switch z.Next() {
		case html.ErrorToken:
			r.flush(false, kParagraph)
			return r.doc
		case html.TextToken:
			if skip == 0 {
				// The tree builder drops NUL from text; this path must too,
				// or the next read of what it wrote would differ.
				r.text(strings.ReplaceAll(string(z.Text()), "\x00", ""), scope{})
			}
		case html.StartTagToken:
			name, _ := z.TagName()
			if dropped[string(name)] && string(name) != "head" {
				skip++
			} else if lineTags[string(name)] {
				r.flush(false, kParagraph)
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if dropped[string(name)] && string(name) != "head" && skip > 0 {
				skip--
			} else if lineTags[string(name)] {
				r.flush(false, kParagraph)
			}
		case html.SelfClosingTagToken:
			if name, _ := z.TagName(); lineTags[string(name)] {
				r.flush(false, kParagraph)
			}
		}
	}
}

func findBody(doc *html.Node) *html.Node {
	for top := doc.FirstChild; top != nil; top = top.NextSibling {
		if top.Type != html.ElementNode || top.Data != "html" {
			continue
		}
		for c := top.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && c.Data == "body" && c.Namespace == "" {
				return c
			}
		}
	}
	return nil
}

// scope is what an element's ancestors say about the words inside it.
type scope struct {
	kind lineKind // the kind a line opened here takes
	// inLine is true inside p, div, h1-h6 and li. Outside them text is bare,
	// and a newline in it ends a line: that is how a plain-text value, or a
	// scriptless person typing lines into the textarea, comes back as lines.
	inLine       bool
	list         lineKind // kBullet or kNumber inside ul/ol; kParagraph outside any list
	bold, italic bool
	href         string
}

// reader collects lines while walking the parsed tree. A line opens when the
// first words arrive and is emitted at the next boundary (a block's start or
// end, a br, or a newline in bare text), so a boundary with nothing before it
// adds no line.
type reader struct {
	doc  []line
	cur  []run
	open bool
	kind lineKind
}

func (r *reader) walk(n *html.Node, sc scope) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case html.TextNode:
			r.text(c.Data, sc)
		case html.ElementNode:
			r.element(c, sc)
		}
	}
}

func (r *reader) element(n *html.Node, sc scope) {
	if dropped[n.Data] {
		return
	}
	// SVG and MathML elements share names with HTML ones (an svg <a> takes an
	// href too). Only HTML elements carry meaning; the rest give their words.
	if n.Namespace != "" {
		r.walk(n, sc)
		return
	}
	switch n.Data {
	case "br":
		r.flush(true, sc.kind)
		return
	case "strong", "b":
		sc.bold = true
	case "em", "i":
		sc.italic = true
	case "a":
		// An unsafe address unlinks its words even inside a safe link, so
		// what a reader sees linked is always the address the markup says.
		sc.href = ""
		if h, ok := attr(n, "href"); ok && linkOK(h) {
			sc.href = h
		}
	case "ul":
		r.list(n, sc, kBullet)
		return
	case "ol":
		r.list(n, sc, kNumber)
		return
	case "h1", "h2":
		r.block(n, sc, kHeading)
		return
	case "h3", "h4", "h5", "h6":
		r.block(n, sc, kSubheading)
		return
	case "li":
		if sc.list != kParagraph {
			r.block(n, sc, sc.list)
			return
		}
		// An item outside any list is only a line, like a div.
		r.block(n, sc, sc.kind)
		return
	case "p", "div":
		// A paragraph inside a heading or an item is how pasted markup
		// often wraps words (<li><p>a</p></li>); it marks where a line
		// starts and ends but leaves the line the kind its container gave.
		r.block(n, sc, sc.kind)
		return
	}
	r.walk(n, sc)
}

// block reads one line-making element. If nothing inside it became a line,
// it is an empty line of its own: that is how <p></p> keeps an empty line
// while <div><p>a</p></div> stays one line, not two.
func (r *reader) block(n *html.Node, sc scope, kind lineKind) {
	r.flush(false, sc.kind)
	start := len(r.doc)
	sc.kind = kind
	sc.inLine = true
	r.walk(n, sc)
	r.flush(false, kind)
	if len(r.doc) == start {
		r.doc = append(r.doc, line{kind: kind})
	}
}

// list reads ul or ol. A list is not a line, but it is a boundary: words
// before a nested list belong to the item above it, not to the first item
// inside it.
func (r *reader) list(n *html.Node, sc scope, kind lineKind) {
	r.flush(false, sc.kind)
	sc.list = kind
	r.walk(n, sc)
	r.flush(false, sc.kind)
}

func (r *reader) text(s string, sc scope) {
	if sc.inLine {
		r.add(s, sc)
		return
	}
	for i, piece := range strings.Split(s, "\n") {
		if i > 0 {
			r.flush(false, sc.kind)
		}
		r.add(piece, sc)
	}
}

func (r *reader) add(s string, sc scope) {
	if s == "" {
		return
	}
	if !r.open {
		r.open, r.kind, r.cur = true, sc.kind, nil
	}
	r.cur = append(r.cur, run{text: s, bold: sc.bold, italic: sc.italic, href: sc.href})
}

// flush ends the open line. A line of nothing but whitespace is not a line:
// it is the indentation and newlines between blocks in hand-written markup.
// force (a br) emits a line even so, empty, because a br is a person ending
// a line on purpose.
func (r *reader) flush(force bool, kind lineKind) {
	switch {
	case r.open && !blank(r.cur):
		r.doc = append(r.doc, line{kind: r.kind, runs: mergeRuns(r.cur)})
	case force:
		r.doc = append(r.doc, line{kind: kind})
	}
	r.open, r.cur = false, nil
}

// attr is the first value of an attribute, as a browser's getAttribute
// returns it.
func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// writeHTML is a document's stored form, one block per line:
//
//	<p>…</p>  <h2>…</h2>  <h3>…</h3>  <ul>\n<li>…</li>\n</ul>  <ol>\n<li>…</li>\n</ol>
//
// with consecutive items of one list kind in one list. The JS codec writes the
// same bytes; this is the shape both are held to.
func writeHTML(doc []line) string {
	// A field nobody filled in is stored empty, not as "<p></p>", so an
	// untouched optional field reads as empty to the app.
	if len(doc) == 0 || len(doc) == 1 && doc[0].kind == kParagraph && len(mergeRuns(doc[0].runs)) == 0 {
		return ""
	}
	blocks := make([]string, 0, len(doc))
	for i := 0; i < len(doc); i++ {
		l := doc[i]
		switch l.kind {
		case kParagraph:
			blocks = append(blocks, "<p>"+writeRunsHTML(l.runs)+"</p>")
		case kHeading:
			blocks = append(blocks, "<h2>"+writeRunsHTML(l.runs)+"</h2>")
		case kSubheading:
			blocks = append(blocks, "<h3>"+writeRunsHTML(l.runs)+"</h3>")
		case kBullet, kNumber:
			tag := "ul"
			if l.kind == kNumber {
				tag = "ol"
			}
			var b strings.Builder
			b.WriteString("<" + tag + ">\n")
			for ; i < len(doc) && doc[i].kind == l.kind; i++ {
				b.WriteString("<li>" + writeRunsHTML(doc[i].runs) + "</li>\n")
			}
			i--
			b.WriteString("</" + tag + ">")
			blocks = append(blocks, b.String())
		}
		// kAtom lines are written by Task 8.
	}
	return strings.Join(blocks, "\n")
}

// writeRunsHTML is one line's inline content, nesting marks link outside bold
// outside italic. Fixing the order is what lets equal documents write equal
// bytes, whatever order the input nested its tags in.
func writeRunsHTML(runs []run) string {
	var b strings.Builder
	writeLinks(&b, mergeRuns(runs))
	return b.String()
}

func writeLinks(b *strings.Builder, runs []run) {
	for len(runs) > 0 {
		n := 1
		for n < len(runs) && runs[n].href == runs[0].href {
			n++
		}
		if h := runs[0].href; h != "" {
			b.WriteString(`<a href="` + attrEscaper.Replace(h) + `">`)
			writeBold(b, runs[:n])
			b.WriteString("</a>")
		} else {
			writeBold(b, runs[:n])
		}
		runs = runs[n:]
	}
}

func writeBold(b *strings.Builder, runs []run) {
	for len(runs) > 0 {
		n := 1
		for n < len(runs) && runs[n].bold == runs[0].bold {
			n++
		}
		if runs[0].bold {
			b.WriteString("<strong>")
			writeItalic(b, runs[:n])
			b.WriteString("</strong>")
		} else {
			writeItalic(b, runs[:n])
		}
		runs = runs[n:]
	}
}

func writeItalic(b *strings.Builder, runs []run) {
	for _, r := range runs {
		if r.italic {
			b.WriteString("<em>" + textEscaper.Replace(r.text) + "</em>")
		} else {
			b.WriteString(textEscaper.Replace(r.text))
		}
	}
}

// The escapers cover what would otherwise change meaning on the next read.
// A carriage return is among them because the parser turns a literal one
// into a newline: text holding one (from "&#13;") would read back different
// and a save with no edits would drift.
var (
	textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", "&#13;")
	attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\r", "&#13;")
)
