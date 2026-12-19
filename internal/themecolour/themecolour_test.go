package themecolour_test

import (
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/themecolour"
	"amadan.net/rastrillo/rastrillo/ui"
)

func TestParseReadsTheShippedThemes(t *testing.T) {
	for _, name := range []string{"day", "signal", "plain"} {
		css, ok := ui.ThemeCSS(name)
		if !ok {
			t.Fatalf("no theme %q", name)
		}
		got, ok := themecolour.Parse(css)
		if !ok {
			t.Errorf("%s: Parse refused the shipped theme", name)
			continue
		}
		if name == "day" {
			want := themecolour.Theme{
				Accent:     themecolour.Pair{Light: "#1f56d6", Dark: "#7aa2ff"},
				Background: themecolour.Pair{Light: "#fbfbfc", Dark: "#0c0d0f"},
			}
			if got != want {
				t.Errorf("day = %+v, want %+v", got, want)
			}
		}
	}
}

func TestParseReadsShortHexInAnyCase(t *testing.T) {
	css := []byte(":root { --rst-accent: light-dark(#ABC, #123456);\n" +
		"--rst-bg: light-dark( #fff ,#000 ); }")
	got, ok := themecolour.Parse(css)
	if !ok {
		t.Fatal("Parse refused short hex")
	}
	accent := themecolour.Pair{Light: "#aabbcc", Dark: "#123456"}
	bg := themecolour.Pair{Light: "#ffffff", Dark: "#000000"}
	if got.Accent != accent || got.Background != bg {
		t.Errorf("got %+v", got)
	}
}

func TestParseRefusesWhatItCannotRead(t *testing.T) {
	bg := "--rst-bg: light-dark(#ffffff, #000000);"
	dull := "--rst-accent: light-dark(#111111, #222222);"
	for name, css := range map[string]string{
		"var": ":root{--rst-accent: var(--x);" + bg + "}",
		"oklch": ":root{--rst-accent: " +
			"light-dark(oklch(60% .1 20), #000000);" + bg + "}",
		"keyword":  ":root{--rst-accent: red;" + bg + "}",
		"bare hex": ":root{--rst-accent: #123456;" + bg + "}",
		"no bg":    ":root{" + dull + "}",
		"empty":    "",
		"later var override": ":root{" + dull +
			"--rst-accent: var(--x);" + bg + "}",
	} {
		if _, ok := themecolour.Parse([]byte(css)); ok {
			t.Errorf("%s: Parse accepted %q", name, css)
		}
	}
}

func TestParseReadsPastCSSTextThatLooksLikeStructure(t *testing.T) {
	const want = "#1f56d6"
	const ok = `--rst-accent:light-dark(#1f56d6,#000000);` +
		`--rst-bg:light-dark(#ffffff,#000000);`
	for name, css := range map[string]string{
		"false selector in a string": `body::before{content:":root {"}` +
			`:root{--rst-accent:light-dark(#1f56d6,#000000);` +
			`--rst-bg:light-dark(#ffffff,#000000)}`,
		"false selector in a comment": `/* :root { */` +
			`:root{--rst-accent:light-dark(#1f56d6,#000000);` +
			`--rst-bg:light-dark(#ffffff,#000000)}`,
		"quoted brace and semicolon": `:root{--x:"}; --rst-accent: red";` +
			`--rst-accent:light-dark(#1f56d6,#000000);` +
			`--rst-bg:light-dark(#ffffff,#000000)}`,
		"nested block after root colours": `:root{` + ok +
			`& .child{color:red;--rst-accent:var(--x);}}`,
		"layered root":              `@layer theme{:root{` + ok + `}}`,
		"media root":                `@media screen{:root{` + ok + `}}`,
		"escaped brace before root": `.icon\{ {}:root{` + ok + `}`,
		"later override": `:root{--rst-accent:light-dark(#111111,#222222);` +
			`--rst-accent:light-dark(#1f56d6,#000000);` +
			`--rst-bg:light-dark(#ffffff,#000000)}`,
	} {
		got, ok := themecolour.Parse([]byte(css))
		if !ok || got.Accent.Light != want {
			t.Errorf("%s: got %+v, %v; want accent light %s",
				name, got, ok, want)
		}
	}
}
