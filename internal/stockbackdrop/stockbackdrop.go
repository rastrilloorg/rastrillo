// Package stockbackdrop finds sign-in pages that still draw the backdrop
// every new app starts with.
package stockbackdrop

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template/parse"
)

// warning is what a passing generate --check says about a sign-in
// page nobody has made the app's own. A warning, never a failure: a new
// app starts with the page, and has to pass its own gate.
const warning = `warning: %s still has the stock sign-in ` +
	`backdrop. Define "backdrop" in signin.html with something that ` +
	`belongs to this app; skill/signin.md says how.`

// Warn names each stage.html under dir that still draws the generated
// pattern, with a sign-in page beside it that does not replace it. What
// it cannot read it says nothing about: the checks before it have passed.
func Warn(dir string, out io.Writer) {
	_ = filepath.WalkDir(dir, func(
		path string, entry fs.DirEntry, err error,
	) error {
		if err != nil {
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := entry.Name()
		if entry.IsDir() {
			if path != dir && (strings.HasPrefix(name, ".") ||
				slices.Contains([]string{"gen", "vendor",
					"node_modules", "testdata"}, name)) {
				return filepath.SkipDir
			}
			return nil
		}
		if name != "stage.html" || !drawsStock(path) {
			return nil
		}
		if shown, err := filepath.Rel(dir, path); err == nil {
			path = shown
		}
		fmt.Fprintf(out, warning+"\n", filepath.ToSlash(path))
		return nil
	})
}

// drawsStock reports whether the stage layout at path has its shipped
// backdrop, and a sign-in page beside it that defines no other. Only
// that page counts: it is the one rendered inside the layout.
func drawsStock(path string) bool {
	page := filepath.Join(filepath.Dir(path), "signin.html")
	if !isFile(page) || !generatedOnly(backdropIn(path)) {
		return false
	}
	own := backdropIn(page)
	return own == nil || generatedOnly(own)
}

// isFile keeps the walk from opening a named pipe, which never returns.
func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// backdropIn is the backdrop the template file at path defines, or nil.
// An empty one is nil too: a template set keeps the block it had.
func backdropIn(path string) *parse.Tree {
	if !isFile(path) {
		return nil
	}
	source, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	file := parse.New(path)
	file.Mode = parse.SkipFuncCheck
	defined := map[string]*parse.Tree{}
	if _, err := file.Parse(string(source), "", "", defined); err != nil {
		return nil
	}
	tree := defined["backdrop"]
	if tree == nil || parse.IsEmptyTree(tree.Root) {
		return nil
	}
	return tree
}

// generatedOnly reports whether tree draws stageArt's pattern from a
// word, whatever the word, and nothing else.
func generatedOnly(tree *parse.Tree) bool {
	if tree == nil {
		return false
	}
	for _, node := range tree.Root.Nodes {
		if parse.IsEmptyTree(node) {
			continue
		}
		action, ok := node.(*parse.ActionNode)
		if !ok || len(action.Pipe.Decl) > 0 || len(action.Pipe.Cmds) != 1 {
			return false
		}
		words := action.Pipe.Cmds[0].Args
		if len(words) != 2 || words[0].String() != "stageArt" ||
			words[1].Type() != parse.NodeString {
			return false
		}
	}
	return true
}
