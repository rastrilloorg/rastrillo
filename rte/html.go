package rte

import (
	"slices"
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
func parseHTML(text string, field Field) []line {
	text = cleanHTML(text)
	root, err := html.ParseWithOptions(strings.NewReader(text), html.ParseOptionEnableScripting(false))
	if err != nil {
		// x/net/html refuses a tree nested deeper than 512 elements, and a
		// strings.Reader cannot fail, so this is that. No editor writes such
		// a thing, but storing "" for it would silently lose a person's words.
		return parseHTMLTokens(text)
	}
	body := findBody(root)
	if body == nil {
		// A frameset document has no body and so no words.
		return nil
	}
	readerState := &reader{atoms: field.atoms()}
	readerState.walk(body, scope{})
	readerState.flush(false, kParagraph)
	return readerState.doc
}

// cleanHTML is what both parsers here read instead of the value as sent.
//
// The browser decodes invalid UTF-8 to U+FFFD before parsing; doing the same
// keeps both sides' text identical and keeps stray bytes out of storage.
//
// NUL goes entirely. Browsers and x/net/html disagree about it before the
// body starts: Chrome skips a leading NUL, where x/net (following the spec)
// lets it start the body, so a <title> or <noscript> after it is a page's
// name in one and words in the other, and the editor would show a document
// the server does not store. Inside the body each turns it into nothing or
// U+FFFD by context (an attribute, a title, a table) and both agree, but a
// NUL is never a character a person meant, so dropping it everywhere costs
// nothing and leaves no context to disagree about. rte-html.js does the same.
func cleanHTML(text string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"), "\x00", "")
}

func findBody(doc *html.Node) *html.Node {
	for top := doc.FirstChild; top != nil; top = top.NextSibling {
		if top.Type != html.ElementNode || top.Data != "html" {
			continue
		}
		for child := top.FirstChild; child != nil; child = child.NextSibling {
			if child.Type == html.ElementNode && child.Data == "body" && child.Namespace == "" {
				return child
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
	// atoms are the field's, by name. Only the tree path sets them: the
	// token path reads an atom's tag as any other (parseHTMLTokens has why).
	atoms map[string]*Atom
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
func (readerState *reader) enter(name string, foreign bool, href func() (string, bool), sc scope) frame {
	if dropped[name] {
		return frame{role: roleDrop}
	}
	if foreign {
		return frame{sc: sc}
	}
	switch name {
	case "br":
		readerState.breakLine(sc.kind)
		return frame{role: roleBreak}
	case "strong", "b":
		sc.bold = true
	case "em", "i":
		sc.italic = true
	case "a":
		// An unsafe address unlinks its words even inside a safe link, so
		// what a reader sees linked is always the address the markup says.
		sc.href = ""
		if address, ok := href(); ok && linkOK(address) {
			sc.href = address
		}
	case "ul":
		return readerState.enterList(sc, kBullet)
	case "ol":
		return readerState.enterList(sc, kNumber)
	case "h1", "h2":
		return readerState.enterBlock(sc, kHeading)
	case "h3", "h4", "h5", "h6":
		return readerState.enterBlock(sc, kSubheading)
	case "li":
		if sc.list != kParagraph {
			return readerState.enterBlock(sc, sc.list)
		}
		// An item outside any list is only a line, like a div.
		return readerState.enterBlock(sc, sc.kind)
	case "p", "div":
		// A paragraph inside a heading or an item is how pasted markup
		// often wraps words (<li><p>a</p></li>); it marks where a line
		// starts and ends but leaves the line the kind its container gave.
		return readerState.enterBlock(sc, sc.kind)
	}
	return frame{sc: sc}
}

func (readerState *reader) enterBlock(sc scope, kind lineKind) frame {
	readerState.flush(false, sc.kind)
	sc.kind, sc.inLine = kind, true
	return frame{role: roleBlock, sc: sc, kind: kind, start: len(readerState.doc)}
}

// enterList: a list is not a line, but it is a boundary, so words before a
// nested list belong to the item above it, not to the first item inside it.
func (readerState *reader) enterList(sc scope, kind lineKind) frame {
	readerState.flush(false, sc.kind)
	sc.list = kind
	return frame{role: roleList, sc: sc}
}

// leave ends an element enter started. A block that produced no line is an
// empty line of its own: that is how <p></p> keeps an empty line while
// <div><p>a</p></div> stays one line, not two.
func (readerState *reader) leave(element frame) {
	switch element.role {
	case roleBlock:
		readerState.flush(false, element.kind)
		if len(readerState.doc) == element.start {
			readerState.doc = append(readerState.doc, line{kind: element.kind})
		}
	case roleList:
		readerState.flush(false, element.sc.kind)
	}
}

func (readerState *reader) walk(node *html.Node, sc scope) {
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		switch child.Type {
		case html.TextNode:
			readerState.text(child.Data, sc)
		case html.ElementNode:
			readerState.element(child, sc)
		}
	}
}

func (readerState *reader) element(node *html.Node, sc scope) {
	if atom := readerState.atomOf(node); atom != nil {
		readerState.atom(atom, node, sc)
		return
	}
	element := readerState.enter(node.Data, node.Namespace != "", func() (string, bool) { return nodeAttr(node, "href") }, sc)
	if element.role == roleDrop || element.role == roleBreak {
		return
	}
	readerState.walk(node, element.sc)
	readerState.leave(element)
}

// atomOf is the declared atom an element stores, or nil. Only an HTML span
// or div is one, and only by a name the field declares: anything else with a
// data-rst-atom is read as the markup it is, which keeps its words.
func (readerState *reader) atomOf(node *html.Node) *Atom {
	if len(readerState.atoms) == 0 || node.Namespace != "" || node.Data != "span" && node.Data != "div" {
		return nil
	}
	name, ok := nodeAttr(node, "data-rst-atom")
	if !ok {
		return nil
	}
	return readerState.atoms[name]
}

// atom reads a declared atom's element whole: nothing inside it is markup to
// the document. Its declared attributes are kept and every other one goes.
//
// An inline atom is a span among the words, wearing the marks around it. A
// block atom is a div alone on its line: outside every line and list, so
// that what owns the line is the atom and not a heading or an item it sits
// in. One in any other place, or spelt with the other tag, becomes its words
// where it stands, which is what an atom the field did not declare becomes.
func (readerState *reader) atom(atom *Atom, elementNode *html.Node, sc scope) {
	node := &atomNode{name: atom.Name, attrs: make(map[string]string, len(atom.Attrs)), text: atomWords(elementNode)}
	for _, key := range atom.Attrs {
		node.attrs[key], _ = nodeAttr(elementNode, "data-"+key)
	}
	switch {
	case !atom.Block && elementNode.Data == "span":
		if !readerState.open {
			readerState.open, readerState.kind, readerState.cur = true, sc.kind, nil
		}
		readerState.cur = append(readerState.cur, run{atom: node, bold: sc.bold, italic: sc.italic, href: sc.href})
	case atom.Block && elementNode.Data == "div" && !sc.inLine && sc.list == kParagraph:
		readerState.flush(false, sc.kind)
		readerState.doc = append(readerState.doc, line{kind: kAtom, atom: node})
	default:
		readerState.add(node.text, sc)
	}
}

// atomWords is an atom's words: the text inside its element, at any depth,
// less the elements whose content is never words (dropped). Markup inside
// is not kept, so the atom's words are text and nothing else.
func atomWords(node *html.Node) string {
	var builder strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		for char := node.FirstChild; char != nil; char = char.NextSibling {
			switch {
			case char.Type == html.TextNode:
				builder.WriteString(char.Data)
			case char.Type == html.ElementNode && !dropped[char.Data]:
				walk(char)
			}
		}
	}
	walk(node)
	return builder.String()
}

func (readerState *reader) text(text string, sc scope) {
	if sc.inLine {
		readerState.add(text, sc)
		return
	}
	for index, piece := range strings.Split(text, "\n") {
		if index > 0 {
			readerState.flush(false, sc.kind)
		}
		readerState.add(piece, sc)
	}
}

func (readerState *reader) add(text string, sc scope) {
	if text == "" {
		return
	}
	if !readerState.open {
		readerState.open, readerState.kind, readerState.cur = true, sc.kind, nil
	}
	readerState.cur = append(readerState.cur, run{text: text, bold: sc.bold, italic: sc.italic, href: sc.href})
}

// flush ends the open line. A line of nothing but whitespace is not a line:
// it is the indentation and newlines between blocks in hand-written markup.
// force (a br) emits it even so, empty, because a br is a person ending a
// line on purpose.
func (readerState *reader) flush(force bool, kind lineKind) {
	switch {
	case readerState.open && !blank(readerState.cur):
		readerState.doc = append(readerState.doc, line{kind: readerState.kind, runs: mergeRuns(readerState.cur)})
	case force:
		readerState.doc = append(readerState.doc, line{kind: kind})
	}
	readerState.open, readerState.cur = false, nil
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
func (readerState *reader) breakLine(kind lineKind) {
	readerState.flush(true, kind)
}

// voidElements never have content, so a tag of theirs opens nothing.
var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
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
	"title": true, "noframes": true, "script": true, "style": true, "template": true,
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
var stopAt = map[string]bool{"svg": true, "math": true, "noscript": true, "frameset": true}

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
// words is the safe side, since it never puts markup on the page.
//
// The browser has no depth limit, so this path has no shared fixture.
// TestHTMLTokenPathMatchesTreePath holds it to the tree path on every shared
// fixture instead; FuzzNormalizeHTML fuzzes it, and FuzzDeepPathHidesDropped
// checks that no text the tree path hides comes out of it.
func parseHTMLTokens(text string) []line {
	type open struct {
		name string
		f    frame
	}
	readerState := &reader{}
	var stack []open
	// opened counts the open elements of each name, so an end tag with no
	// element to close is ignored without scanning the stack: scanning on
	// every stray end tag made 50,000 of them under 50,000 open spans cost
	// two seconds. A scan now only passes elements it then closes.
	opened := map[string]int{}
	push := func(entry open) {
		stack = append(stack, entry)
		opened[entry.name]++
	}
	pop := func() {
		entry := stack[len(stack)-1]
		readerState.leave(entry.f)
		opened[entry.name]--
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
	// The tree builder implies a head before any body content and keeps
	// routing head content into it, an explicit </head> notwithstanding,
	// until something that belongs to the body arrives. A title's words
	// there are the page's name inside the dropped head, not the document's.
	inHead := true
	tokens := html.NewTokenizer(strings.NewReader(text))
	for {
		tt := tokens.Next()
		if tt == html.ErrorToken {
			break
		}
		// TagName and Text each consume what they return, so both are read
		// once, here.
		name, text := "", ""
		hasAttr := false
		isStart := tt == html.StartTagToken || tt == html.SelfClosingTagToken
		switch tt {
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			tag, more := tokens.TagName()
			name, hasAttr = string(tag), more
		case html.TextToken:
			text = string(tokens.Text())
		}
		// Checked before the skip: a <template> holding an <svg> is the
		// same unknown ground.
		if isStart && stopAt[name] {
			if tt == html.StartTagToken || name == "noscript" || name == "frameset" {
				break
			}
			// <svg/> and <math/> are empty: a foreign element closes on the
			// slash, and the tokenizer reports the slash only where the
			// browser's does (an unquoted a=/ is not one). The HTML two
			// ignore the slash, as the browser does. Nothing is open after
			// it, but it is body content, so the head is over.
			if skip == "" {
				inHead = false
			}
			continue
		}
		if skip != "" {
			switch {
			case name != skip:
			case tt == html.EndTagToken:
				if depth--; depth == 0 {
					skip = ""
				}
			default:
				depth++
			}
			continue
		}
		sc := top()
		if inHead {
			switch {
			case isStart && headContent[name]:
				if name == "title" || name == "noframes" || dropped[name] {
					skip, depth = name, 1
				}
				continue
			case isStart && (name == "html" || name == "head"):
				continue
			case tt == html.EndTagToken && name != "body" && name != "html" && name != "br":
				// Only those three end tags imply a body; the rest are
				// ignored in the head.
				continue
			case tt == html.TextToken:
				// Whitespace stays in the head; the first words start the
				// body without it.
				if text = strings.TrimLeft(text, htmlSpace); text == "" {
					continue
				}
			case tt == html.CommentToken, tt == html.DoctypeToken:
				continue
			}
			inHead = false
		}
		switch tt {
		case html.TextToken:
			// No NUL reaches here: cleanHTML took them out.
			readerState.text(text, sc)
		case html.StartTagToken, html.SelfClosingTagToken:
			if name == "head" {
				// The tree builder ignores a head start tag in the body.
				continue
			}
			href := func() (string, bool) {
				for more := hasAttr; more; {
					var key, value []byte
					key, value, more = tokens.TagAttr()
					if string(key) == "href" {
						return string(value), true
					}
				}
				return "", false
			}
			element := readerState.enter(name, false, href, sc)
			switch {
			case element.role == roleDrop:
				// HTML ignores the slash on <template/>: it still opens.
				skip, depth = name, 1
				continue
			case element.role == roleBreak, voidElements[name]:
				continue
			}
			push(open{name: name, f: element})
		case html.EndTagToken:
			if opened[name] == 0 {
				// The tree builder reads a stray </br> as <br> and a stray
				// </p> as an empty paragraph.
				if name == "br" || name == "p" {
					readerState.leave(readerState.enter(name, false, nil, sc))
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
	readerState.flush(false, kParagraph)
	return readerState.doc
}

// nodeAttr is the first value of an attribute, as a browser's getAttribute
// returns it.
func nodeAttr(node *html.Node, key string) (string, bool) {
	for _, attribute := range node.Attr {
		if attribute.Namespace == "" && attribute.Key == key {
			return attribute.Val, true
		}
	}
	return "", false
}

// writeHTML is a document's stored form, one block per line:
//
//	<p>…</p>  <h2>…</h2>  <h3>…</h3>  <ul>\n<li>…</li>\n</ul>  <ol>\n<li>…</li>\n</ol>
//	<div data-rst-atom="name" …>…</div>
//
// with consecutive items of one list kind in one list. The JS codec writes the
// same bytes; this is the shape both are held to.
//
// draw writes an atom (block: one that owns its line); nil writes the stored
// tag. Render passes the app's renderers here, and nothing else does.
func writeHTML(doc []line, draw func(atom *atomNode, block bool) string) string {
	// A field nobody filled in is stored empty, not as "<p></p>", so an
	// untouched optional field reads as empty to the app.
	if len(doc) == 0 || len(doc) == 1 && doc[0].kind == kParagraph && len(mergeRuns(doc[0].runs)) == 0 {
		return ""
	}
	if draw == nil {
		draw = storedAtomHTML
	}
	blocks := make([]string, 0, len(doc))
	for index := 0; index < len(doc); index++ {
		block := doc[index]
		switch block.kind {
		case kParagraph:
			blocks = append(blocks, "<p>"+writeRunsHTML(block.runs, draw)+"</p>")
		case kHeading:
			blocks = append(blocks, "<h2>"+writeRunsHTML(block.runs, draw)+"</h2>")
		case kSubheading:
			blocks = append(blocks, "<h3>"+writeRunsHTML(block.runs, draw)+"</h3>")
		case kBullet, kNumber:
			tag := "ul"
			if block.kind == kNumber {
				tag = "ol"
			}
			var builder strings.Builder
			builder.WriteString("<" + tag + ">\n")
			for ; index < len(doc) && doc[index].kind == block.kind; index++ {
				builder.WriteString("<li>" + writeRunsHTML(doc[index].runs, draw) + "</li>\n")
			}
			index--
			builder.WriteString("</" + tag + ">")
			blocks = append(blocks, builder.String())
		case kAtom:
			blocks = append(blocks, draw(block.atom, true))
		}
	}
	return strings.Join(blocks, "\n")
}

// storedAtomHTML is an atom's stored tag. Its attributes are written in name
// order, whatever order they were declared or read in, and only those with a
// value, since a missing one reads back as "": so equal atoms write equal
// bytes on both sides, and the JS codec, whose atoms always carry every
// attribute, cannot disagree about an empty one.
func storedAtomHTML(atom *atomNode, block bool) string {
	tag := "span"
	if block {
		tag = "div"
	}
	var builder strings.Builder
	builder.WriteString("<" + tag + ` data-rst-atom="` + atom.name + `"`)
	for _, key := range sortedAttrs(atom) {
		builder.WriteString(" data-" + key + `="` + attrEscaper.Replace(atom.attrs[key]) + `"`)
	}
	builder.WriteString(">" + textEscaper.Replace(atom.text) + "</" + tag + ">")
	return builder.String()
}

// sortedAttrs is the keys of an atom's attributes that have a value, in name
// order: the order both writers write them in.
func sortedAttrs(atom *atomNode) []string {
	keys := make([]string, 0, len(atom.attrs))
	for key, value := range atom.attrs {
		if value != "" {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// writeRunsHTML is one line's inline content, nesting marks link outside bold
// outside italic. Fixing the order is what lets equal documents write equal
// bytes, whatever order the input nested its tags in. draw is as writeHTML's.
func writeRunsHTML(runs []run, draw func(atom *atomNode, block bool) string) string {
	if draw == nil {
		draw = storedAtomHTML
	}
	var builder strings.Builder
	writeLinks(&builder, mergeRuns(runs), draw)
	return builder.String()
}

func writeLinks(builder *strings.Builder, runs []run, draw func(*atomNode, bool) string) {
	for len(runs) > 0 {
		count := 1
		for count < len(runs) && runs[count].href == runs[0].href {
			count++
		}
		if address := runs[0].href; address != "" {
			builder.WriteString(`<a href="` + attrEscaper.Replace(address) + `">`)
			writeBold(builder, runs[:count], draw)
			builder.WriteString("</a>")
		} else {
			writeBold(builder, runs[:count], draw)
		}
		runs = runs[count:]
	}
}

func writeBold(builder *strings.Builder, runs []run, draw func(*atomNode, bool) string) {
	for len(runs) > 0 {
		count := 1
		for count < len(runs) && runs[count].bold == runs[0].bold {
			count++
		}
		if runs[0].bold {
			builder.WriteString("<strong>")
			writeItalic(builder, runs[:count], draw)
			builder.WriteString("</strong>")
		} else {
			writeItalic(builder, runs[:count], draw)
		}
		runs = runs[count:]
	}
}

func writeItalic(builder *strings.Builder, runs []run, draw func(*atomNode, bool) string) {
	for _, part := range runs {
		text := textEscaper.Replace(part.text)
		if part.atom != nil {
			text = draw(part.atom, false)
		}
		if part.italic {
			builder.WriteString("<em>" + text + "</em>")
		} else {
			builder.WriteString(text)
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
