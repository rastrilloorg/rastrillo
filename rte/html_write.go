package rte

import (
	"slices"
	"strings"
)

type atomWriter func(atom *atomNode, block bool) string

// writeHTML is a document's stored form, one block per line:
//
//	<p>…</p>  <h2>…</h2>  <h3>…</h3>
//	<ul>\n<li>…</li>\n</ul>  <ol>\n<li>…</li>\n</ol>
//	<div data-rst-atom="name" …>…</div>
//
// with consecutive items of one list kind in one list. The JS codec writes the
// same bytes; this is the shape both are held to.
//
// draw writes an atom (block: one that owns its line); nil writes the stored
// tag. Render passes the app's renderers here, and nothing else does.
func writeHTML(doc []line, draw atomWriter) string {
	// A field nobody filled in is stored empty, not as "<p></p>", so an
	// untouched optional field reads as empty to the app.
	if len(doc) == 0 || len(doc) == 1 &&
		doc[0].kind == kParagraph && len(mergeRuns(doc[0].runs)) == 0 {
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
			blocks = append(
				blocks,
				"<p>"+writeRunsHTML(block.runs, draw)+"</p>",
			)
		case kHeading:
			blocks = append(
				blocks,
				"<h2>"+writeRunsHTML(block.runs, draw)+"</h2>",
			)
		case kSubheading:
			blocks = append(
				blocks,
				"<h3>"+writeRunsHTML(block.runs, draw)+"</h3>",
			)
		case kBullet, kNumber:
			list, count := listHTML(doc[index:], draw)
			blocks = append(blocks, list)
			index += count - 1
		case kAtom:
			blocks = append(blocks, draw(block.atom, true))
		}
	}
	return strings.Join(blocks, "\n")
}

func listHTML(doc []line, draw atomWriter) (string, int) {
	kind, tag := doc[0].kind, "ul"
	if kind == kNumber {
		tag = "ol"
	}
	var builder strings.Builder
	builder.WriteString("<" + tag + ">\n")
	count := 0
	for count < len(doc) && doc[count].kind == kind {
		body := writeRunsHTML(doc[count].runs, draw)
		builder.WriteString("<li>" + body + "</li>\n")
		count++
	}
	builder.WriteString("</" + tag + ">")
	return builder.String(), count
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
		builder.WriteString(
			" data-" + key + `="` + attrEscaper.Replace(atom.attrs[key]) + `"`,
		)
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
func writeRunsHTML(runs []run, draw atomWriter) string {
	if draw == nil {
		draw = storedAtomHTML
	}
	var builder strings.Builder
	writeLinks(&builder, mergeRuns(runs), draw)
	return builder.String()
}

func writeLinks(builder *strings.Builder, runs []run, draw atomWriter) {
	for len(runs) > 0 {
		count := 1
		for count < len(runs) && runs[count].href == runs[0].href {
			count++
		}
		if address := runs[0].href; address != "" {
			builder.WriteString(
				`<a href="` + attrEscaper.Replace(address) + `">`,
			)
			writeBold(builder, runs[:count], draw)
			builder.WriteString("</a>")
		} else {
			writeBold(builder, runs[:count], draw)
		}
		runs = runs[count:]
	}
}

func writeBold(builder *strings.Builder, runs []run, draw atomWriter) {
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

func writeItalic(builder *strings.Builder, runs []run, draw atomWriter) {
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
	textEscaper = strings.NewReplacer(
		"&",
		"&amp;",
		"<",
		"&lt;",
		">",
		"&gt;",
		"\r",
		"&#13;",
	)
	attrEscaper = strings.NewReplacer(
		"&",
		"&amp;",
		"<",
		"&lt;",
		">",
		"&gt;",
		`"`,
		"&quot;",
		"\r",
		"&#13;",
	)
)
