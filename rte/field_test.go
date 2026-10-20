package rte

import "testing"

func TestTextJoinsLines(t *testing.T) {
	stored := `<h2>T</h2><p>a <strong>b</strong> &amp; <a href="https://example.com">c</a></p>` +
		`<ul><li>d</li><li>e</li></ul><p></p><p>f</p>`
	if got, want := (Field{}).Text(stored), "T\na b & c\nd\ne\n\nf"; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
	if got, want := (Field{Single: true}).Text(`<p>a</p><p>b</p>`), "a b"; got != want {
		t.Errorf("single Text = %q, want %q", got, want)
	}
	// Text is for previews and search, so it must not carry markup a
	// hostile value smuggled in.
	if got, want := (Field{}).Text(`<p>a<script>alert(1)</script></p>`), "a"; got != want {
		t.Errorf("Text of hostile value = %q, want %q", got, want)
	}
	if got := (Field{}).Text(""); got != "" {
		t.Errorf("Text of empty value = %q, want empty", got)
	}
}

func TestAllowsNames(t *testing.T) {
	names := []string{"heading", "subheading", "bullets", "numbers", "bold", "italic", "link"}
	for _, n := range names {
		if !(Field{}).Allows(n) {
			t.Errorf("full editor refuses %q", n)
		}
	}
	f := Field{Off: Heading | Link}
	for _, n := range names {
		want := n != "heading" && n != "link"
		if got := f.Allows(n); got != want {
			t.Errorf("Off heading|link: Allows(%q) = %v, want %v", n, got, want)
		}
	}
	// A title has no lines to change the kind of, so offering a heading
	// button there would offer something lower then throws away.
	single := Field{Single: true}
	for _, n := range names {
		want := n == "bold" || n == "italic" || n == "link"
		if got := single.Allows(n); got != want {
			t.Errorf("single: Allows(%q) = %v, want %v", n, got, want)
		}
	}
	for _, n := range []string{"", "underline", "Heading", "h2"} {
		if (Field{}).Allows(n) {
			t.Errorf("Allows(%q) = true for a name that is not a feature", n)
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
