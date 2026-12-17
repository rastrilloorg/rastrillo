package main

import (
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/template/parse"
)

// The lines doctor prints about the files -fix edits for Fiesta 2 and
// the lines it leaves to the person. They are user-facing copy, so a
// change goes through the copy review.
const (
	doctorLayoutUpgrade = `rastrillo doctor -fix changes this ` +
		`layout's stylesheet links for Fiesta 2.`
	doctorTestUpgrade = `This test names Fiesta 1's tokens.css. ` +
		`rastrillo doctor -fix changes it to core.css.`
	doctorShellLineLeft = `This line links static/shell.css, which ` +
		`Fiesta 2 no longer uses, and rastrillo doctor -fix does not ` +
		`recognise it. Delete it. ui.Pages links each page's shell ` +
		`stylesheet. A layout outside ui.Pages must link its shell ` +
		`stylesheet itself.`
	doctorShellLineFirst = `This line links static/shell.css, which ` +
		`Fiesta 2 no longer uses, and rastrillo doctor -fix does not ` +
		`recognise it. Delete it once this layout has the ` +
		`pageComponentStylesheets line: until then, a page rendered ` +
		`without Assets has no other link to its shell's stylesheet.`
	doctorComponentLineLeft = `This layout has no ` +
		`pageComponentStylesheets line, and rastrillo doctor -fix ` +
		`cannot tell where to add it. Add ` + componentLine +
		` after the theme's link, outside any if, with or range.`
	doctorTemplateUnread = `rastrillo doctor could not read this ` +
		`(%v), so -fix keeps tokens.css and shell.css: it may link them.`
	doctorLeftover = `rastrillo doctor -fix left this behind. A ` +
		`.old- file is an original file from before -fix. A .new- ` +
		`file was not moved into place. Check it, then delete it.`
	doctorTokensLineLeft = `This line links static/tokens.css, which ` +
		`Fiesta 2 replaced, and rastrillo doctor -fix does not ` +
		`recognise it. Link {{path $ pageStylesheet}} instead.`
	doctorTestLineLeft = `This line names Fiesta 1's tokens.css, and ` +
		`rastrillo doctor -fix does not recognise it. Change it to ` +
		`core.css.`
	doctorEditedLayout  = "stylesheet links for Fiesta 2"
	doctorEditedTest    = "tokens.css is now core.css"
	doctorRemovedCopy   = "Fiesta 1's copy, unchanged"
	doctorFixedUpgraded = "Removed or edited %s, as listed above."
	doctorReadTheDiff   = "Read the diff before you commit it."
	// The summary of the vendored files -fix wrote: the files that were
	// missing, those it wrote over, or both.
	doctorWroteSummary = "Wrote %s from %s. They are still yours, " +
		"so read the diff before you commit it."
	doctorRecopiedSummary = "Re-copied %s from %s. They are still " +
		"yours, so read the diff before you commit it."
	doctorWroteAndRecopiedSummary = "Wrote %s and re-copied %s from " +
		"%s. They are still yours, so read the diff before you commit it."
)

// retiredLineLeft is the advice for a template line naming each
// retired file, and retiredLineFirst the advice where the template has
// no component line yet, which a page without Assets needs first.
var (
	retiredLineLeft = map[string]string{
		"shell.css": doctorShellLineLeft, "tokens.css": doctorTokensLineLeft,
	}
	retiredLineFirst = map[string]string{
		"shell.css": doctorShellLineFirst, "tokens.css": doctorTokensLineLeft,
	}
)

// componentLine is the scaffold's line that links a page's component
// stylesheets, which layouts made before v0.51 lack.
const componentLine = `{{range pageComponentStylesheets}}` +
	`<link rel="stylesheet" href="{{path $ .}}">{{end}}`

// upgrade is what doctor found that moving to Fiesta 2 changes beyond
// the vendored files: the retired copies, the app's files -fix edits,
// the retired files a template still links, whether a template could
// not be read, a layout to give the component line by hand, and advice
// on the lines -fix leaves.
type upgrade struct {
	retired         []retiredFile
	edits           []vendoredFile
	linked          map[string]bool
	unread          bool
	componentAdvice string
	advice          []string
	signedIn        []string // tests whose session -fix gives a time
	headUpgrade
}

// layoutOutcome is what upgradeLayout made of a layout.
type layoutOutcome int

const (
	layoutCurrent      layoutOutcome = iota // nothing for Fiesta 2 to change
	layoutEdited                            // the scaffold's lines, changed
	layoutUnrecognised                      // a line doctor cannot edit
)

// shellLink and themeLink match the scaffold's lines, with any
// whitespace, in both spellings it wrote: with the base path, and
// before it (v0.29.1 and earlier).
var (
	shellLink = scaffoldLink("shell.css")
	themeLink = scaffoldLink("theme.css")
)

func scaffoldLink(name string) *regexp.Regexp {
	asset := `asset\s+"static/` + regexp.QuoteMeta(name) + `"`
	return regexp.MustCompile(`^\s*<link\s+rel="stylesheet"\s+href="` +
		`\{\{\s*(?:path\s+\$\s+\(\s*` + asset + `\s*\)|` + asset +
		`)\s*\}\}"\s*>\s*$`)
}

// shellLinkComments are the scaffold's comments above the shell link,
// their whitespace collapsed: the sidebar's and console's, then the
// topbar's.
var shellLinkComments = []string{
	"{{/* shell.css is the slide between the index and a page on a " +
		"phone; only the two shells that have an index link it, because " +
		"the opt-in it holds cannot be scoped from tokens.css. */}}",
	"{{/* shell.css is the slide between the Menu page and a page on a " +
		"phone; the three shells with an index link it, because the " +
		"opt-in it holds cannot be scoped from tokens.css. */}}",
}

// upgradeLayout edits a layout for Fiesta 2: it deletes the scaffold's
// shell.css link and the comment above it, and adds the component
// line after the theme's link if the layout has none. It deletes a
// line only when the line is the scaffold's and nothing else, so no
// comment of the app's goes with it. A layout that names a retired
// file in any other line, or has no single theme link outside every
// if, with and range to put the line after, is left as it is.
func upgradeLayout(src string) (string, layoutOutcome) {
	lines := strings.Split(src, "\n")
	outside := strings.Split(blankComments(src), "\n")
	comments := scaffoldComments(src)
	drop := map[int]bool{}
	for index, line := range lines {
		if line != outside[index] || !shellLink.MatchString(line) {
			continue
		}
		drop[index] = true
		if start, ok := comments[index-1]; ok {
			for comment := start; comment < index; comment++ {
				drop[comment] = true
			}
		}
	}
	lines, outside = without(lines, drop), without(outside, drop)
	rest := strings.Join(outside, "\n")
	for _, name := range retiredNames {
		if strings.Contains(rest, name) {
			return src, layoutUnrecognised
		}
	}
	if !strings.Contains(rest, "pageComponentStylesheets") {
		theme := topLevelLine(lines, outside, themeLink)
		if theme < 0 {
			return src, layoutUnrecognised
		}
		lines = slices.Insert(lines, theme+1,
			componentLine+lineEnding(lines[theme]))
	}
	if edited := strings.Join(lines, "\n"); edited != src {
		return edited, layoutEdited
	}
	return src, layoutCurrent
}

// blankComments empties every template comment but keeps its line
// breaks, so a line's number is the same with and without them.
func blankComments(src string) string {
	return templateCommentRE.ReplaceAllStringFunc(src,
		func(comment string) string {
			return strings.Repeat("\n", strings.Count(comment, "\n"))
		})
}

// lacksComponentLine reports whether a template never ranges over
// pageComponentStylesheets outside a comment.
func lacksComponentLine(src string) bool {
	return !strings.Contains(blankComments(src), "pageComponentStylesheets")
}

// scaffoldComments maps the last line of each scaffold comment above
// the shell link to its first, for a comment whose lines hold nothing
// else.
func scaffoldComments(src string) map[int]int {
	found := map[int]int{}
	for _, span := range templateCommentRE.FindAllStringIndex(src, -1) {
		first := strings.LastIndex(src[:span[0]], "\n") + 1
		last := strings.Index(src[span[1]:], "\n")
		if last < 0 {
			last = len(src) - span[1]
		}
		text := strings.Fields(src[first : span[1]+last])
		if slices.Contains(shellLinkComments, strings.Join(text, " ")) {
			found[strings.Count(src[:span[1]], "\n")] =
				strings.Count(src[:span[0]], "\n")
		}
	}
	return found
}

func without(lines []string, drop map[int]bool) []string {
	var kept []string
	for index, line := range lines {
		if !drop[index] {
			kept = append(kept, line)
		}
	}
	return kept
}

// lineEnding is the carriage return a line ends in, or "".
func lineEnding(line string) string {
	return strings.TrimPrefix(line, strings.TrimRight(line, "\r"))
}

// topLevelLine finds a layout's one line that pattern matches, outside
// comments and in the layout's own text rather than inside an if, with,
// range or block, or -1: a line added after one inside a branch would be
// there only on that branch.
func topLevelLine(
	lines, outside []string, pattern *regexp.Regexp,
) int {
	found := -1
	for index, line := range lines {
		if line != outside[index] || !pattern.MatchString(line) {
			continue
		}
		if found >= 0 {
			return -1
		}
		found = index
	}
	if found < 0 || !textIn(strings.Join(lines, "\n"),
		offsetIn(lines, found, "<"), "", "layout") {
		return -1
	}
	return found
}

// offsetIn is the byte offset of text in the file lines came from, where
// text is on the line at index.
func offsetIn(lines []string, index int, text string) int {
	offset := strings.Index(lines[index], text)
	for _, line := range lines[:index] {
		offset += len(line) + 1
	}
	return offset
}

// parseTemplate reads src as html/template would: the file itself, as
// "", and each template it defines, by name.
func parseTemplate(src string) (map[string]*parse.Tree, error) {
	file := parse.New("")
	file.Mode = parse.SkipFuncCheck | parse.ParseComments
	trees := map[string]*parse.Tree{}
	_, err := file.Parse(src, "", "", trees)
	trees[""] = file
	return trees, err
}

// textIn reports whether the byte at offset is text directly in one of
// the named defines of src. A file that does not parse has none.
func textIn(src string, offset int, defines ...string) bool {
	trees, err := parseTemplate(src)
	if err != nil {
		return false
	}
	for _, name := range defines {
		tree := trees[name]
		if tree == nil || tree.Root == nil {
			continue
		}
		for _, node := range tree.Root.Nodes {
			text, ok := node.(*parse.TextNode)
			if ok && int(text.Pos) <= offset &&
				offset < int(text.Pos)+len(text.Text) {
				return true
			}
		}
	}
	return false
}

// upgradesLayout records the layout's edit, or, for one it cannot
// edit, the lines to change and the retired files they link, which
// stay. It reports whether the layout needs no hand edit.
func (findings *report) upgradesLayout(dir, layout, src string) bool {
	edited, outcome := upgradeLayout(src)
	switch outcome {
	case layoutEdited:
		findings.edit(layout, []byte(src), edited)
	case layoutUnrecognised:
		findings.adviseOnLinks(dir, layout, src)
	}
	return outcome != layoutUnrecognised
}

// adviseOnLinks advises on each line of a template that names a
// retired file outside a comment, and records the file as linked.
func (findings *report) adviseOnLinks(dir, path, src string) {
	advice := retiredLineLeft
	if lacksComponentLine(src) {
		advice = retiredLineFirst
	}
	found := findings.adviseOnLines(dir, path, blankComments(src), advice)
	if findings.linked == nil {
		findings.linked = map[string]bool{}
	}
	maps.Copy(findings.linked, found)
}

func (findings *report) edit(path string, app []byte, edited string) {
	findings.edits = append(findings.edits, vendoredFile{
		name: filepath.Base(path), path: path, state: fileEdited,
		app: app, lib: []byte(edited)})
}

// adviseOnLines adds a line of advice for each line of src that names
// one of advice's keys, and reports the keys it found.
func (findings *report) adviseOnLines(
	dir, path, src string, advice map[string]string,
) map[string]bool {
	found := map[string]bool{}
	for index, line := range strings.Split(src, "\n") {
		for _, name := range slices.Sorted(maps.Keys(advice)) {
			if strings.Contains(line, name) {
				found[name] = true
				findings.advice = append(findings.advice, fmt.Sprintf(
					"%s:%d: %s", rel(dir, path), index+1, advice[name]))
			}
		}
	}
	return found
}

// upgradeChanges are the removals and edits -fix makes for Fiesta 2:
// each retired file that is unchanged and that no template links once
// -fix has edited the layout, when doctor read every template, then
// the edited files.
func (findings *report) upgradeChanges() []vendoredFile {
	var changes []vendoredFile
	for _, file := range findings.retired {
		if file.state == retiredUnchanged && !findings.linked[file.name] &&
			!findings.unread {
			changes = append(changes, vendoredFile{name: file.name,
				path: file.path, remove: true})
		}
	}
	return append(changes, findings.edits...)
}

// printUpgradeAdvice says which files -fix edits, and which lines it
// leaves.
func (findings *report) printUpgradeAdvice(output io.Writer) {
	findings.printIcons(output)
	for _, file := range findings.edits {
		fmt.Fprintf(output, "%s: %s\n\n", rel(findings.dir, file.path),
			findings.upgradeNote(file))
	}
	for _, line := range findings.advice {
		fmt.Fprintf(output, "%s\n\n", line)
	}
}
