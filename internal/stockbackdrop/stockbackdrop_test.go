package stockbackdrop

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// Only what the sign-in page draws counts, and nothing in the tree can
// turn the warning into a failure or a wait.
func TestTheBackdropWarningReadsTheSigninPage(t *testing.T) {
	const shipped = `{{block "backdrop" .}}{{stageArt "x"}}{{end}}`
	const picture = `{{define "backdrop"}}<svg></svg>{{end}}`
	const form = `{{define "content"}}the form{{end}}`
	for _, example := range []struct {
		name          string
		stage, signin string
		other         string // another page in the folder
		warns         bool
	}{
		{"an edited block", `{{block "backdrop" .}}<img alt="">{{end}}`,
			form, "", false},
		{"the stock block commented out",
			"{{/* " + shipped + " */}}<svg></svg>", form, "", false},
		{"a comment inside the stock block", `{{block "backdrop" .}}` +
			`{{/* ours */}}{{stageArt "x"}}{{end}}`, form, "", true},
		{"no sign-in page", shipped, "", form, false},
		{"a picture on another page", shipped, form, picture, true},
		{"another page that does not parse", shipped, form, "{{if}}", true},
	} {
		t.Run(example.name, func(t *testing.T) {
			folder := filepath.Join(t.TempDir(), "screens[1]")
			for name, body := range map[string]string{
				"stage.html": example.stage, "signin.html": example.signin,
				"index.html": example.other,
			} {
				if body != "" {
					mustWrite(t, filepath.Join(folder, name), body)
				}
			}
			var out strings.Builder
			Warn(filepath.Dir(folder), &out)
			if warned := out.Len() > 0; warned != example.warns {
				t.Errorf("warned %v, want %v: %q", warned, example.warns,
					out.String())
			}
		})
	}
}

// Opening a named pipe waits for a writer that never comes.
func TestTheBackdropWarningDoesNotOpenAPipe(t *testing.T) {
	directory := t.TempDir()
	mustWrite(t, filepath.Join(directory, "signin.html"), "")
	pipe := filepath.Join(directory, "stage.html")
	if err := exec.Command("mkfifo", pipe).Run(); err != nil {
		t.Skip("no mkfifo here: ", err)
	}
	done := make(chan struct{})
	go func() {
		Warn(directory, io.Discard)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting on the pipe")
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
