package main

import (
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"amadan.net/rastrillo/rastrillo/ui"
)

// layouts are the app's layout.html and stage.html, by path, as earlier
// steps left them: those beside its code, and any elsewhere that ui
// styles, which an email's layout does not.
func (findings *report) layouts(templates string) map[string]string {
	found := map[string]string{}
	for path := range findings.templates {
		name := filepath.Base(path)
		src, _ := findings.editedOrRead(path)
		if (name == "layout.html" || name == "stage.html") &&
			(filepath.Dir(path) == templates ||
				strings.Contains(src, "pageStylesheet")) {
			found[path] = src
		}
	}
	return found
}

// upgradeHeads adds site-head to all the layouts that lack it or to
// none, since a name one of them cannot have the others cannot either. A
// layout the app's code does not draw beside itself is only advised on:
// nothing shows that it has ui's partials.
func (findings *report) upgradeHeads(app *appCode) {
	templates := filepath.Join(app.code, "templates")
	layouts := findings.layouts(templates)
	lacking := withoutSiteHead(layouts)
	if findings.definesSiteHead() {
		lacking = slices.Sorted(maps.Keys(layouts))
	}
	blocked := len(lacking) > 0 && findings.adviseOnBlocks(app, templates,
		lacking, len(lacking) < len(layouts))
	complete := !blocked && len(findings.unreadable) == 0
	for _, path := range slices.Sorted(maps.Keys(layouts)) {
		switch {
		case !slices.Contains(lacking, path):
			findings.upgradeHeadOf(path, layouts[path])
		case len(findings.unreadable) > 0:
			findings.adviseOn(path, fmt.Sprintf(doctorHeadUnread,
				findings.unreadableNames()))
		case blocked:
		case !within(templates, path):
			findings.adviseOn(path, doctorHeadLineLeft)
		case !app.draws(path):
			findings.adviseOn(path, doctorHeadLineLeft)
			complete = false
		default:
			complete = findings.upgradeHeadOf(path, layouts[path]) &&
				complete
		}
	}
	if complete && len(layouts) > 0 {
		findings.adviseOnPageTags(templates, layouts)
	}
	findings.upgradeSigninPage(templates)
}

// adviseOnBlocks names what keeps site-head out of the layouts that lack
// it, and reports whether anything does. called is whether another layout
// has it.
func (findings *report) adviseOnBlocks(
	app *appCode, templates string, lacking []string, called bool,
) bool {
	clashes := findings.headClashes()
	findings.adviseOnClashes(clashes, lacking, called)
	funcs := findings.adviseOnSiteFuncs(app)
	previews := findings.adviseOnPreviews(templates, lacking)
	return len(clashes) > 0 || funcs || previews
}

func withoutSiteHead(layouts map[string]string) []string {
	var lacking []string
	for _, path := range slices.Sorted(maps.Keys(layouts)) {
		if !callsSiteHead(layouts[path]) {
			lacking = append(lacking, path)
		}
	}
	return lacking
}

func (findings *report) unreadableNames() string {
	var names []string
	for _, path := range findings.unreadable {
		names = append(names, rel(findings.dir, path))
	}
	return strings.Join(names, ", ")
}

// upgradeHeadOf reports whether the layout has site-head once it is done.
func (findings *report) upgradeHeadOf(path, src string) bool {
	edited, outcome := upgradeHead(src)
	switch outcome {
	case layoutUnrecognised:
		findings.adviseOn(path, doctorHeadLineLeft)
		return false
	case layoutEdited:
		findings.editHead(path, src, edited,
			headNote{doctorHeadUpgrade, doctorEditedHead})
	}
	findings.adviseOnTags(path, true)
	return true
}

// shellHead is the shells' own site-head call and title line, so an
// upgraded layout has what a new one has.
func shellHead() (call, title string) {
	shell, _ := ui.Layout("stage")
	for _, line := range strings.Split(string(shell), "\n") {
		if strings.Contains(line, `{{template "site-head"`) {
			call = line
		} else if strings.HasPrefix(line, "<title>") {
			title = line
		}
	}
	return call, title
}

// stockTitle is the shells' title line before site-head.
const stockTitle = `<title>{{block "title" .}}Hello{{end}}</title>`

var (
	viewportMeta = regexp.MustCompile(
		`^\s*<meta\s+name="viewport"[^>]*>\s*$`)
	siteHeadCall = regexp.MustCompile(
		"\\{\\{-?\\s*template\\s+[\"`]site-head[\"`]")
)

func callsSiteHead(src string) bool {
	return siteHeadCall.MatchString(blankComments(src))
}

// upgradeHead adds the shells' site-head line after a layout's one
// top-level viewport line, and gives it their title line in place of the
// one they had. A layout without that viewport line is left as it is.
func upgradeHead(src string) (string, layoutOutcome) {
	call, title := shellHead()
	lines := strings.Split(src, "\n")
	outside := strings.Split(blankComments(src), "\n")
	for index, line := range lines {
		if line == outside[index] && strings.TrimSpace(line) == stockTitle {
			lines[index] = strings.Replace(line, stockTitle, title, 1)
		}
	}
	if !callsSiteHead(src) {
		outside = strings.Split(blankComments(strings.Join(lines, "\n")),
			"\n")
		viewport := topLevelLine(lines, outside, viewportMeta)
		if viewport < 0 {
			return src, layoutUnrecognised
		}
		lines = slices.Insert(lines, viewport+1,
			call+lineEnding(lines[viewport]))
	}
	if edited := strings.Join(lines, "\n"); edited != src {
		return edited, layoutEdited
	}
	return src, layoutCurrent
}

// upgradeSigninPage gives the stock sign-in page the blocks that make it
// preview as the app. A page the app changed keeps what it shares, and is
// named if that is the title of a step and the page's own address.
func (findings *report) upgradeSigninPage(templates string) {
	stage, _ := findings.editedOrRead(filepath.Join(templates,
		"stage.html"))
	path := filepath.Join(templates, "signin.html")
	src, _ := findings.editedOrRead(path)
	if src == "" || !callsSiteHead(stage) {
		return
	}
	today := scaffoldFile("signin.html")
	stock, _, _ := strings.Cut(today, "{{/* A protected page")
	if src == stock {
		findings.editHead(path, src, today,
			headNote{doctorHeadSignin, doctorEditedSignin})
		return
	}
	trees, err := parseTemplate(src)
	if err != nil {
		return
	}
	// Only the missing ones: a template defined twice does not parse.
	var missing []string
	if trees["share-title"] == nil {
		missing = append(missing,
			`{{define "share-title"}}{{(siteHead).Name}}{{end}}`)
	}
	if trees["share-path"] == nil {
		missing = append(missing, `{{define "share-path"}}/{{end}}`)
	}
	if len(missing) > 0 {
		findings.adviseOn(path, fmt.Sprintf(doctorSigninShares,
			strings.Join(missing, " and ")))
	}
}
