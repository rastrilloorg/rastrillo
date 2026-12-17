package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"amadan.net/rastrillo/rastrillo/ui"
)

// doctorPhoneMenuAdvisory is the line doctor prints for a layout that
// still has the phone Menu card or the back strip. It is user-facing
// copy, so a change to it goes through the copy review. "Upgrading to
// one header row" is the section of docs/site/templates.md that gives
// the edit.
const doctorPhoneMenuAdvisory = `This layout still has the old phone menu ` +
	`card or back strip. See "Upgrading to one header row" in the ` +
	`templates guide.`

// oldPhoneMenu reports whether a layout still carries the phone Menu
// card or back strip and has no rst-shell-up, the one header row's
// back link. It reads attributes on tags, so a comment, a quoted value
// (a title, or a details group name="rst-shell-menu") naming either
// side is not read as the markup.
func oldPhoneMenu(src string) bool {
	old := false
	for _, attribute := range ui.Attributes(src) {
		switch attribute.Name {
		case "rst-shell-up":
			return false
		case "rst-shell-menu", "rst-shell-tail", "rst-shell-back":
			old = true
		case "class":
			for _, class := range strings.Fields(attribute.Value) {
				if class == "rst-shell__menu" || class == "rst-shell__back" {
					old = true
				}
			}
		}
	}
	return old
}

// adviseOnLayout records which advisories the app's layout earns, and
// the edit -fix makes to it. The layout is read once. A layout that
// cannot be read earns none, and keeps the retired files it may link.
func (rep *report) adviseOnLayout(dir, layout string) {
	body, err := os.ReadFile(layout)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			rep.cannotRead(dir, layout, err)
		}
		return
	}
	src, where := string(body), rel(dir, layout)
	rep.noteTemplate(layout, src)
	pages := pagesBeside(layout)
	if !rep.upgradesLayout(dir, layout, src) && lacksComponentLine(src) {
		if leavesDataUnstyled(src, pages) {
			rep.dataAdvice = where
		} else {
			rep.componentAdvice = where
		}
	}
	if oldPhoneMenu(src) {
		rep.phoneAdvice = where
	}
	if oldShellLayout(src) {
		rep.layoutAdvice = where
		return
	}
	if profileAdvisory(src, pages) {
		rep.profileAdvice = where
	}
}

// pagesBeside reads the templates in the layout's directory.
func pagesBeside(layout string) map[string]string {
	pages := map[string]string{}
	names, _ := filepath.Glob(filepath.Join(filepath.Dir(layout), "*.html"))
	for _, name := range names {
		if name == layout {
			continue
		}
		if page, err := os.ReadFile(name); err == nil {
			pages[name] = string(page)
		}
	}
	return pages
}

// printLayoutAdvice prints the one line each layout advisory earns.
func (rep *report) printLayoutAdvice(out io.Writer) {
	for _, advice := range []struct{ file, line string }{
		{rep.layoutAdvice, doctorLayoutAdvisory},
		{rep.profileAdvice, doctorProfileAdvisory},
		{rep.phoneAdvice, doctorPhoneMenuAdvisory},
		{rep.dataAdvice, doctorDataAdvisory},
		{rep.componentAdvice, doctorComponentLineLeft},
	} {
		if advice.file != "" {
			fmt.Fprintf(out, "%s: %s\n\n", advice.file, advice.line)
		}
	}
	rep.printUpgradeAdvice(out)
}
