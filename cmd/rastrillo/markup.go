package main

// markup-spelling: old-spelling begin — this file explains what it
// converts, so it has to be able to show it.

import (
	"bytes"
	"flag"
	"fmt"
	"go/scanner"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/markup"
	"amadan.net/rastrillo/rastrillo/ui"
)

// runMarkup implements `rastrillo markup [--fix] [dir]`: the class →
// attribute codemod for the markup grammar of design doc §6-v3.
//
// Rastrillo's UI vocabulary used to be classes and is now attributes —
// <div rst-box> where an app wrote <div class="rst-box">. core.css
// styles both spellings for one release so nothing breaks in the gap,
// and this is the tool that closes it: it rewrites an app's templates,
// its Go string literals, its scripts and its stylesheets in one pass,
// and it is the same code the framework flipped itself with.
//
// It reports by default and writes with --fix, because a codemod that
// edits a tree on sight is one nobody runs on a repository they care
// about. Rewriting is idempotent, so running it twice, or over a tree
// half of which is already done, changes nothing the second time.
//
// Three things it deliberately will not do:
//
//   - Markdown. See migratable: a .md file holds discussion of markup,
//     not markup, and rewriting the discussion destroys it.
//   - The vendored static files. static/core.css, static/rastrillo.js
//     and their siblings are copies of this library's, refreshed with
//     `rastrillo doctor --fix`, never hand-migrated. Rewriting one here
//     would make the app's copy differ from the library's for good.
//   - A class list whose shape it cannot read. It leaves those exactly
//     as they were and prints them, because a wrong guess renders
//     unstyled and looks like markup somebody wrote on purpose.
//
// The app's OWN stylesheet is the thing that catches people out, so it
// is reported separately: a rule you wrote against .rst-lrow stops
// matching the moment your markup says rst-lrow, and no test in your
// app will notice.
func runMarkup(args []string) error {
	fset := flag.NewFlagSet("markup", flag.ContinueOnError)
	fix := fset.Bool("fix", false, "write the rewrite (default: report what would change)")
	if err := fset.Parse(args); err != nil {
		return exitError{code: 2}
	}
	dir := "."
	if rest := fset.Args(); len(rest) > 0 {
		dir = rest[0]
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	return markupSweep(os.Stdout, dir, *fix)
}

// migratable is the set of files that can carry markup: templates, Go
// source with markup in its string literals or its doc comments, and
// the scripts and stylesheets that name the vocabulary.
//
// Markdown is deliberately not in it. A Markdown file has no markup to
// migrate; it has discussion of markup — an example inside a code span,
// a migration table, a sentence naming both spellings so a reader can
// tell them apart. The costs are asymmetric: a doc example left
// unmigrated is stale, visible and harmless, while a rewritten
// explanation is destroyed, invisible and plausible. "`class="rst-box"`
// and `<div rst-box>` are identical" becomes a sentence claiming that
// two identical-looking things are identical, and the diff reads fine.
// Worse, the files most likely to contain the string are exactly the
// ones that teach the class-versus-attribute distinction, so the tool
// would erase its own rationale. Skipping code spans or fences is not
// the fix either: prose outside them names the spellings too, and a
// half-rule is a rule nobody can predict.
var migratable = map[string]bool{
	".html": true, ".htm": true, ".gohtml": true, ".tmpl": true,
	".go": true, ".js": true, ".css": true,
}

// vendored names a file the app does not own: it is this library's,
// copied into static/ at scaffold time and refreshed by doctor. The
// names are ui.VendoredNames, the one list the scaffold, the pin and
// the doctor read: a hand copy here fell four files behind it, and
// every fresh sidebar scaffold was told to rewrite shell.css's
// selectors in the library's own file.
func vendored(rel string) bool {
	dir, base := filepath.Split(filepath.ToSlash(rel))
	return strings.HasSuffix(dir, "static/") && slices.Contains(ui.VendoredNames(), base)
}

// retiredVendored names a Fiesta 1 file the library vendored that
// Fiesta 2 retired. The upgrade runs this sweep before doctor removes
// the file, and its class selectors are the old library's, not the
// app's to rewrite.
func retiredVendored(rel string, src []byte) bool {
	dir, base := filepath.Split(filepath.ToSlash(rel))
	return strings.HasSuffix(dir, "static/") && isRetiredCopy(base, src)
}

var appOwnClassSelector = regexp.MustCompile(`\.(rst-[A-Za-z0-9_-]+)`)

func markupSweep(w io.Writer, dir string, fix bool) error {
	type change struct {
		rel   string
		notes []markup.Note
	}
	var changed []change
	var notesOnly []change
	noted := 0
	ownCSS := map[string][]string{}

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", ".design-system", ".superpowers":
				return fs.SkipDir
			}
			return nil
		}
		if !migratable[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		if vendored(rel) {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil || retiredVendored(rel, src) {
			return err
		}
		out, notes := markup.Rewrite(src)
		// The app's own rules, wherever they are written: a .css file,
		// or a <style> block in the layout template, which is the same
		// trap wearing a different extension.
		for _, css := range ownStylesheets(string(src), filepath.Ext(path), src) {
			for _, m := range appOwnClassSelector.FindAllStringSubmatch(css, -1) {
				if _, util := markup.Utilities[m[1]]; !util {
					ownCSS[rel] = appendOnce(ownCSS[rel], m[1])
				}
			}
		}
		noted += len(notes)
		switch {
		case string(out) != string(src):
			changed = append(changed, change{rel, notes})
			if fix {
				if err := os.WriteFile(path, out, 0o644); err != nil {
					return err
				}
			}
		case len(notes) > 0:
			notesOnly = append(notesOnly, change{rel, notes})
		}
		return nil
	})
	if err != nil {
		return err
	}

	verb := "would be rewritten"
	if fix {
		verb = "rewritten"
	}
	fmt.Fprintf(w, "rastrillo markup: %d file(s) %s in %s\n", len(changed), verb, dir)
	for _, c := range changed {
		fmt.Fprintf(w, "  %s\n", c.rel)
	}
	var left []change
	left = append(left, changed...)
	left = append(left, notesOnly...)
	printed := false
	for _, c := range left {
		for _, n := range c.notes {
			if !printed {
				fmt.Fprintf(w, "\nleft alone, for you to read — a class list this cannot take apart:\n")
				printed = true
			}
			fmt.Fprintf(w, "  %s:%d: %s\n", c.rel, n.Line, n.Text)
		}
	}
	if len(ownCSS) > 0 {
		fmt.Fprintf(w, "\nyour own stylesheet keys off the class spelling, which your markup no longer writes.\n"+
			"change these to attribute selectors — .rst-lrow becomes [rst-lrow]:\n")
		var files []string
		for f := range ownCSS {
			files = append(files, f)
		}
		sort.Strings(files)
		for _, f := range files {
			sort.Strings(ownCSS[f])
			fmt.Fprintf(w, "  %s: %s\n", f, strings.Join(ownCSS[f], " "))
		}
	}
	if len(changed) > 0 {
		fmt.Fprintf(w, "\nthe save bar renamed: an app that wrote class=\"rst-form-foot\" by hand now writes\n"+
			"rst-form-bar. rst-form-foot is the row the form-foot partial emits.\n")
	}
	if !fix && len(changed) > 0 {
		fmt.Fprintf(w, "\nrun again with --fix to write it.\n")
	}
	// Work left is work left, whether it is a rewrite waiting for --fix
	// or a class list only a human can take apart. A CI gate that got 0
	// here would wave through an app whose remaining markup is entirely
	// in shapes this tool reports rather than rewrites — which is
	// exactly the app that most needs to be stopped.
	if noted > 0 {
		fmt.Fprintf(w, "\n%d class attribute(s) above need a human. This exits %d until they are gone.\n",
			noted, exitMarkupPending)
	}
	if noted > 0 || (!fix && len(changed) > 0) {
		return exitError{code: exitMarkupPending}
	}
	return nil
}

// ownStylesheets returns the CSS in a file: the whole of it for a
// stylesheet the app owns, and every <style> block for anything else.
// A vendored copy of the library's core.css or extras.css is not the
// app's, and naming its rules would be a page of noise that teaches
// people to ignore the report.
func ownStylesheets(src, ext string, raw []byte) []string {
	if strings.EqualFold(ext, ".css") {
		if bytes.Equal(raw, ui.CoreCSS()) ||
			bytes.Equal(raw, ui.ExtrasCSS()) {
			return nil
		}
		return []string{src}
	}
	if strings.EqualFold(ext, ".go") {
		return styleBlocksInGo(raw)
	}
	var out []string
	for _, m := range styleBlock.FindAllStringSubmatch(src, -1) {
		out = append(out, m[1])
	}
	return out
}

// styleBlocksInGo returns the <style> blocks in a Go file's string
// literals, and only there.
//
// styleBlock is a regexp: it is line-blind, and it does not know a
// comment from a quote. So a Go file that MENTIONS <style> in a comment
// and happens to write </style> inside a pattern further down hands it
// everything in between as the app's own stylesheet. This file was that
// file — it explains the <style> case in a comment near the top and
// carries the closing tag inside styleBlock's own pattern near the
// bottom — so the .rst-lrow in its own help text came back to the
// reader as a selector they should go and change.
//
// That is the Markdown mistake one language over: prose about markup
// read as markup. The fix is the same shape, which is to look only
// where markup can actually live. In a Go file that is a string
// literal, so this tokenises with go/scanner — stdlib, and the only
// thing here that knows a quote from a comment — and searches each
// literal on its own. A <style> block written across two concatenated
// literals is therefore not found, which is right: neither half is a
// stylesheet, and guessing that they join is the class of guess this
// tool reports rather than makes.
func styleBlocksInGo(raw []byte) []string {
	fset := token.NewFileSet()
	f := fset.AddFile("", fset.Base(), len(raw))
	var sc scanner.Scanner
	// No error handler and no ScanComments: a file that does not
	// compile still tokenises well enough to say where its strings
	// are, and this is a report rather than a build.
	sc.Init(f, raw, nil, 0)
	var out []string
	for {
		_, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.STRING {
			continue
		}
		text := lit
		if unquoted, err := strconv.Unquote(lit); err == nil {
			text = unquoted
		}
		for _, m := range styleBlock.FindAllStringSubmatch(text, -1) {
			out = append(out, m[1])
		}
	}
	return out
}

var styleBlock = regexp.MustCompile(`(?is)<style[^>]*>(.*?)</style>`)

// exitMarkupPending: there is work here. It is drift's code, and for
// the same reason — a CI branching on it wants "there is something to
// do here", not "the command failed".
const exitMarkupPending = 3

func appendOnce(xs []string, s string) []string {
	for _, x := range xs {
		if x == s {
			return xs
		}
	}
	return append(xs, s)
}
