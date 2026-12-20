package rte

import (
	"strings"

	"golang.org/x/net/html"
)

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
func parseHTML(text string, field Field) ([]line, error) {
	text = cleanHTML(text)
	root, err := html.ParseWithOptions(
		strings.NewReader(text),
		html.ParseOptionEnableScripting(false),
	)
	if err != nil {
		// x/net/html refuses a tree nested deeper than 512 elements, and a
		// strings.Reader cannot fail, so this is that. No editor writes such
		// a thing, but storing "" for it would silently lose a person's words.
		return parseHTMLTokens(text, field)
	}
	body := findBody(root)
	if body == nil {
		// A frameset document has no body and so no words.
		return nil, nil
	}
	reader := &htmlReader{atoms: field.atoms()}
	reader.walk(body, scope{})
	reader.flush(false, kParagraph)
	return reader.doc, reader.err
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
			if child.Type == html.ElementNode && child.Data == "body" &&
				child.Namespace == "" {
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
	list         lineKind // kParagraph means outside a list.
	bold, italic bool
	href         string
}

// htmlReader collects lines from a stream of element starts and ends and text.
// The tree walk below drives it, and so does the tokenizer when the tree
// builder gives up, so both paths read by the same rules.
//
// A line opens when the first words arrive and is emitted at the next
// boundary (a block's start or end, a br, or a newline in bare text), so a
// boundary with nothing before it adds no line.
type htmlReader struct {
	doc  []line
	err  error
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
func (reader *htmlReader) enter(
	name string,
	foreign bool,
	href func() (string, bool),
	sc scope,
) frame {
	if dropped[name] {
		return frame{role: roleDrop}
	}
	if foreign {
		return frame{sc: sc}
	}
	switch name {
	case "br":
		reader.breakLine(sc.kind)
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
		return reader.enterList(sc, kBullet)
	case "ol":
		return reader.enterList(sc, kNumber)
	case "h1", "h2":
		return reader.enterBlock(sc, kHeading)
	case "h3", "h4", "h5", "h6":
		return reader.enterBlock(sc, kSubheading)
	case "li":
		if sc.list != kParagraph {
			return reader.enterBlock(sc, sc.list)
		}
		fallthrough
	case "p", "div":
		// An unlisted item or a wrapper like <li><p> keeps its parent's kind.
		return reader.enterBlock(sc, sc.kind)
	}
	return frame{sc: sc}
}

func (reader *htmlReader) enterBlock(sc scope, kind lineKind) frame {
	reader.flush(false, sc.kind)
	sc.kind, sc.inLine = kind, true
	return frame{role: roleBlock, sc: sc, kind: kind, start: len(reader.doc)}
}

// enterList: a list is not a line, but it is a boundary, so words before a
// nested list belong to the item above it, not to the first item inside it.
func (reader *htmlReader) enterList(sc scope, kind lineKind) frame {
	reader.flush(false, sc.kind)
	sc.list = kind
	return frame{role: roleList, sc: sc}
}

// leave ends an element enter started. A block that produced no line is an
// empty line of its own: that is how <p></p> keeps an empty line while
// <div><p>a</p></div> stays one line, not two.
func (reader *htmlReader) leave(element frame) {
	switch element.role {
	case roleBlock:
		reader.flush(false, element.kind)
		if len(reader.doc) == element.start {
			reader.doc = append(reader.doc, line{kind: element.kind})
		}
	case roleList:
		reader.flush(false, element.sc.kind)
	}
}

func (reader *htmlReader) walk(node *html.Node, sc scope) {
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		switch child.Type {
		case html.TextNode:
			reader.text(child.Data, sc)
		case html.ElementNode:
			reader.element(child, sc)
		}
	}
}

func (reader *htmlReader) element(node *html.Node, sc scope) {
	if atom := reader.atomOf(node); atom != nil {
		reader.atom(atom, node, sc)
		return
	}
	element := reader.enter(
		node.Data,
		node.Namespace != "",
		func() (string, bool) { return nodeAttr(node, "href") },
		sc,
	)
	if element.role == roleDrop || element.role == roleBreak {
		return
	}
	reader.walk(node, element.sc)
	reader.leave(element)
}

// atomOf is the declared atom an element stores, or nil. Only an HTML span
// or div is one, and only by a name the field declares: anything else with a
// data-rst-atom is read as the markup it is, which keeps its words.
func (reader *htmlReader) atomOf(node *html.Node) *Atom {
	if len(reader.atoms) == 0 || node.Namespace != "" ||
		node.Data != "span" && node.Data != "div" {
		return nil
	}
	name, ok := nodeAttr(node, "data-rst-atom")
	if !ok {
		return nil
	}
	return reader.atoms[name]
}

// atom reads a declared atom's element whole: nothing inside it is markup to
// the document. Its declared attributes are kept and every other one goes.
//
// An inline atom is a span among the words, wearing the marks around it. A
// block atom is a div alone on its line: outside every line and list, so
// that what owns the line is the atom and not a heading or an item it sits
// in. A misplaced app atom keeps its words. Doing that to a picture
// would silently detach a file when the app saved the imported value.
func (reader *htmlReader) atom(atom *Atom, elementNode *html.Node, sc scope) {
	node := &atomNode{
		name:  atom.Name,
		attrs: make(map[string]string, len(atom.Attrs)),
		text:  reader.atomWords(elementNode),
	}
	for _, key := range atom.Attrs {
		node.attrs[key], _ = nodeAttr(elementNode, "data-"+key)
	}
	switch {
	case !atom.Block && elementNode.Data == "span":
		if !reader.open {
			reader.open, reader.kind, reader.cur = true, sc.kind, nil
		}
		reader.cur = append(
			reader.cur,
			run{atom: node, bold: sc.bold, italic: sc.italic, href: sc.href},
		)
	case atom.Block && elementNode.Data == "div" && !sc.inLine &&
		sc.list == kParagraph:
		reader.flush(false, sc.kind)
		reader.doc = append(reader.doc, line{kind: kAtom, atom: node})
	case atom == &pictureAtom:
		reader.err = ErrPicture
	default:
		reader.add(node.text, sc)
	}
}

// atomWords is an atom's words: the text inside its element, at any depth,
// less the elements whose content is never words (dropped). Markup inside
// is not kept, so the atom's words are text and nothing else.
func (reader *htmlReader) atomWords(node *html.Node) string {
	var builder strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		for char := node.FirstChild; char != nil; char = char.NextSibling {
			switch {
			case char.Type == html.TextNode:
				builder.WriteString(char.Data)
			case char.Type == html.ElementNode && !dropped[char.Data]:
				if reader.atomOf(char) == &pictureAtom {
					reader.err = ErrPicture
					return
				}
				walk(char)
			}
		}
	}
	walk(node)
	return builder.String()
}

func (reader *htmlReader) text(text string, sc scope) {
	if sc.inLine {
		reader.add(text, sc)
		return
	}
	for index, piece := range strings.Split(text, "\n") {
		if index > 0 {
			reader.flush(false, sc.kind)
		}
		reader.add(piece, sc)
	}
}

func (reader *htmlReader) add(text string, sc scope) {
	if text == "" {
		return
	}
	if !reader.open {
		reader.open, reader.kind, reader.cur = true, sc.kind, nil
	}
	reader.cur = append(
		reader.cur,
		run{text: text, bold: sc.bold, italic: sc.italic, href: sc.href},
	)
}

// flush ends the open line. A line of nothing but whitespace is not a line:
// it is the indentation and newlines between blocks in hand-written markup.
// force (a br) emits it even so, empty, because a br is a person ending a
// line on purpose.
func (reader *htmlReader) flush(force bool, kind lineKind) {
	switch {
	case reader.open && !blank(reader.cur):
		reader.doc = append(
			reader.doc,
			line{kind: reader.kind, runs: mergeRuns(reader.cur)},
		)
	case force:
		reader.doc = append(reader.doc, line{kind: kind})
	}
	reader.open, reader.cur = false, nil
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
func (reader *htmlReader) breakLine(kind lineKind) {
	reader.flush(true, kind)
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
