package rte

import (
	"bytes"
	"io"
	"io/fs"
	"testing"
	"testing/fstest"
)

// TestAssetsServesFilesAndOneStylesheet: Assets is Files() with rte.css laid
// over it, and behaves as a file system everywhere an app or http.FileServer
// will use it: open, stat, read, seek, list.
func TestAssetsServesFilesAndOneStylesheet(t *testing.T) {
	a := Assets()
	if err := fstest.TestFS(a, "rte.css", "rte-field.js", "rte-editor.js", "prosemirror/prosemirror.js"); err != nil {
		t.Fatal(err)
	}

	// Every file of Files() is there, with the same bytes.
	err := fs.WalkDir(Files(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		want, _ := fs.ReadFile(Files(), p)
		got, err := fs.ReadFile(a, p)
		if err != nil {
			t.Errorf("Assets is missing %s: %v", p, err)
		} else if !bytes.Equal(got, want) {
			t.Errorf("Assets serves %s with different bytes", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// rte.css is the stylesheets in the order that works, and nothing else:
	// ProseMirror's rules, the editor, the popovers, then the mapping onto
	// Rastrillo's tokens, which has to follow the rules that read it.
	var want bytes.Buffer
	for _, name := range []string{"prosemirror.css", "editor.css", "popover.css", "rastrillo.css"} {
		b, err := fs.ReadFile(Styles(), name)
		if err != nil {
			t.Fatal(err)
		}
		want.Write(b)
		if !bytes.HasSuffix(b, []byte("\n")) {
			want.WriteByte('\n')
		}
	}
	got, err := fs.ReadFile(a, "rte.css")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Errorf("rte.css is not the four stylesheets joined in order (%d bytes, want %d)", len(got), want.Len())
	}
	entries, err := fs.ReadDir(Styles(), ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Errorf("styles/ holds %d files; rte.css joins 4, so a new one must be added to cssOrder", len(entries))
	}

	// The server's range requests seek.
	f, err := a.Open("rte.css")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s, ok := f.(io.ReadSeeker)
	if !ok {
		t.Fatal("rte.css does not seek")
	}
	if _, err := s.Seek(-4, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	tail, _ := io.ReadAll(s)
	if !bytes.Equal(tail, got[len(got)-4:]) {
		t.Errorf("after a seek rte.css reads %q", tail)
	}

	// Built once: two calls share the bytes. Two variables, not one
	// expression twice, which staticcheck reads as comparing a thing with
	// itself (SA4000).
	first, second := builtCSS(), builtCSS()
	if &first[0] != &second[0] {
		t.Error("rte.css is rebuilt on every call")
	}
}
