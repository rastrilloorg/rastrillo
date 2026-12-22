package stockbackdrop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/ui"
)

// A new app is warned about its generated sign-in backdrop until a page
// defines one of its own; the same pattern from another word is not one.
func TestAStockSigninBackdropIsWarnedAbout(t *testing.T) {
	stage, ok := ui.Layout("stage")
	if !ok {
		t.Fatal("ui has no stage layout")
	}
	const shipped = `{{define "content"}}the form{{end}}`
	directory := t.TempDir()
	mustWrite(t, filepath.Join(directory, "templates", "stage.html"),
		string(stage))
	page := filepath.Join(directory, "templates", "signin.html")
	const picture = `{{define "backdrop"}}<svg></svg>{{end}}`
	for _, example := range []struct {
		name, added string
		warns       bool
	}{
		{"as scaffolded", "", true},
		{"the pattern again", `{{define "backdrop"}}{{stageArt "x"}}{{end}}`,
			true},
		{"a picture in a comment", "{{/* " + `{{define "backdrop"}}` +
			"<svg></svg> */}}", true},
		{"nothing, which leaves the block as it was",
			`{{define "backdrop"}} {{/* later */}} {{end}}`, true},
		{"the pattern from a quoted word",
			`{{define "backdrop"}}{{stageArt "Joe\"s"}}{{end}}`, true},
		{"the pattern from a raw string",
			"{{define \"backdrop\"}}{{stageArt `x`}}{{end}}", true},
		{"a picture", picture, false},
		{"a picture and the pattern",
			`{{define "backdrop"}}{{stageArt "x"}}<svg></svg>{{end}}`, false},
	} {
		t.Run(example.name, func(t *testing.T) {
			mustWrite(t, page, shipped+example.added)
			var out strings.Builder
			Warn(directory, &out)
			named := strings.Contains(out.String(),
				"templates/stage.html")
			if named != example.warns {
				t.Errorf("warned %v, want %v: %q", named, example.warns,
					out.String())
			}
		})
	}
}

// An app that edited the block in stage.html itself, and one with no
// sign-in, hear nothing.
func TestAnEditedBackdropAndNoSigninAreNotWarnedAbout(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "templates", "stage.html"),
		`{{block "backdrop" .}}<img src="/static/pier.webp" alt="">{{end}}`)
	mustWrite(t, filepath.Join(dir, "templates", "layout.html"),
		`{{block "backdrop" .}}{{stageArt "x"}}{{end}}`)
	var out strings.Builder
	Warn(dir, &out)
	if out.Len() > 0 {
		t.Errorf("warned: %q", out.String())
	}
}

// Only what the template draws counts, wherever the app keeps it, and
// nothing in the tree can turn the warning into a failure.
func TestTheBackdropWarningReadsTheTemplateNotItsText(t *testing.T) {
	const shipped = `{{block "backdrop" .}}{{stageArt "x"}}{{end}}`
	const picture = `{{define "backdrop"}}<svg></svg>{{end}}`
	for _, example := range []struct {
		name  string
		files map[string]string
		warns bool
	}{
		{"the stock block commented out", map[string]string{
			"templates/stage.html": "{{/* " + shipped + " */}}<svg></svg>",
		}, false},
		{"a comment inside the stock block", map[string]string{
			"templates/stage.html": `{{block "backdrop" .}}` +
				`{{/* ours */}}{{stageArt "x"}}{{end}}`,
		}, true},
		{"a folder with a glob in its name", map[string]string{
			"screens[1]/stage.html":  shipped,
			"screens[1]/signin.html": picture,
		}, false},
		{"a folder with half a glob in its name", map[string]string{
			"screens[/stage.html": shipped,
		}, true},
		{"a folder called .html", map[string]string{
			"templates/stage.html":          shipped,
			"templates/archive.html/old.md": "",
		}, true},
		{"a page that does not parse", map[string]string{
			"templates/stage.html": shipped,
			"templates/odd.html":   "{{if}}",
		}, true},
	} {
		t.Run(example.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, body := range example.files {
				mustWrite(t, filepath.Join(dir, name), body)
			}
			var out strings.Builder
			Warn(dir, &out)
			if warned := out.Len() > 0; warned != example.warns {
				t.Errorf("warned %v, want %v: %q", warned, example.warns,
					out.String())
			}
		})
	}
}

func mustWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
