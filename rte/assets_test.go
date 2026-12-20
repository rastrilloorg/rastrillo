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
	assets := Assets()
	if err := fstest.TestFS(assets, "rte.css", "rte-field.js", "rte-editor.js",
		"prosemirror/prosemirror.js"); err != nil {
		t.Fatal(err)
	}

	// Every file of Files() is there, with the same bytes.
	err := fs.WalkDir(Files(), ".", func(path string, entry fs.DirEntry,
		err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		want, _ := fs.ReadFile(Files(), path)
		got, err := fs.ReadFile(assets, path)
		if err != nil {
			t.Errorf("Assets is missing %s: %v", path, err)
		} else if !bytes.Equal(got, want) {
			t.Errorf("Assets serves %s with different bytes", path)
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
	for _, name := range []string{"prosemirror.css", "editor.css",
		"popover.css", "rastrillo.css"} {
		body, err := fs.ReadFile(Styles(), name)
		if err != nil {
			t.Fatal(err)
		}
		want.Write(body)
		if !bytes.HasSuffix(body, []byte("\n")) {
			want.WriteByte('\n')
		}
	}
	got, err := fs.ReadFile(assets, "rte.css")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Errorf("rte.css is not the four stylesheets joined in order (%d "+
			"bytes, want %d)", len(got), want.Len())
	}
	entries, err := fs.ReadDir(Styles(), ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Errorf("styles/ holds %d files; rte.css joins 4, so a new one "+
			"must be added to cssOrder", len(entries))
	}

	// The server's range requests seek.
	file, err := assets.Open("rte.css")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	seeker, ok := file.(io.ReadSeeker)
	if !ok {
		t.Fatal("rte.css does not seek")
	}
	if _, err := seeker.Seek(-4, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	tail, _ := io.ReadAll(seeker)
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
