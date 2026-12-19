package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// scaffoldTestLines are the lines the scaffolds wrote that name
// tokens.css, trimmed, each with the function it sits in or the line
// it follows when the line alone could be the app's own.
var scaffoldTestLines = []struct{ line, within, after string }{
	{line: "var hashedStylesheet = regexp.MustCompile(" +
		"`/static/tokens\\.[0-9a-f]{16}\\.css`)"},
	{line: "`/static/tokens\\.[0-9a-f]{16}\\.css`)",
		after: "var hashedStylesheet = regexp.MustCompile("},
	{line: "// links: /static/tokens.<16 hex>.css.",
		after: "// hashedStylesheet is the fingerprinted URL shape the " +
			"index page"},
	{line: `recorder := get(t, newApp(t), "/static/tokens.css")`,
		within: "TestBareAssetNameStaysFresh"},
	{line: `t.Fatalf("GET /static/tokens.css: status %d, want 200",`,
		within: "TestBareAssetNameStaysFresh"},
	{line: `rec := get(t, newApp(t), "/static/tokens.css")`,
		within: "TestBareAssetNameStaysFresh"},
	{line: `t.Fatalf("GET /static/tokens.css: status %d, want 200", ` +
		`rec.Code)`, within: "TestBareAssetNameStaysFresh"},
}

// upgradeAppTests points the scaffold's tests at core.css, the file
// that replaced tokens.css, and reports whether it changed a line.
func upgradeAppTests(src string) (string, bool) {
	lines := strings.Split(src, "\n")
	function, previous, changed := "", "", false
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(line, "func "); ok {
			function, _, _ = strings.Cut(name, "(")
		} else if line == "}" {
			function = ""
		}
		for _, scaffold := range scaffoldTestLines {
			if trimmed == scaffold.line &&
				(scaffold.within == "" || scaffold.within == function) &&
				(scaffold.after == "" || scaffold.after == previous) {
				lines[index] = strings.Replace(line, "/static/tokens",
					"/static/core", 1)
				changed = true
			}
		}
		previous = trimmed
	}
	return strings.Join(lines, "\n"), changed
}

// adviseOnAppFiles reads the files the scaffold wrote that an upgrade
// changes: for Fiesta 2 the layout, the other templates and the tests,
// and the tests' signed-in session. diagnose comes to the head last, which
// is added to whatever these made of a layout, in the theme -fix leaves.
func (findings *report) adviseOnAppFiles(dir, layout string) {
	findings.adviseOnLayout(dir, layout)
	findings.adviseOnTemplates(dir, layout)
	findings.adviseOnTests(dir, filepath.Dir(filepath.Dir(layout)))
	findings.adviseOnSignedInTests(dir, filepath.Dir(filepath.Dir(layout)))
	findings.adviseOnLeftovers(dir, filepath.Dir(filepath.Dir(layout)))
}

// adviseOnTemplates reads every template but the layout, which
// adviseOnLayout reads: a retired file another still links stays, or
// its pages would lose its rules. An app that keeps static/ at its
// root keeps its layout elsewhere, and an app with more than one
// layout keeps the rest beside it, so a template with the scaffold's
// shell.css link gets the layout's edit too.
func (findings *report) adviseOnTemplates(dir, layout string) {
	filepath.WalkDir(dir, func(path string, entry fs.DirEntry,
		err error) error {
		switch {
		case err != nil:
			findings.cannotRead(dir, path, err)
			return nil
		case entry.IsDir() && slices.Contains(unread, entry.Name()):
			return filepath.SkipDir
		case entry.IsDir() || path == layout ||
			!slices.Contains(templateExtensions, filepath.Ext(path)):
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			findings.cannotRead(dir, path, err)
			return nil
		}
		findings.noteTemplate(path, string(body))
		if linksShellCSS(string(body)) {
			findings.upgradesLayout(dir, path, string(body))
		} else {
			findings.adviseOnLinks(dir, path, string(body))
		}
		return nil
	})
}

// noteTemplate keeps a template's text for adviseOnHead, which looks in
// every one for the names site-head uses.
func (findings *report) noteTemplate(path, src string) {
	if findings.templates == nil {
		findings.templates = map[string]string{}
	}
	findings.templates[path] = src
}

// templateExtensions are the extensions an app's templates may have,
// as rastrillo markup and the CSP check read them: a layout.gohtml
// links tokens.css as surely as a layout.html does.
var templateExtensions = []string{".html", ".htm", ".gohtml", ".tmpl"}

// linksShellCSS reports whether a template has the scaffold's
// shell.css link outside a comment, which only a layout copied from
// the scaffold's has.
func linksShellCSS(src string) bool {
	for _, line := range strings.Split(blankComments(src), "\n") {
		if shellLink.MatchString(line) {
			return true
		}
	}
	return false
}

// cannotRead names a template, or a directory that may hold one, that
// doctor could not read. -fix then keeps every retired file, since it
// cannot tell whether the template links one.
func (findings *report) cannotRead(dir, path string, err error) {
	findings.unread = true
	findings.unreadable = append(findings.unreadable, path)
	findings.advice = append(findings.advice, rel(dir, path)+": "+
		fmt.Sprintf(doctorTemplateUnread, err))
}

// adviseOnLeftovers names the backups and staged files an interrupted
// -fix left beside the files it changes.
func (findings *report) adviseOnLeftovers(dir, code string) {
	for _, folder := range []string{filepath.Join(code, "static"),
		filepath.Join(code, "templates"), code} {
		for _, pattern := range []string{".*.old-*", ".*.new-*"} {
			found, _ := filepath.Glob(filepath.Join(folder, pattern))
			for _, path := range found {
				findings.advice = append(findings.advice,
					rel(dir, path)+": "+doctorLeftover)
			}
		}
	}
}

// unread are the directories that hold no template of the app's.
var unread = []string{".git", "node_modules", "vendor"}

// adviseOnTests rewrites the scaffold's lines in the tests beside the
// code, and in internal/<pkg>test where older apps keep them.
func (findings *report) adviseOnTests(dir, code string) {
	tests, _ := filepath.Glob(filepath.Join(code, "*_test.go"))
	older, _ := filepath.Glob(filepath.Join(dir, "internal", "*",
		"*_test.go"))
	tests = append(tests, older...)
	slices.Sort(tests)
	for _, path := range slices.Compact(tests) {
		body, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		edited, changed := upgradeAppTests(string(body))
		if changed {
			findings.edit(path, body, edited)
		}
		findings.adviseOnLines(dir, path, edited,
			map[string]string{"static/tokens": doctorTestLineLeft})
	}
}
