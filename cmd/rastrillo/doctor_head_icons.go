package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"amadan.net/rastrillo/rastrillo/internal/mark"
)

// adviseOnIcons draws the files static/ lacks. A file that is there
// stays, whoever made it.
func (findings *report) adviseOnIcons(app *appCode, static string) {
	var missing []string
	for _, name := range headFiles {
		_, err := os.Lstat(filepath.Join(static, name))
		if errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, name)
		}
	}
	favicon := filepath.Join(static, mark.FaviconSVG)
	content, _ := os.ReadFile(favicon)
	if mark.IsDrawn(content) {
		findings.adviseOn(favicon, drawnMark)
	}
	if len(missing) == 0 {
		return
	}
	for _, name := range missing {
		findings.icons = append(findings.icons, vendoredFile{name: name,
			path: filepath.Join(static, name), state: fileAbsent})
	}
	findings.draw = func(css []byte) (mark.Files, error) {
		theme, err := themeOf(css, findings.dir, app.pkg, static)
		if err != nil {
			return nil, err
		}
		return mark.Drawn(app.name, theme)
	}
	written := slices.DeleteFunc(slices.Clone(findings.files),
		func(file vendoredFile) bool { return !rewrites(file, false) })
	if err := findings.drawIcons(written); err != nil {
		findings.adviseOn(static, err.Error())
		findings.icons = nil
		return
	}
	if slices.Contains(missing, mark.FaviconSVG) {
		findings.afterFix = append(findings.afterFix,
			rel(findings.dir, favicon)+": "+drawnMark)
	}
}

// drawIcons draws the missing icons in the colours of the theme.css the
// app will have once written, the files -fix copies, are in place.
func (findings *report) drawIcons(written []vendoredFile) error {
	if len(findings.icons) == 0 {
		return nil
	}
	static := filepath.Dir(findings.icons[0].path)
	css, _ := os.ReadFile(filepath.Join(static, "theme.css"))
	for _, file := range written {
		if file.name == "theme.css" {
			css = file.lib
		}
	}
	drawn, err := findings.draw(css)
	for index := range findings.icons {
		findings.icons[index].lib = drawn[findings.icons[index].name]
	}
	return err
}

// adviseOnDescription advises on a description the app still has from
// rastrillo new, or will have once -fix has written it.
func (findings *report) adviseOnDescription(app *appCode) {
	for _, path := range slices.Sorted(maps.Keys(app.sources)) {
		src, edit := findings.editedOrRead(path)
		line := placeholderLine(src)
		switch {
		case line == 0:
		case edit != nil && placeholderLine(string(edit.app)) == 0:
			findings.afterFix = append(findings.afterFix, fmt.Sprintf(
				"%s:%d: %s", rel(findings.dir, path), line,
				stockDescription))
		default:
			findings.adviseAtEdited(path, line, stockDescription)
		}
	}
}

// placeholderLine is the line of a ui.Site's description that is still
// the one rastrillo new writes, or 0.
func placeholderLine(src string) int {
	file := parseGo(src)
	for _, site := range file.sites() {
		value := fieldOf(site, "Description")
		if description, ok := stringOf(value); ok &&
			description == placeholderDescription(nameField(site)) {
			return file.line(value)
		}
	}
	return 0
}

// printIcons says which files -fix draws.
func (findings *report) printIcons(output io.Writer) {
	if len(findings.icons) > 0 {
		fmt.Fprintf(output, "%s: "+doctorIconsMissing+"\n\n",
			findings.staticDir, names(findings.icons))
	}
}

// printAfterFix says what is left for a person once -fix has run.
func (findings *report) printAfterFix(output io.Writer) {
	for _, line := range findings.afterFix {
		fmt.Fprintf(output, "%s\n\n", line)
	}
}

// printPlainHead says where an app without a design system keeps its
// icon. doctor edits nothing there: the page is the app's own string.
func (findings *report) printPlainHead(output io.Writer) {
	pkg := codePackage(findings.dir, findings.module)
	app := filepath.Join(findings.dir, "internal", pkg, "app.go")
	switch {
	case hasInlineFavicon(findings.dir, pkg):
		fmt.Fprintf(output, "  %s: %s\n", rel(findings.dir, app),
			doctorPlainIcon)
	case hasBarePage(app):
		fmt.Fprintf(output, "  %s: %s\n", rel(findings.dir, app),
			doctorPlainNoIcon)
	}
}
