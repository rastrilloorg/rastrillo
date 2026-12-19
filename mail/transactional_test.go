package mail

import (
	"strings"
	"testing"
)

// fiestaBlue is the layout's own button colour, kept when an accent is
// not one white words can be read on.
const fiestaBlue = "#2257df"

// signinContent is a sign-in link laid out as auth lays it out.
var signinContent = Content{
	Heading: "Your sign-in link",
	Before:  []string{"Open this link to sign in:"},
	Button:  "Sign in",
	Link:    "https://app.example/auth/verify?token=abc",
	After:   []string{"It works once and expires in 15 minutes."},
}

func TestTransactionalLaysOutTheWordsAroundTheButton(t *testing.T) {
	html, err := Transactional(Brand{
		Name: "Acme", Footer: "You asked to sign in to Acme.",
	}, signinContent)
	if err != nil {
		t.Fatalf("Transactional: %v", err)
	}
	order := []string{
		`<html lang="en" dir="ltr">`,
		"<title>Your sign-in link</title>",
		">Acme</p>",
		">Your sign-in link</h1>",
		">Open this link to sign in:</p>",
		`<a href="https://app.example/auth/verify?token=abc"`,
		">Sign in</a>",
		">https://app.example/auth/verify?token=abc</a>",
		">It works once and expires in 15 minutes.</p>",
		">You asked to sign in to Acme.</p>",
	}
	rest := html
	for _, want := range order {
		index := strings.Index(rest, want)
		if index < 0 {
			t.Fatalf("missing %q, or out of order, in:\n%s", want, html)
		}
		rest = rest[index+len(want):]
	}
	if !strings.Contains(html, "background-color:"+fiestaBlue) {
		t.Errorf("the button is not the layout's blue:\n%s", html)
	}
}

// Every word comes from a caller, often from a person: a name typed in
// a form, a heading built from a title. None of it may become markup.
func TestTransactionalEscapesCallerContent(t *testing.T) {
	html, err := Transactional(Brand{
		Name:   `Acme <img src=x onerror=alert(1)>`,
		Footer: "<b>footer</b>",
	}, Content{
		Heading: "<script>alert(1)</script>",
		Before:  []string{`Tom & "Jerry" <i>`},
		After:   []string{"</p><p>after"},
	})
	if err != nil {
		t.Fatalf("Transactional: %v", err)
	}
	for _, markup := range []string{
		"<script>", "<img src=x", "<b>", "<i>", "</p><p>after",
	} {
		if strings.Contains(html, markup) {
			t.Errorf("caller markup %q reached the HTML:\n%s", markup, html)
		}
	}
	for _, escaped := range []string{
		"&lt;script&gt;", "&lt;img src=x", "&lt;b&gt;footer&lt;/b&gt;",
		"Tom &amp; &#34;Jerry&#34; &lt;i&gt;",
	} {
		if !strings.Contains(html, escaped) {
			t.Errorf("missing the escaped %q in:\n%s", escaped, html)
		}
	}
}

// html/template writes a link whose scheme is not http, https or mailto
// as #ZgotmplZ, a link to nowhere, as Fiesta's layout documents.
func TestTransactionalNeutralisesAScriptLink(t *testing.T) {
	content := signinContent
	content.Link = "javascript:alert(1)"
	html, err := Transactional(Brand{}, content)
	if err != nil {
		t.Fatalf("Transactional: %v", err)
	}
	if strings.Contains(html, `href="javascript:`) ||
		!strings.Contains(html, `href="#ZgotmplZ"`) {
		t.Errorf("a javascript: link was not neutralised:\n%s", html)
	}
}

// An accent is used only when white words on it are readable, at 4.5:1;
// anything else, a valid colour or not, leaves Fiesta's blue.
func TestTransactionalKeepsTheBlueForAnAccentItCannotUse(t *testing.T) {
	for _, accent := range []string{
		"#ffff00", "#fff", "#7fbfff", "red", "#12345g", "#0a7d4f;x",
		"0a7d4f", "#0a7d4f00",
	} {
		html, err := Transactional(Brand{Accent: accent}, signinContent)
		if err != nil {
			t.Fatalf("Transactional(%q): %v", accent, err)
		}
		if !strings.Contains(html, "background-color:"+fiestaBlue) {
			t.Errorf("accent %q replaced the blue", accent)
		}
	}
	html, err := Transactional(Brand{Accent: "#0a7d4f"}, signinContent)
	if err != nil {
		t.Fatalf("Transactional: %v", err)
	}
	if !strings.Contains(html, "background-color:#0a7d4f") ||
		strings.Contains(html, fiestaBlue) {
		t.Errorf("a readable accent was not used:\n%s", html)
	}
}

// Fiesta draws a logo only with a name for its alt text, and asks for an
// absolute https address; anything else would be a logo that silently
// never shows, or one a reader's client fetches in the clear.
func TestTransactionalRefusesALogoItCannotDraw(t *testing.T) {
	for _, brand := range []Brand{
		{Name: "Acme", LogoURL: "http://app.example/logo.png"},
		{Name: "Acme", LogoURL: "/logo.png"},
		{Name: "Acme", LogoURL: "javascript:alert(1)"},
		{Name: "Acme", LogoURL: "https://"},
		{LogoURL: "https://app.example/logo.png"},
	} {
		if _, err := Transactional(brand, signinContent); err == nil ||
			!strings.Contains(err.Error(), "LogoURL") {
			t.Errorf("Transactional(%+v): %v, want a refusal naming LogoURL",
				brand, err)
		}
	}
	html, err := Transactional(Brand{
		Name: "Acme", LogoURL: "https://app.example/logo.png",
	}, signinContent)
	if err != nil {
		t.Fatalf("Transactional: %v", err)
	}
	if !strings.Contains(html,
		`<img src="https://app.example/logo.png" alt="Acme" height="32"`) {
		t.Errorf("the logo is not drawn with its name:\n%s", html)
	}
}

func TestTransactionalNeedsAHeading(t *testing.T) {
	content := signinContent
	content.Heading = " "
	if _, err := Transactional(Brand{}, content); err == nil ||
		!strings.Contains(err.Error(), "Heading") {
		t.Fatalf("err = %v, want a refusal naming Heading", err)
	}
}

func TestTransactionalCarriesTheLanguage(t *testing.T) {
	content := signinContent
	content.Lang, content.Dir = "ar", "rtl"
	html, err := Transactional(Brand{}, content)
	if err != nil {
		t.Fatalf("Transactional: %v", err)
	}
	if !strings.Contains(html, `<html lang="ar" dir="rtl">`) {
		t.Errorf("the language is not on <html>:\n%s", html)
	}
}
