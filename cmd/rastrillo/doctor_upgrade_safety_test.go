package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// lineOf is the 1-based number of the line holding text.
func lineOf(t *testing.T, src, text string) string {
	t.Helper()
	at := strings.Index(src, text)
	if at < 0 {
		t.Fatalf("no %q", text)
	}
	return ":" + strconv.Itoa(strings.Count(src[:at], "\n")+1) + ": "
}

// A layout from before v0.51 whose theme link is the app's own gets no
// component line, so the advice says to add it, and to keep the shell
// link until it is there.
func TestPartlyRecognisedLayoutAdvisesTheComponentLine(t *testing.T) {
	dir, static := fiesta1App(t)
	layout := strings.Replace(fiesta1(t, "topbar-0.50.html"),
		`rel="stylesheet" href="{{path $ (asset "static/theme.css")}}"`,
		`rel="stylesheet" media="screen" `+
			`href="{{path $ (asset "static/theme.css")}}"`, 1)
	mustWrite(t, layoutPath(dir), layout)
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	advice := printed(report, false)
	where := "internal/demoapp/templates/layout.html"
	for _, line := range []string{
		where + ": " + doctorComponentLineLeft,
		where + lineOf(t, layout, scaffoldShellLink) + doctorShellLineFirst,
	} {
		if !strings.Contains(advice, line) {
			t.Errorf("the report does not say %q:\n%s", line, advice)
		}
	}
	if strings.Contains(advice, doctorShellLineLeft) {
		t.Errorf("the report says to delete the shell link now:\n%s", advice)
	}
	fixed(t, dir, false)
	holds(t, filepath.Dir(layoutPath(dir)), "layout.html", []byte(layout))
	holds(t, static, "shell.css", []byte(fiesta1(t, "shell.css")))
}

// A template doctor cannot read may link a retired file, so -fix keeps
// both and names what it could not read.
func TestUnreadableTemplateKeepsTheRetiredFiles(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	for name, unreadable := range map[string]string{
		"a template": "print.html", "a directory": "mail",
	} {
		dir, static := fiesta1App(t)
		templates := filepath.Dir(layoutPath(dir))
		path := filepath.Join(templates, unreadable)
		if unreadable == "mail" {
			mustWrite(t, filepath.Join(path, "welcome.html"), "<p>Hi</p>\n")
		} else {
			mustWrite(t, path, "<p>Print</p>\n")
		}
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(path, 0o755) })
		report, err := diagnose(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		line := "internal/demoapp/templates/" + unreadable +
			": rastrillo doctor could not read this ("
		if advice := printed(report, false); !strings.Contains(advice, line) {
			t.Errorf("%s: the report does not say %q:\n%s", name, line, advice)
		}
		fixed(t, dir, false)
		tokens, _ := os.ReadFile("testdata/retired/tokens-1.10.0.css")
		holds(t, static, "tokens.css", tokens)
		holds(t, static, "shell.css", []byte(fiesta1(t, "shell.css")))
	}
}

// Deleting a retired file's backup is the removal itself, so a backup
// -fix cannot delete is named, and the next doctor run names it too.
// A staged file left by a failed upgrade is named the same way.
func TestFixNamesWhatItCouldNotDelete(t *testing.T) {
	dir, static := fiesta1App(t)
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	report.remove = func(path string) error {
		if strings.HasPrefix(filepath.Base(path), ".tokens.css.old-") {
			return os.ErrPermission
		}
		return os.Remove(path)
	}
	var output bytes.Buffer
	if err := report.applyFix(&output, false); err != nil {
		t.Fatal(err)
	}
	backup := "internal/demoapp/static/.tokens.css.old-"
	if !strings.Contains(output.String(), "  left behind "+backup) {
		t.Errorf("--fix does not name the backup it left:\n%s", output.String())
	}
	holds(t, static, "tokens.css", nil)
	again, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if advice := printed(again, false); !strings.Contains(advice, backup) ||
		!strings.Contains(advice, doctorLeftover) {
		t.Errorf("doctor does not name the leftover:\n%s", advice)
	}

	dir, _ = fiesta1App(t)
	if report, err = diagnose(dir, ""); err != nil {
		t.Fatal(err)
	}
	report.rename = failing(func(from, to string) bool {
		return intoPlace(from, to, "layout.html")
	})
	report.remove = func(path string) error {
		if strings.HasPrefix(filepath.Base(path), ".layout.html.new-") {
			return os.ErrPermission
		}
		return os.Remove(path)
	}
	output.Reset()
	if err := report.applyFix(&output, false); err == nil {
		t.Fatal("--fix reported no failure")
	}
	staged := "  left behind internal/demoapp/templates/.layout.html.new-"
	if !strings.Contains(output.String(), staged) {
		t.Errorf("--fix does not name the staged file:\n%s", output.String())
	}
}

// When a retired file's backup cannot be moved back, the error names
// the backup, so its bytes are not lost.
func TestFixNamesTheBackupOfARemovalItCannotRestore(t *testing.T) {
	dir, static := fiesta1App(t)
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	report.rename = failing(func(from, to string) bool {
		restoring := strings.HasPrefix(filepath.Base(from), ".tokens.css.old-")
		return intoPlace(from, to, "layout.html") ||
			restoring && filepath.Base(to) == "tokens.css"
	})
	err = report.applyFix(&bytes.Buffer{}, false)
	backup := filepath.Join("internal", "demoapp", "static",
		".tokens.css.old-")
	if err == nil || !strings.Contains(err.Error(), "tokens.css") ||
		!strings.Contains(err.Error(), "the originals are at "+backup) {
		t.Fatalf("the error does not name the backup: %v", err)
	}
	kept, _ := filepath.Glob(filepath.Join(dir, backup+"*"))
	tokens, _ := os.ReadFile("testdata/retired/tokens-1.10.0.css")
	if len(kept) != 1 {
		t.Fatalf("backups: %v", kept)
	}
	holds(t, filepath.Dir(kept[0]), filepath.Base(kept[0]), tokens)
	holds(t, static, "tokens.css", nil)
}
