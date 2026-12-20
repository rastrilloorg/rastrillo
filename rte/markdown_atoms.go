package rte

import "strings"

// mdAtomAt reads an atom at rs[index] and returns its node, the
// tag ("span" or "div") and the index after the closing tag, or a nil node.
// It is the writer's shape and nothing looser:
//
//	<span data-rst-atom="name" data-k="v">text</span>   (or div)
//
// attributes as name="value" in double quotes, names [a-z][a-z0-9-]*, in any
// order, the first of a name counting as in HTML; spaces or tabs between
// them; text up to the next <, which must start the closing tag. An atom is
// only a name in atoms; attributes it does not declare are read and dropped.
// Anything else (single quotes, a tag inside, an undeclared name) is not an
// atom, and the caller reads it as the literal it was.
//
// Inside the value and the text only &amp; &lt; &gt; &quot; &#13; and &#10;
// are character references, the ones mdAtomEscaper writes; any other & is
// itself. HTML's full table is not needed to read what the writer wrote, and
// a hand-written &copy; staying "&copy;" changes no word.
//
// It reads forward only and stops at the first < or " that ends a part, so
// a line of unclosed tags costs one pass.
func mdAtomAt(
	rs []rune,
	index int,
	atoms map[string]*Atom,
) (*atomNode, string, int) {
	if len(atoms) == 0 {
		return nil, "", 0
	}
	tag := ""
	switch {
	case mdHas(rs, index, "<span"):
		tag = "span"
	case mdHas(rs, index, "<div"):
		tag = "div"
	default:
		return nil, "", 0
	}
	attrs, pos := mdAtomAttributes(rs, index+1+len(tag))
	if attrs == nil {
		return nil, "", 0
	}
	tstart := pos
	for pos < len(rs) && rs[pos] != '<' {
		pos++
	}
	if !mdHas(rs, pos, "</"+tag+">") {
		return nil, "", 0
	}
	name, named := attrs["data-rst-atom"]
	atom := atoms[name]
	if !named || atom == nil {
		return nil, "", 0
	}
	node := &atomNode{
		name:  atom.Name,
		attrs: make(map[string]string, len(atom.Attrs)),
		text:  mdAtomUnescape(rs[tstart:pos]),
	}
	for _, key := range atom.Attrs {
		node.attrs[key] = attrs["data-"+key]
	}
	return node, tag, pos + len(tag) + 3
}

func mdHas(rs []rune, pos int, literal string) bool {
	for _, char := range literal {
		if pos >= len(rs) || rs[pos] != char {
			return false
		}
		pos++
	}
	return true
}

func mdAtomAttributes(rs []rune, pos int) (map[string]string, int) {
	attrs := map[string]string{}
	for {
		start := skipSpaces(rs, pos)
		if start < len(rs) && rs[start] == '>' {
			return attrs, start + 1
		}
		if start == pos || start >= len(rs) ||
			rs[start] < 'a' || rs[start] > 'z' {
			return nil, 0
		}
		for pos = start; pos < len(rs) && (rs[pos] >= 'a' && rs[pos] <= 'z' ||
			rs[pos] >= '0' && rs[pos] <= '9' || rs[pos] == '-'); pos++ {
		}
		name := string(rs[start:pos])
		if !mdHas(rs, pos, `="`) {
			return nil, 0
		}
		pos += 2
		valueStart := pos
		for pos < len(rs) && rs[pos] != '"' {
			pos++
		}
		if pos >= len(rs) {
			return nil, 0
		}
		if _, seen := attrs[name]; !seen {
			attrs[name] = mdAtomUnescape(rs[valueStart:pos])
		}
		pos++
	}
}

// mdAtomRefs are the character references an atom tag's value and text may
// hold in Markdown, and what each stands for.
var mdAtomRefs = []struct{ ref, char string }{
	{"&amp;", "&"}, {"&lt;", "<"}, {"&gt;", ">"},
	{"&quot;", `"`}, {"&#13;", "\r"}, {"&#10;", "\n"},
}

func mdAtomUnescape(rs []rune) string {
	text := string(rs)
	if !strings.Contains(text, "&") {
		return text
	}
	var builder strings.Builder
	for index := 0; index < len(text); {
		if text[index] == '&' {
			found := false
			for _, entity := range mdAtomRefs {
				if strings.HasPrefix(text[index:], entity.ref) {
					builder.WriteString(entity.char)
					index += len(entity.ref)
					found = true
					break
				}
			}
			if found {
				continue
			}
		}
		builder.WriteByte(text[index])
		index++
	}
	return builder.String()
}

// mdAtomEscaper escapes an atom tag's value and text in Markdown: what would
// end the value or the text, and the line breaks a Markdown line cannot hold.
var mdAtomEscaper = strings.NewReplacer(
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
	"\n",
	"&#10;",
)

// mdAtomTag is an atom's tag as the Markdown writer spells it: the HTML
// writer's shape, attributes in name order, escaped by mdAtomEscaper.
func mdAtomTag(atom *atomNode, block bool) string {
	tag := "span"
	if block {
		tag = "div"
	}
	var builder strings.Builder
	builder.WriteString("<" + tag + ` data-rst-atom="` + atom.name + `"`)
	for _, key := range sortedAttrs(atom) {
		builder.WriteString(
			" data-" + key + `="` + mdAtomEscaper.Replace(
				atom.attrs[key],
			) + `"`,
		)
	}
	builder.WriteString(
		">" + mdAtomEscaper.Replace(atom.text) + "</" + tag + ">",
	)
	return builder.String()
}
