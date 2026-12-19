package basepathtest_test

import (
	"reflect"
	"testing"

	"amadan.net/rastrillo/rastrillo/basepath/basepathtest"
)

func TestLeaks(t *testing.T) {
	body := []byte(`<a href="/acme">a</a><a href="/acme/x">b</a><a href="/acme?q">c</a><a href="#main">d</a>
<link href="/static/t.css"><form action="/_theme"></form><img src='/logo.png'>
<a href="https://example.com/">e</a><a href="//cdn.example/x">f</a><div data-poll="/jobs/1/fragment"></div>
<button formaction="/acme/x/delete"></button><a href="/acmex">g</a>`)
	want := []string{`href="/static/t.css"`, `action="/_theme"`, `src='/logo.png'`, `data-poll="/jobs/1/fragment"`, `href="/acmex"`}
	if got := basepathtest.Leaks(body, "/acme"); !reflect.DeepEqual(got, want) {
		t.Errorf("Leaks(body, /acme) =\n\t%q\nwant\n\t%q", got, want)
	}
	if got := basepathtest.Leaks(body, ""); got != nil {
		t.Errorf("Leaks(body, \"\") = %q, want nil", got)
	}
}

// A link preview's address is in content=, which is a URL only on the
// og: tags that carry one.
func TestLeaksReadsPreviewMetas(t *testing.T) {
	body := []byte(`<meta property="og:url" content="/orders">
<meta content='/static/og.png' property='og:image'>
<meta property="og:image" content="/acme/static/og.png">
<meta property="og:url" content="https://hub.example/acme/orders">
<meta property="og:title" content="/orders">
<meta property="og:image:alt" content="/static">
<meta name="description" content="/orders"><a href="/x">x</a>`)
	want := []string{`content="/orders"`, `content='/static/og.png'`,
		`href="/x"`}
	got := basepathtest.Leaks(body, "/acme")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Leaks(body, /acme) =\n\t%q\nwant\n\t%q", got, want)
	}
}

// data-property and data-content are not property and content, and a
// quoted > does not end the tag.
func TestLeaksReadsWholeAttributeNames(t *testing.T) {
	body := []byte(`<meta data-content="x" property="og:url" content="/a">
<meta property="og:image" data-note="a > b" content="/b.png">
<meta data-property="og:url" property="og:title" content="/c">
<meta property=og:url content=/d>
<meta name="x" content="property='og:url' content='/e'">`)
	want := []string{`content="/a"`, `content="/b.png"`, `content=/d`}
	got := basepathtest.Leaks(body, "/acme")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Leaks(body, /acme) =\n\t%q\nwant\n\t%q", got, want)
	}
}
