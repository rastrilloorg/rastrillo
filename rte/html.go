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

// dropped are the elements whose whole subtree goes, in any namespace (SVG
// has its own script and style). Their content is not words a person wrote:
// script and style are code, template is markup kept for later, iframe and
// (in a browser with scripting on) noscript hold raw markup as text, and head
// is the document's metadata. Every other element keeps its words, object
// included: an object's fallback content is what a reader without the
// plugin sees, so it is real content.
var dropped = map[string]bool{
	"script": true, "style": true, "template": true, "iframe": true,
	"noscript": true, "head": true,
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
		return parseHTMLTokens(s)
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

// reader collects lines from a stream of element starts and ends and text.
// The tree walk below drives it, and so does the tokenizer when the tree
// builder gives up, so both paths read by the same rules.
//
// A line opens when the first words arrive and is emitted at the next
// boundary (a block's start or end, a br, or a newline in bare text), so a
// boundary with nothing before it adds no line.
type reader struct {
	doc  []line
	cur  []run
	open bool
	kind lineKind
}

// role is what an element does to the lines around it.
type role uint8

const (
	roleInline role = iota // marks or nothing; its words join the open line
	roleDrop               // its subtree is skipped whole
	roleBreak              // br
	roleBlock              // p, div, h1-h6, li: a line of its own
	roleList               // ul, ol
)

// frame is one entered element: what leave needs to finish it.
type frame struct {
	role  role
	sc    scope    // the scope its content reads in
	kind  lineKind // a block's line kind
	start int      // len(doc) when a block was entered
}

// enter starts an element and returns the frame its content reads in.
// foreign is an SVG or MathML element: those share names with HTML ones (an
// svg <a> takes an href too), so only HTML elements carry meaning and the
// rest give their words. href is asked for only on an <a>.
func (r *reader) enter(name string, foreign bool, href func() (string, bool), sc scope) frame {
	if dropped[name] {
		return frame{role: roleDrop}
	}
	if foreign {
		return frame{sc: sc}
	}
	switch name {
	case "br":
		r.breakLine(sc.kind)
		return frame{role: roleBreak}
	case "strong", "b":
		sc.bold = true
	case "em", "i":
		sc.italic = true
	case "a":
		// An unsafe address unlinks its words even inside a safe link, so
		// what a reader sees linked is always the address the markup says.
		sc.href = ""
		if h, ok := href(); ok && linkOK(h) {
			sc.href = h
		}
	case "ul":
		return r.enterList(sc, kBullet)
	case "ol":
		return r.enterList(sc, kNumber)
	case "h1", "h2":
		return r.enterBlock(sc, kHeading)
	case "h3", "h4", "h5", "h6":
		return r.enterBlock(sc, kSubheading)
	case "li":
		if sc.list != kParagraph {
			return r.enterBlock(sc, sc.list)
		}
		// An item outside any list is only a line, like a div.
		return r.enterBlock(sc, sc.kind)
	case "p", "div":
		// A paragraph inside a heading or an item is how pasted markup
		// often wraps words (<li><p>a</p></li>); it marks where a line
		// starts and ends but leaves the line the kind its container gave.
		return r.enterBlock(sc, sc.kind)
	}
	return frame{sc: sc}
}

func (r *reader) enterBlock(sc scope, kind lineKind) frame {
	r.flush(false, sc.kind)
	sc.kind, sc.inLine = kind, true
	return frame{role: roleBlock, sc: sc, kind: kind, start: len(r.doc)}
}

// enterList: a list is not a line, but it is a boundary, so words before a
// nested list belong to the item above it, not to the first item inside it.
func (r *reader) enterList(sc scope, kind lineKind) frame {
	r.flush(false, sc.kind)
	sc.list = kind
	return frame{role: roleList, sc: sc}
}

// leave ends an element enter started. A block that produced no line is an
// empty line of its own: that is how <p></p> keeps an empty line while
// <div><p>a</p></div> stays one line, not two.
func (r *reader) leave(f frame) {
	switch f.role {
	case roleBlock:
		r.flush(false, f.kind)
		if len(r.doc) == f.start {
			r.doc = append(r.doc, line{kind: f.kind})
		}
	case roleList:
		r.flush(false, f.sc.kind)
	}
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
	f := r.enter(n.Data, n.Namespace != "", func() (string, bool) { return attr(n, "href") }, sc)
	if f.role == roleDrop || f.role == roleBreak {
		return
	}
	r.walk(n, f.sc)
	r.leave(f)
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
// force (a br) emits it even so, empty, because a br is a person ending a
// line on purpose.
func (r *reader) flush(force bool, kind lineKind) {
	switch {
	case r.open && !blank(r.cur):
		r.doc = append(r.doc, line{kind: r.kind, runs: mergeRuns(r.cur)})
	case force:
		r.doc = append(r.doc, line{kind: kind})
	}
	r.open, r.cur = false, nil
}

// breakLine is a br. It ends the line, empty or not, and the next line
// exists only if something arrives for it, as a browser draws it. So
// <p>a<br></p> is one line and <p><br></p> is one empty line, while
// <p>a<br><br></p> is "a" and an empty line.
//
// This is not the literal "a br starts a line" reading on purpose:
// contenteditable editors (Quill, ProseMirror's own hard breaks, the
// browsers' own) write <p><br></p> for one empty line, and a trailing br is
// invisible when rendered, so counting it would add a line to every value
// those editors wrote.
func (r *reader) breakLine(kind lineKind) {
	r.flush(true, kind)
}

// voidElements never have content, so a tag of theirs opens nothing.
var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
	"img": true, "input": true, "link": true, "meta": true, "param": true,
	"source": true, "track": true, "wbr": true,
}

// headContent are the start tags the tree builder keeps inside a head. Any
// other tag, or words, closes a head left open.
var headContent = map[string]bool{
	"base": true, "link": true, "meta": true, "title": true, "noscript": true,
	"script": true, "style": true, "template": true,
}

// parseHTMLTokens reads a value the tree builder refused, driving the same
// reader from the tokenizer, which has no depth limit. It keeps a stack of
// open elements and only a few of the tree builder's repairs: an end tag
// closes the nearest open element of its name and everything inside it; an
// end tag with nothing to close is ignored, except </br> and </p>; a head
// left open ends at the first thing that cannot be in a head; the slash is
// honoured only on void elements and inside SVG and MathML. Marks, links,
// line kinds and the drop list all apply as on the normal path, and SVG and
// MathML are dropped whole (see below for why).
//
// The browser has no such limit, so this path has no shared fixture.
// TestHTMLTokenPathMatchesTreePath holds it to the tree path on every shared
// fixture instead, and FuzzNormalizeHTML fuzzes it.
func parseHTMLTokens(s string) []line {
	type open struct {
		name string
		f    frame
	}
	r := &reader{}
	var stack []open
	// opened counts the open elements of each name, so an end tag with no
	// element to close is ignored without scanning the stack: scanning on
	// every stray end tag made 50,000 of them under 50,000 open spans cost
	// two seconds. A scan now only passes elements it then closes.
	opened := map[string]int{}
	push := func(o open) {
		stack = append(stack, o)
		opened[o.name]++
	}
	pop := func() {
		o := stack[len(stack)-1]
		r.leave(o.f)
		opened[o.name]--
		stack = stack[:len(stack)-1]
	}
	top := func() scope {
		if len(stack) == 0 {
			return scope{}
		}
		return stack[len(stack)-1].f.sc
	}
	// skip names the element being skipped, and depth counts nested
	// elements of that name only: no other end tag can end it.
	skip, depth := "", 0
	inHead := false
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		// TagName and Text each consume what they return, so both are read
		// once, here.
		name, text := "", ""
		hasAttr := false
		switch tt {
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			b, more := z.TagName()
			name, hasAttr = string(b), more
		case html.TextToken:
			text = string(z.Text())
		}
		if skip != "" {
			foreign := skip == "svg" || skip == "math"
			if foreign && (tt == html.StartTagToken || tt == html.SelfClosingTagToken) {
				// Nothing inside SVG or MathML is raw text to the tree
				// builder; letting the tokenizer go raw on an svg <style/>
				// would run past </svg> and swallow the rest.
				z.NextIsNotRawText()
			}
			switch {
			case name != skip:
			case tt == html.EndTagToken:
				if depth--; depth == 0 {
					skip = ""
				}
			case tt == html.SelfClosingTagToken && foreign:
				// <svg/> inside an svg closes itself; HTML's <template/>
				// does not, so only the foreign one is left uncounted.
			default:
				depth++
			}
			continue
		}
		sc := top()
		if inHead {
			switch {
			case tt == html.EndTagToken && name == "head":
				inHead = false
				continue
			case (tt == html.StartTagToken || tt == html.SelfClosingTagToken) && headContent[name]:
				// A title's words are the page's name, not the document's.
				if name == "title" || dropped[name] {
					skip, depth = name, 1
					if name == "noscript" {
						z.NextIsNotRawText()
					}
				}
				continue
			case tt == html.TextToken && strings.Trim(text, htmlSpace) == "":
				continue
			case tt == html.CommentToken, tt == html.DoctypeToken:
				continue
			}
			inHead = false
		}
		switch tt {
		case html.TextToken:
			// The tree builder drops NUL from text; this path must too, or
			// the next read of what it wrote would differ.
			r.text(strings.ReplaceAll(text, "\x00", ""), sc)
		case html.StartTagToken, html.SelfClosingTagToken:
			if name == "head" {
				// The tree builder ignores a head start tag anywhere but at
				// the top.
				inHead = len(r.doc) == 0 && !r.open
				continue
			}
			if name == "svg" || name == "math" {
				// This path drops SVG and MathML whole, unlike the tree
				// path, which keeps their words. Foreign-content rules
				// (integration points, breakouts, which slash counts, which
				// tags are raw) are what kept breaking this hand-rolled
				// reader, and it is reached only by input nested past 512
				// elements that no editor writes, so losing the words of
				// inline SVG there is the better trade.
				if tt == html.StartTagToken {
					skip, depth = name, 1
					z.NextIsNotRawText()
				}
				// <svg/> really is empty: in foreign content the slash
				// closes it, so it suppresses nothing after it.
				continue
			}
			if name == "noscript" {
				// As the tree builder does with scripting off.
				z.NextIsNotRawText()
			}
			href := func() (string, bool) {
				for more := hasAttr; more; {
					var k, v []byte
					k, v, more = z.TagAttr()
					if string(k) == "href" {
						return string(v), true
					}
				}
				return "", false
			}
			f := r.enter(name, false, href, sc)
			switch {
			case f.role == roleDrop:
				// HTML ignores the slash on <template/>: it still opens.
				skip, depth = name, 1
				continue
			case f.role == roleBreak, voidElements[name]:
				continue
			}
			push(open{name: name, f: f})
		case html.EndTagToken:
			if opened[name] == 0 {
				// The tree builder reads a stray </br> as <br> and a stray
				// </p> as an empty paragraph.
				if name == "br" || name == "p" {
					r.leave(r.enter(name, false, nil, sc))
				}
				continue
			}
			for stack[len(stack)-1].name != name {
				pop()
			}
			pop()
		}
	}
	for len(stack) > 0 {
		pop()
	}
	r.flush(false, kParagraph)
	return r.doc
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
