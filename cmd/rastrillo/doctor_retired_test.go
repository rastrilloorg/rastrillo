package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func staticWithRetiredTokens(t *testing.T, edit func([]byte) []byte) string {
	t.Helper()
	css, err := os.ReadFile("testdata/retired/tokens-1.10.0.css")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	err = os.WriteFile(filepath.Join(dir, "tokens.css"), edit(css), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRetiredCopyIsRecognised(t *testing.T) {
	dir := staticWithRetiredTokens(t, func(css []byte) []byte { return css })
	got := findRetired(dir, nil)
	if len(got) != 1 || got[0].name != "tokens.css" ||
		got[0].state != retiredUnchanged {
		t.Fatalf("findRetired = %+v, want tokens.css unchanged", got)
	}
}

func TestEditedRetiredCopyStays(t *testing.T) {
	dir := staticWithRetiredTokens(t, func(css []byte) []byte {
		return append(css, '\n')
	})
	if got := findRetired(dir, nil); len(got) != 1 ||
		got[0].state != retiredChanged {
		t.Fatalf("edited copy = %+v, want changed", got)
	}
	mine := map[string]bool{"tokens.css": true}
	if got := findRetired(dir, mine); len(got) != 1 ||
		got[0].state != retiredMine {
		t.Fatalf("recorded copy = %+v, want mine", got)
	}
}

func TestRecordedRetiredCopyIsMineEvenUnedited(t *testing.T) {
	dir := staticWithRetiredTokens(t, func(css []byte) []byte { return css })
	got := findRetired(dir, map[string]bool{"tokens.css": true})
	if len(got) != 1 || got[0].state != retiredMine {
		t.Fatalf("findRetired = %+v, want mine", got)
	}
}

func TestNoRetiredFiles(t *testing.T) {
	if got := findRetired(t.TempDir(), nil); len(got) != 0 {
		t.Fatalf("findRetired = %+v, want none", got)
	}
}

func TestDoctorReportsRetiredCopies(t *testing.T) {
	dir := staticWithRetiredTokens(t, func(css []byte) []byte { return css })
	findings := &report{upgrade: upgrade{retired: findRetired(dir, nil)}}
	var out strings.Builder
	findings.endFileList(&out)
	want := "  retired  Fiesta 2 no longer uses static/tokens.css. " +
		"It is unchanged, so rastrillo doctor -fix removes it.\n\n"
	if out.String() != want {
		t.Fatalf("printed %q, want %q", out.String(), want)
	}
}

func TestUnreadableRetiredCopyStays(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	dir := staticWithRetiredTokens(t, func(css []byte) []byte { return css })
	path := filepath.Join(dir, "tokens.css")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	got := findRetired(dir, nil)
	if len(got) != 1 || got[0].state != retiredUnreadable ||
		got[0].err == nil {
		t.Fatalf("findRetired = %+v, want tokens.css unreadable", got)
	}
	var out strings.Builder
	(&report{upgrade: upgrade{retired: got}}).endFileList(&out)
	if !strings.Contains(out.String(), "could not read it (open ") {
		t.Fatalf("printed %q, want a line naming the error", out.String())
	}
}
