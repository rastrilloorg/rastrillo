package rte

import (
	"bytes"
	"encoding/json"
	"html/template"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"amadan.net/rastrillo/rastrillo/nodetest"
)

// testAtoms are the atoms testdata/test-atom.js registers in the browser,
// declared the same way here: the codec fixtures in atoms.json are written
// for a field holding exactly these. card's attributes are declared out of
// name order on purpose, so the fixtures pin that both writers sort them.
var testAtoms = []Atom{
	{Name: "tag", Attrs: []string{"id"}},
	{Name: "card", Block: true, Attrs: []string{"size", "id"}},
}

// atomFixture is one case in testdata/codec/atoms.json: html.json's shape
// plus the stored format it is written in.
type atomFixture struct {
	codecFixture
	Format string `json:"format"`
}

func loadAtomFixtures(t testing.TB) []atomFixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/codec/atoms.json")
	if err != nil {
		t.Fatal(err)
	}
	var fxs []atomFixture
	if err := json.Unmarshal(raw, &fxs); err != nil {
		t.Fatalf("parsing atoms.json: %v", err)
	}
	return fxs
}

func (fx atomFixture) field(t testing.TB) Field {
	t.Helper()
	field := Field{Off: parseOff(t, fx.Off), Single: fx.Single,
		Atoms: testAtoms}
	switch fx.Format {
	case "html":
	case "markdown":
		field.Format = Markdown
	default:
		t.Fatalf("fixture %q names unknown format %q", fx.Name, fx.Format)
	}
	return field
}

func TestAtomFixtures(t *testing.T) {
	for _, fx := range loadAtomFixtures(t) {
		t.Run(fx.Name, func(t *testing.T) {
			field := fx.field(t)
			if got := field.codec(fx.In); got != fx.Out {
				t.Errorf("codec(%q)\n got %q\nwant %q", fx.In, got, fx.Out)
			}
			if got := field.codec(fx.Out); got != fx.Out {
				t.Errorf("codec(out) drifted\n got %q\nwant %q", got, fx.Out)
			}
			// With no Render of its own an atom is drawn as it is stored,
			// so an HTML field renders exactly what it stores.
			if field.Format == HTML {
				if got := string(field.Render(fx.In)); got != fx.Out {
					t.Errorf("Render(%q)\n got %q\nwant %q", fx.In, got, fx.Out)
				}
			}
		})
	}
}

// TestAtomRenderGetsUntrustedAttrs: Render is the app's code and may write
// any markup, but its input comes from stored content, which anyone who can
// post the form controls. It is handed the attribute exactly as stored, not
// pre-escaped (escaping twice would show "&amp;" on the page), so the app's
// renderer must escape it, and one built with html/template does.
func TestAtomRenderGetsUntrustedAttrs(t *testing.T) {
	const hostile = `"><script>alert(1)</script>`
	chip := template.Must(template.New("").Parse(`<b class="chip" ` +
		`title="{{.ID}}">{{.Text}}</b>`))
	var gotAttrs map[string]string
	var gotText string
	render := func(attrs map[string]string, text string) template.HTML {
		gotAttrs, gotText = attrs, text
		var builder bytes.Buffer
		if err := chip.Execute(&builder, map[string]string{"ID": attrs["id"],
			"Text": text}); err != nil {
			t.Fatal(err)
		}
		return template.HTML(builder.String())
	}
	field := Field{Atoms: []Atom{{Name: "tag", Attrs: []string{"id"},
		Render: render}}}
	stored := field.Normalize(`<p><span data-rst-atom="tag" data-id="` +
		html.EscapeString(hostile) + `">&lt;i&gt;seven</span></p>`)

	out := string(field.Render(stored))
	if gotAttrs["id"] != hostile || gotText != "<i>seven" {
		t.Errorf("Render got attrs %q and text %q, want the stored values "+
			"unescaped: %q and %q", gotAttrs, gotText, hostile, "<i>seven")
	}
	want := `<p><b class="chip" title="&#34;&gt;&lt;script&gt;alert(1)` +
		`&lt;/script&gt;">&lt;i&gt;seven</b></p>`
	if out != want {
		t.Errorf("Render = %q\nwant %q", out, want)
	}
	if strings.Contains(out, "<script") {
		t.Errorf("Render = %q lets the attribute's markup through", out)
	}

	// The map is the renderer's own: changing it cannot reach the document,
	// so a second render sees the stored value again.
	field.Atoms[0].Render = func(attrs map[string]string,
		text string) template.HTML {
		attrs["id"] = "changed"
		return render(attrs, text)
	}
	field.Render(stored)
	field.Atoms[0].Render = render
	field.Render(stored)
	if gotAttrs["id"] != hostile {
		t.Errorf("a renderer changing its attrs changed the document: "+
			"second render got %q", gotAttrs["id"])
	}
}

// TestAtomRender: block atoms render as lines of their own and inline atoms
// inside the marks around them, in both formats, through the app's renderer.
func TestAtomRender(t *testing.T) {
	chip := func(attrs map[string]string, text string) template.HTML {
		return template.HTML(`<mark data-id="` +
			template.HTMLEscapeString(attrs["id"]) + `">` +
			template.HTMLEscapeString(text) + `</mark>`)
	}
	card := func(attrs map[string]string, text string) template.HTML {
		return template.HTML(`<figure>` +
			template.HTMLEscapeString(attrs["size"]+":"+text) + `</figure>`)
	}
	atoms := []Atom{
		{Name: "tag", Attrs: []string{"id"}, Render: chip},
		{Name: "card", Block: true, Attrs: []string{"size", "id"},
			Render: card},
	}
	want := `<p><strong>a <mark data-id="7">seven</mark></strong></p>` + "\n" +
		`<figure>big:Card</figure>`
	for _, testCase := range []struct {
		format Format
		stored string
	}{
		{HTML, `<p><strong>a <span data-rst-atom="tag" data-id="7">seven` +
			`</span></strong></p><div data-rst-atom="card" ` +
			`data-size="big">Card</div>`},
		{Markdown,
			"**a <span data-rst-atom=\"tag\" data-id=\"7\">seven</span>**\n\n" +
				"<div data-rst-atom=\"card\" data-size=\"big\">Card</div>"},
	} {
		field := Field{Format: testCase.format, Atoms: atoms}
		if got := string(field.Render(testCase.stored)); got != want {
			t.Errorf("%s Render\n got %q\nwant %q", field.FormatName(), got,
				want)
		}
	}
	single := Field{Single: true, Atoms: atoms}
	if got, want := string(single.Render(`<p>x <span data-rst-atom="tag" `+
		`data-id="7">seven</span></p>`)),
		`x <mark data-id="7">seven</mark>`; got != want {
		t.Errorf("single Render = %q, want %q", got, want)
	}
}

// TestAtomText: an atom reads as its words in plain text, or as its Text
// says.
func TestAtomText(t *testing.T) {
	stored := `<p>Hi <span data-rst-atom="tag" data-id="7">seven</span></p>` +
		`<div data-rst-atom="card" data-id="1">Card</div>`
	if got, want := (Field{Atoms: testAtoms}).Text(stored),
		"Hi seven\nCard"; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
	atoms := []Atom{
		{Name: "tag", Attrs: []string{"id"}, Text: func(attrs map[string]string,
			text string) string {
			return "@" + text + "#" + attrs["id"]
		}},
		{Name: "card", Block: true, Attrs: []string{"id"},
			Text: func(_ map[string]string, text string) string {
				return "[" +
					text + "]"
			}},
	}
	if got, want := (Field{Atoms: atoms}).Text(stored),
		"Hi @seven#7\n[Card]"; got != want {
		t.Errorf("Text with Text funcs = %q, want %q", got, want)
	}
}

func TestAtomNames(t *testing.T) {
	if got := (Field{}).AtomNames(); got != "" {
		t.Errorf("no atoms: AtomNames = %q", got)
	}
	if got := (Field{Atoms: testAtoms}).AtomNames(); got != "tag card" {
		t.Errorf("AtomNames = %q, want %q", got, "tag card")
	}
	if err := (Field{Atoms: testAtoms}).Check(); err != nil {
		t.Errorf("Check of good atoms: %v", err)
	}
	// A declaration the stored form cannot carry is refused: the page
	// cannot name it and the codecs do not read it, so its markup is words
	// on both sides rather than an atom only one side keeps.
	for _, bad := range []Atom{
		{Name: ""}, {Name: "Tag"}, {Name: "1tag"}, {Name: "a_b"}, {Name: "a b"},
		{Name: "paragraph"}, {Name: "heading"}, {Name: "subheading"},
		{Name: "doc"}, {Name: "text"},
		// The schema's groups and marks: an atom named after one would
		// stand in for it in the browser's schema.
		{Name: "line"}, {Name: "inline"}, {Name: "line", Block: true},
		{Name: "inline", Block: true},
		{Name: "link"}, {Name: "bold"}, {Name: "italic"},
		{Name: "x", Attrs: []string{"Id"}}, {Name: "x", Attrs: []string{""}},
		{Name: "x", Attrs: []string{"text"}}, {Name: "x",
			Attrs: []string{"rst-atom"}},
		{Name: "x", Attrs: []string{"id", "id"}},
	} {
		field := Field{Atoms: []Atom{bad, {Name: "ok"}}}
		if err := field.Check(); err == nil {
			t.Errorf("Check accepts %+v", bad)
		}
		if got := field.AtomNames(); got != "ok" {
			t.Errorf("AtomNames with %+v = %q, want only the good one", bad,
				got)
		}
	}
	dup := Field{Atoms: []Atom{{Name: "tag"}, {Name: "tag", Block: true}}}
	if err := dup.Check(); err == nil {
		t.Error("Check accepts the same name twice")
	}
	if got := dup.AtomNames(); got != "tag" {
		t.Errorf("AtomNames with a repeated name = %q, want it once", got)
	}
	// The first declaration of a name is the one that counts.
	if got := dup.Normalize(`<div data-rst-atom="tag">x</div><p><span ` +
		`data-rst-atom="tag">y</span></p>`); got != `<p>x</p>`+"\n"+
		`<p><span data-rst-atom="tag">y</span></p>` {
		t.Errorf("a repeated name: Normalize = %q", got)
	}
}

// TestAtomDeepPathReadsText: past x/net/html's nesting limit the token path
// reads, and it does not know atoms (html.go's parseHTMLTokens has why). An
// atom there keeps its words and loses being an atom, which is the way it
// fails: never markup the field does not declare.
func TestAtomDeepPathReadsText(t *testing.T) {
	field := Field{Atoms: testAtoms}
	got := field.Normalize(tooDeep +
		`<p><span data-rst-atom="tag" data-id="7">seven</span></p>`)
	if got != "<p>seven</p>" {
		t.Errorf("Normalize past the nesting limit = %q, want the atom's words",
			got)
	}
}

// atomMarkupOK fails unless out holds only the writer's elements and the
// declared atoms' stored shape: a span or div naming a declared atom, with
// declared data attributes and nothing else.
func atomMarkupOK(t *testing.T, label, out string, atoms []Atom) {
	t.Helper()
	root, err := html.Parse(strings.NewReader(out))
	if err != nil {
		t.Fatalf("%s: parsing output: %v", label, err)
	}
	var walk func(node *html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && (node.Data == "span" ||
			node.Data == "div") && node.Namespace == "" {
			name, _ := nodeAttr(node, "data-rst-atom")
			var decl *Atom
			for index := range atoms {
				if atoms[index].Name == name &&
					atoms[index].Block == (node.Data == "div") {
					decl = &atoms[index]
				}
			}
			if decl == nil {
				t.Errorf("%s: output %q holds a %s that is no declared atom",
					label, out, node.Data)
				return
			}
			for _, attribute := range node.Attr {
				ok := attribute.Key == "data-rst-atom"
				for _, key := range decl.Attrs {
					ok = ok || attribute.Key == "data-"+key
				}
				if !ok || attribute.Namespace != "" {
					t.Errorf("%s: output %q holds attribute %s on atom %s",
						label, out, attribute.Key, name)
				}
			}
			for child := node.FirstChild; child != nil; child =
				child.NextSibling {
				if child.Type != html.TextNode {
					t.Errorf("%s: output %q holds markup inside atom %s",
						label, out, name)
				}
			}
			return
		}
		if node.Type == html.ElementNode {
			if node.Namespace != "" || !writerElements[node.Data] {
				t.Errorf("%s: output %q holds element %s:%s", label, out,
					node.Namespace, node.Data)
			}
			for _, attribute := range node.Attr {
				if node.Data != "a" || attribute.Key != "href" ||
					attribute.Namespace != "" {
					t.Errorf("%s: output %q holds attribute %s on %s", label,
						out, attribute.Key, node.Data)
				} else if !linkOK(attribute.Val) {
					t.Errorf("%s: output %q links to %q", label, out,
						attribute.Val)
				}
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
}

// FuzzNormalizeAtoms is the codecs' fuzz properties for a field that
// declares atoms: a save is idempotent in either format, and what is stored
// (HTML) or rendered (both) holds nothing but the writer's markup and the
// declared atoms with their declared attributes.
func FuzzNormalizeAtoms(f *testing.F) {
	for _, fx := range loadAtomFixtures(f) {
		f.Add(fx.In, fx.Format == "markdown", uint16(parseOff(f, fx.Off)),
			fx.Single)
	}
	for _, value := range hostileValues {
		f.Add(value, false, uint16(0), false)
	}
	f.Add(`<span data-rst-atom="tag" data-id="1"><span data-rst-atom="tag" `+
		`data-id="2">x</span></span>`, false, uint16(0), false)
	f.Add(`<div data-rst-atom="card"><div data-rst-atom="card">x</div></div>`,
		false, uint16(0), false)
	f.Fuzz(func(t *testing.T, in string, md bool, off uint16, single bool) {
		fd := Field{Off: Feature(off), Single: single, Atoms: testAtoms}
		if md {
			fd.Format = Markdown
		}
		once := fd.Normalize(in)
		if twice := fd.Normalize(once); twice != once {
			t.Fatalf("not idempotent for %q (md=%v off=%b single=%v)\n "+
				"once %q\ntwice %q", in, md, off, single, once, twice)
		}
		// The words check is the codec's promise (see FuzzNormalizeMarkdown):
		// Normalize differs from it only by storing a document that shows
		// nothing as "".
		kept := fd.codec(in)
		doc, err := fd.read(in)
		if err != nil {
			t.Fatal(err)
		}
		if once != kept && !(once == "" && wordless(doc)) {
			t.Fatalf("Normalize(%q) = %q, but the codec wrote %q and the "+
				"document shows something", in, once, kept)
		}
		if before, after := fd.Text(in),
			fd.Text(kept); wordLines(before) != wordLines(after) {
			t.Fatalf("a save changed the words of %q (md=%v off=%b "+
				"single=%v)\nbefore %q\n after %q", in, md, off, single,
				before, after)
		}
		rendered := string(fd.Render(in))
		atomMarkupOK(t, "Render", rendered, testAtoms)
		if !md {
			atomMarkupOK(t, "Normalize", once, testAtoms)
			if rendered != once {
				t.Fatalf("Render(%q) = %q, Normalize = %q", in, rendered, once)
			}
		}
	})
}

// atomHeavyLines are long lines of atom tags, whole and cut short, for the
// shapes that would make a tag reader quadratic: openers whose value or
// words run on to the end, and many atoms on one line, each of which the
// Markdown writer reads back.
var atomHeavyLines = map[string]string{
	"unclosed values": strings.Repeat(`<span data-rst-atom="tag" data-id="x `,
		30000),
	"unclosed words": strings.Repeat(`<span data-rst-atom="tag">x `, 30000),
	"no closing tag": strings.Repeat(`<span data-rst-atom="tag">x</spa `,
		30000),
	"many atoms": strings.Repeat(`*<span data-rst-atom="tag" `+
		`data-id="1">x</span>* `, 20000),
	"many attributes": `<span data-rst-atom="tag"` + strings.Repeat(` a="b"`,
		50000) + `>x</span>`,
	"references": `<span data-rst-atom="tag">` +
		strings.Repeat("&amp;&lt;&#1", 30000) + `</span>`,
	"block openers": strings.Repeat(`<div data-rst-atom="card">`, 30000),
}

// TestAtomNormalizeIsLinear is TestMarkdownNormalizeIsLinear for a field
// declaring atoms, in both formats: a POST is untrusted.
func TestAtomNormalizeIsLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	for _, field := range []Field{{Format: Markdown, Atoms: testAtoms},
		{Atoms: testAtoms}} {
		for name, in := range atomHeavyLines {
			done := make(chan struct{})
			go func() { field.Normalize(in); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Errorf("%s %s: Normalize of %d bytes took over 5s",
					field.FormatName(), name, len(in))
				<-done
			}
		}
	}
}

// TestAtomReservedNamesNode holds the JS side's reserved names to Go's and to
// the schema: every name rte-schema.js gives a node, a group or a mark, with
// atoms of both kinds in it, must be refused by Go and by JS, and the two
// lists must be the same list. atom_node.mjs also has registerAtom and the
// codec refuse line and inline, as inline and as block atoms.
func TestAtomReservedNamesNode(t *testing.T) {
	t.Parallel()
	raw := nodetest.Run(t, nodetest.Cmd{Args: []string{"atom_node.mjs"}})
	var got struct {
		Reserved   []string          `json:"reserved"`
		SchemaUses []string          `json:"schemaUses"`
		Accepted   map[string]string `json:"accepted"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("harness returned unparseable results: %v\n%s", err, raw)
	}
	js := map[string]bool{}
	for _, name := range got.Reserved {
		js[name] = true
		if !reservedAtomNames[name] {
			t.Errorf("JS reserves %q and Go does not", name)
		}
	}
	for name := range reservedAtomNames {
		if !js[name] {
			t.Errorf("Go reserves %q and JS does not", name)
		}
	}
	if len(got.SchemaUses) == 0 {
		t.Fatal("the harness found no names in the schema")
	}
	for _, name := range got.SchemaUses {
		if !reservedAtomNames[name] {
			t.Errorf("rte-schema.js uses %q, which an atom may still take",
				name)
		}
	}
	for what, err := range got.Accepted {
		t.Errorf("JS accepted %s: %s", what, err)
	}
}
