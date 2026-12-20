package rte

import (
	"strings"
	"testing"
)

func TestTextJoinsLines(t *testing.T) {
	stored := `<h2>T</h2><p>a <strong>b</strong> &amp; <a href="https://` +
		`example.com">c</a></p>` +
		`<ul><li>d</li><li>e</li></ul><p></p><p>f</p>`
	if got, want := (Field{}).Text(stored),
		"T\na b & c\nd\ne\n\nf"; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
	if got, want := (Field{Single: true}).Text(`<p>a</p><p>b</p>`),
		"a b"; got != want {
		t.Errorf("single Text = %q, want %q", got, want)
	}
	// Text is for previews and search, so it must not carry markup a
	// hostile value smuggled in.
	if got, want := (Field{}).Text(`<p>a<script>alert(1)</script></p>`),
		"a"; got != want {
		t.Errorf("Text of hostile value = %q, want %q", got, want)
	}
	if got := (Field{}).Text(""); got != "" {
		t.Errorf("Text of empty value = %q, want empty", got)
	}
}

func TestAllowsNames(t *testing.T) {
	names := []string{"heading", "subheading", "bullets", "numbers", "bold",
		"italic", "link"}
	for _, name := range names {
		if !(Field{}).Allows(name) {
			t.Errorf("full editor refuses %q", name)
		}
	}
	field := Field{Off: Heading | Link}
	for _, name := range names {
		want := name != "heading" && name != "link"
		if got := field.Allows(name); got != want {
			t.Errorf("Off heading|link: Allows(%q) = %v, want %v", name, got,
				want)
		}
	}
	// A title has no lines to change the kind of, so offering a heading
	// button there would offer something lower then throws away.
	single := Field{Single: true}
	for _, name := range names {
		want := name == "bold" || name == "italic" || name == "link"
		if got := single.Allows(name); got != want {
			t.Errorf("single: Allows(%q) = %v, want %v", name, got, want)
		}
	}
	for _, name := range []string{"", "underline", "Heading", "h2"} {
		if (Field{}).Allows(name) {
			t.Errorf("Allows(%q) = true for a name that is not a feature", name)
		}
	}
}

func TestFieldFormatName(t *testing.T) {
	if got := (Field{}).FormatName(); got != "html" {
		t.Errorf("zero Field FormatName = %q, want html", got)
	}
	if got := (Field{Format: Markdown}).FormatName(); got != "markdown" {
		t.Errorf("Markdown FormatName = %q, want markdown", got)
	}
}

// OffNames is what the page tells the script this field refuses, so it
// has to agree with Allows for every feature, in toolbar order.
func TestOffNames(t *testing.T) {
	for _, testCase := range []struct {
		f    Field
		want string
	}{
		{Field{}, ""},
		{Field{Off: Heading | Numbers}, "heading numbers"},
		{Field{Off: Link | Bold | Italic}, "bold italic link"},
		{Field{Off: Heading | Subheading | Bullets | Numbers | Bold |
			Italic | Link},
			"heading subheading bullets numbers bold italic link"},
		// A title refuses the line features whether or not Off says so,
		// the same as Allows: the script must not be told otherwise.
		{Field{Single: true}, "heading subheading bullets numbers"},
		{Field{Single: true, Off: Bold},
			"heading subheading bullets numbers bold"},
	} {
		if got := testCase.f.OffNames(); got != testCase.want {
			t.Errorf("%+v OffNames = %q, want %q", testCase.f, got,
				testCase.want)
		}
		// The two must never disagree.
		for _, name := range []string{"heading", "subheading", "bullets",
			"numbers", "bold", "italic", "link"} {
			listed := strings.Contains(" "+testCase.f.OffNames()+" ",
				" "+name+" ")
			if listed == testCase.f.Allows(name) {
				t.Errorf("%+v: %q listed in OffNames = %v but Allows = %v",
					testCase.f, name, listed, testCase.f.Allows(name))
			}
		}
	}
}
