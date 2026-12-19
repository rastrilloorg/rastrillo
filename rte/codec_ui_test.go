//go:build browser

package rte

import (
	"encoding/json"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestHTMLCodecParityUI holds the browser's HTML codec (static/rte-html.js) to
// the fixtures the Go codec is held to, byte for byte. The editor writes the
// codec's output into the field on every change, so where the two disagree
// the person sees one document and the server stores another.
//
// It runs in Chrome, not Node, because both codecs lean on an HTML5 tree
// builder (the browser's DOMParser, x/net/html) and only a browser has the
// one the editor will use. One Chrome serves every part: the fixtures,
// linkOK against Go's linkOK, and what a paste becomes.
//
// html.json holds no input nested past x/net/html's 512-element limit: the
// Go reader's token path for those is Go-only (the browser has no such
// limit), and html_test.go tests it on its own.
func TestHTMLCodecParityUI(t *testing.T) {
	ctx := newRTEBrowser(t)
	ts := serveTestPage(t)

	page := &rtePage{t: t, ctx: ctx}
	var loadErr string
	if err := chromedp.Do(ctx,
		chromedp.Navigate(ts.URL+"/testdata/codec_page.html"),
		chromedp.WaitVisible(chromedp.CSS(`body[data-ready]`)),
	); err != nil {
		t.Fatalf("codec page did not load: %v", err)
	}
	page.eval(`window.__codecError || ""`, &loadErr)
	if loadErr != "" {
		t.Fatalf("codec page failed: %s", loadErr)
	}

	t.Run("fixtures", func(t *testing.T) {
		fixtures := loadFixtures(t, "testdata/codec/html.json")
		var results []struct {
			Name, Got, Again, Error string
		}
		(&rtePage{t: t, ctx: ctx}).eval(`window.__codecResults`, &results)
		if len(results) != len(fixtures) {
			t.Fatalf("the page ran %d fixtures, html.json has %d", len(results),
				len(fixtures))
		}
		for index, fx := range fixtures {
			result := results[index]
			t.Run(fx.Name, func(t *testing.T) {
				switch {
				case result.Name != fx.Name:
					t.Fatalf("result %d is for %q", index, result.Name)
				case result.Error != "":
					t.Fatalf("toDoc/toStored(%q) threw: %s", fx.In,
						result.Error)
				case result.Got != fx.Out:
					t.Errorf("JS toStored(toDoc(%q))\n got %q\nwant %q", fx.In,
						result.Got, fx.Out)
				case result.Again != result.Got:
					t.Errorf("JS round trip of its own output drifted\n "+
						"got %q\nwant %q", result.Again, result.Got)
				}
			})
		}
	})

	// atoms.json's HTML cases, run by the page in a field declaring the test
	// atoms (testdata/test-atom.js registers them; atom_test.go's testAtoms
	// is the Go half).
	t.Run("atoms", func(t *testing.T) {
		var fixtures []atomFixture
		for _, fx := range loadAtomFixtures(t) {
			if fx.Format == "html" {
				fixtures = append(fixtures, fx)
			}
		}
		var results []struct {
			Name, Got, Again, Error string
		}
		(&rtePage{t: t, ctx: ctx}).eval(`window.__atomResults`, &results)
		if len(results) != len(fixtures) || len(fixtures) == 0 {
			t.Fatalf("the page ran %d atom fixtures, atoms.json has %d "+
				"HTML ones", len(results), len(fixtures))
		}
		for index, fx := range fixtures {
			result := results[index]
			t.Run(fx.Name, func(t *testing.T) {
				switch {
				case result.Name != fx.Name:
					t.Fatalf("result %d is for %q", index, result.Name)
				case result.Error != "":
					t.Fatalf("toDoc/toStored(%q) threw: %s", fx.In,
						result.Error)
				case result.Got != fx.Out:
					t.Errorf("JS toStored(toDoc(%q))\n got %q\nwant %q", fx.In,
						result.Got, fx.Out)
				case result.Again != result.Got:
					t.Errorf("JS round trip of its own output drifted\n "+
						"got %q\nwant %q", result.Again, result.Got)
				}
			})
		}
	})

	t.Run("linkOK", func(t *testing.T) {
		// Compared with Go's linkOK rather than with fixed answers, so the
		// two cannot drift apart while each still passes its own list.
		hrefs := []string{
			"https://example.com", "http://example.com", "mailto:a@example.com",
			"HTTPS://example.com", "MaIlTo:a@example.com", "Http:x",
			" https://example.com", "   mailto:x", "https:", "mailto:",
			"javascript:alert(1)", " javascript:alert(1)",
			"JAVASCRIPT:alert(1)",
			"data:text/html,x", "vbscript:x", "ftp://example.com",
			"/relative", "//example.com", "#top", "", "https", ":", " :",
			// Control characters anywhere: C0, DEL and C1.
			"java\tscript:alert(1)", "\thttps://example.com",
			"https://exa\nmple.com",
			"https://example.com\r", "https://example.com\x7f",
			"https://example.com\u0085",
			"https://example.com\u009f", "\x00https://example.com",
			"https\x0c://example.com",
			// Only a space is trimmed; other whitespace and lookalikes are part
			// of the scheme and so refuse it.
			"\u00a0https://example.com", "\u2028https://example.com",
			"\u00adhttps://example.com",
			"\u3000https://example.com", "\ufeffhttps://example.com",
			// Lowercasing is ASCII only: U+0130 and U+212A fold to i and k
			// under Unicode rules.
			"MAİLTO:a@example.com", "mailto\u0130:x", "\u212Ahttps://x",
			"HTTPſ://x",
		}
		arg, err := json.Marshal(hrefs)
		if err != nil {
			t.Fatal(err)
		}
		var got []bool
		(&rtePage{t: t, ctx: ctx}).eval(string(arg)+
			`.map((h) => window.__linkOK(h))`, &got)
		for index, href := range hrefs {
			if want := linkOK(href); got[index] != want {
				t.Errorf("JS linkOK(%q) = %v, Go says %v", href, got[index],
					want)
			}
		}
	})

	t.Run("parts", func(t *testing.T) {
		mixed := []map[string]any{
			{"kind": "heading"}, {"text": "T", "bold": true}, {"text": "\n"},
			{"text": "a", "link": "javascript:alert(1)"}, {"text": " "},
			{"text": "b", "link": "https://example.com", "italic": true},
			{"text": "\n"},
			{"kind": "bullet"}, {"text": "c"},
		}
		for _, testCase := range []struct {
			name   string
			single bool
			off    []string
			parts  []map[string]any
			want   string
		}{
			{"kinds, marks and links; a refused link keeps its words", false,
				nil, mixed,
				"<h2><strong>T</strong></h2>\n<p>a <a href=\"https://" +
					"example.com\"><em>b</em></a></p>\n<ul>\n<li>c</li>\n" +
					"</ul>"},
			{"the field's off features are lowered", false, []string{"heading",
				"bullets", "bold", "link"}, mixed,
				"<p>T</p>\n<p>a <em>b</em></p>\n<p>c</p>"},
			{"single: lines join with a space, marks kept", true, nil,
				[]map[string]any{{"text": "a\nb", "bold": true}},
				"<strong>a</strong> <strong>b</strong>"},
			{"single: off marks lowered", true, []string{"bold"},
				[]map[string]any{{"text": "a\nb", "bold": true}},
				"a b"},
		} {
			t.Run(testCase.name, func(t *testing.T) {
				args, err := json.Marshal([]any{testCase.single,
					append([]string{}, testCase.off...), testCase.parts})
				if err != nil {
					t.Fatal(err)
				}
				var got string
				(&rtePage{t: t, ctx: ctx}).eval(`window.__parts(...`+
					string(args)+`)`, &got)
				if got != testCase.want {
					t.Errorf("paste stored\n got %q\nwant %q", got,
						testCase.want)
				}
			})
		}
	})
}
