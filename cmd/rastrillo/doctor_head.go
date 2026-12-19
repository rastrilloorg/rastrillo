package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"amadan.net/rastrillo/rastrillo/internal/mark"
)

// The lines doctor prints about an app's icons, its settings and the
// site-head partial, which writes both into every page. They are
// user-facing copy, so a change goes through the copy review.
const (
	doctorHeadUpgrade = `rastrillo doctor -fix adds site-head, which ` +
		`writes the icon, colour and link-preview tags, and gives a ` +
		`page with no title the app's name.`
	doctorHeadCode = `rastrillo doctor -fix changes this file so that ` +
		`site-head knows the app's name, description and public address.`
	doctorHeadSignin = `rastrillo doctor -fix makes a link to a page ` +
		`behind sign-in preview as the app.`
	doctorEditedHead   = "icon, colour and link-preview tags"
	doctorEditedCode   = "the app's name and address for site-head"
	doctorEditedSignin = "a link behind sign-in previews as the app"
	doctorIconsMissing = `rastrillo doctor -fix draws the missing %s ` +
		`from the app's name.`
	doctorDrew         = "Drew %s from the app's name."
	doctorHeadLineLeft = `This layout has no site-head, which writes the ` +
		`icon, colour and link-preview tags, and rastrillo doctor -fix ` +
		`cannot tell where to add it. Add {{template "site-head" .}} ` +
		`after the viewport meta tag, outside any if, with or ` +
		`range block.`
	doctorHeadUnread = `rastrillo doctor -fix cannot add site-head here ` +
		`because it cannot read %s. That file may use a name site-head ` +
		`needs.`
	doctorHeadRename = `The name "%s" now belongs to Rastrillo: its ` +
		`site-head partial writes the icon, colour and link-preview ` +
		`tags. Rename yours, then run rastrillo doctor -fix to add ` +
		`site-head to the layout.`
	doctorHeadFunc = `This may be a template func called siteHead. That ` +
		`name now belongs to Rastrillo's site-head partial, which writes ` +
		`the icon, colour and link-preview tags. If it is, rename it, ` +
		`then run rastrillo doctor -fix. If it is not, add {{template ` +
		`"site-head" .}} to the layout by hand, after the viewport meta tag.`
	doctorHeadNames = `rastrillo doctor -fix does not add site-head here, ` +
		`because %s defines "%s", a name site-head reads. If that is ` +
		`there for site-head, add {{template "site-head" .}} after the ` +
		`viewport meta tag. If it is not, rename it, then run rastrillo ` +
		`doctor -fix.`
	doctorHeadOldModule = `This app's Rastrillo module has no site-head ` +
		`partial, or doctor cannot find it. Upgrade the module, run go ` +
		`mod download, then run rastrillo doctor again.`
	doctorHeadOldWorkspace = `The Rastrillo module that go.work selects ` +
		`has no site-head partial, or doctor cannot find it. Update ` +
		`that module, then run rastrillo doctor again.`
	doctorHeadPreview = `This app writes link-preview tags of its own, so ` +
		`rastrillo doctor -fix does not add site-head here: a chat app ` +
		`would read site-head's tags first. Change each tag that doctor ` +
		`lists, then add {{template "site-head" .}} after the viewport ` +
		`meta tag, outside any if, with or range block.`
	doctorPreviewBlock = `site-head writes this tag from a block called ` +
		`"%s". Define that block with the text this tag should have, ` +
		`then delete the tag. "Icons and link previews" in the ` +
		`templates guide shows what each block takes.`
	doctorPreviewOwn  = `site-head writes this tag itself. Delete this one.`
	doctorPreviewKeep = `site-head does not write this tag, so it can stay.`
	doctorPreviewType = `site-head always writes og:type as "website". ` +
		`Delete this tag if that suits the page. If it does not, do not ` +
		`add site-head.`
	doctorSigninShares = `A link to a page behind sign-in previews as this ` +
		`page. To have it preview as the app, add %s to this file.`
	doctorTagTwice = `site-head writes this tag too, so a page with ` +
		`both has two. site-head takes its tags from ui.Site, from the ` +
		`blocks a page defines, such as "description", and from the ` +
		`files in static/. Put yours there, then delete this one.`
	doctorIconTwice = `site-head links the app's icon too, so a page ` +
		`with both has two. To keep this icon, run rastrillo brand ` +
		`--logo with it. Then delete this link.`
	doctorIconInPage = `If this page is drawn with the app's layout, it ` +
		`has two icons, because site-head links one too. To keep this ` +
		`icon, run rastrillo brand --logo with it. Then delete this ` +
		`link. If the page has a head of its own, as an email may, ` +
		`leave the link.`
	drawnMark = "uses the drawn mark; if this app is for a real " +
		"organisation or product, ask for its logo and run " +
		"`rastrillo brand --logo`."
	stockDescription = "Site.Description is still the placeholder; if " +
		"this app is for a real organisation or product, ask for a " +
		"description and put it here."
	doctorPlainIcon = `The favicon is inline in this file. To change it, ` +
		`replace the favicon constant by hand.`
	doctorPlainNoIcon = `This page has no icon and no description. ` +
		`rastrillo new --scaffold bare --design-system=false writes an ` +
		`app.go with both: make one elsewhere and copy its head.`
)

// lastWithoutSiteHead is the newest release whose ui has no site-head. A
// layout that calls a partial its module lacks does not parse.
const lastWithoutSiteHead = "v0.58.0"

// headFiles are the files under static/ that site-head links.
var headFiles = []string{mark.FaviconSVG, mark.FaviconICO,
	mark.TouchIcon, mark.Icon192, mark.Icon512, mark.Card, mark.Manifest}

// headUpgrade is what doctor found that bringing the app's head up to a
// new app's changes: the icons to draw, what each edit is for, by path,
// and the advice that holds once -fix has run. templates are the app's,
// by path, as the earlier checks read them, and unreadable the paths of
// those that could not be.
type headUpgrade struct {
	templates  map[string]string
	unreadable []string
	icons      []vendoredFile
	// draw draws every icon in the colours of a theme.css.
	draw      func(css []byte) (mark.Files, error)
	headNotes map[string]headNote
	afterFix  []string
}

// headNote is doctor's line about an edit, and -fix's once it is made.
type headNote struct{ before, done string }

// hasSiteHead reports whether the ui the app builds against has
// site-head. A release says so by its number. The number of a fork, or of
// a commit, does not, and a go.work can put another module in a release's
// place, so there doctor looks in the module itself.
func (findings *report) hasSiteHead() bool {
	directory := findings.replaced
	fork := directory[strings.LastIndex(directory, " ")+1:]
	switch {
	case findings.inWorkspace():
		directory = rastrilloDirectory(findings.dir)
	case directory == "" && !module.IsPseudoVersion(findings.appVersion):
		return semver.Compare(findings.appVersion, lastWithoutSiteHead) > 0
	case directory == "" || semver.IsValid(fork):
		directory = rastrilloDirectory(findings.dir)
	case !filepath.IsAbs(directory):
		directory = filepath.Join(findings.dir, directory)
	}
	if directory == "" {
		return false
	}
	partial, _ := os.ReadFile(filepath.Join(directory, "ui", "partials",
		"site-head.html"))
	trees, err := parseTemplate(string(partial))
	return err == nil && trees["site-head"] != nil
}

// inWorkspace reports whether a go.work may choose the app's modules. A
// go command that cannot say counts as one, since doctor then has to
// find the module to know.
func (findings *report) inWorkspace() bool {
	workspace, err := askGo(findings.dir, "env", "GOWORK")
	return err != nil || workspace != "" && workspace != "off"
}

// rastrilloDirectory is where the rastrillo the app at dir builds with
// is, or "" when it is not on this machine: doctor downloads nothing. go
// looks for a go.mod in the folders above too, and the module one of
// those builds with is not the app's.
func rastrilloDirectory(dir string) string {
	manifest, err := askGo(dir, "env", "GOMOD")
	if err != nil || !sameFile(manifest, filepath.Join(dir, "go.mod")) {
		return ""
	}
	found, _ := askGo(dir, "list", "-mod=readonly", "-m", "-f", "{{.Dir}}",
		rastrilloModule)
	return found
}

// askGo is what a go command run in dir prints, without the network.
func askGo(dir string, args ...string) (string, error) {
	command := exec.Command("go", args...)
	command.Dir = dir
	command.Env = append(os.Environ(), "GOPROXY=off")
	printed, err := command.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(printed)), nil
}

func sameFile(one, other string) bool {
	first, err := os.Stat(one)
	if err != nil {
		return false
	}
	second, err := os.Stat(other)
	return err == nil && os.SameFile(first, second)
}

// adviseOnHead finds what an app made before site-head needs to have the
// head a new app has.
func (findings *report) adviseOnHead(static string) {
	if !findings.hasSiteHead() {
		layouts := findings.layouts(filepath.Join(filepath.Dir(static),
			"templates"))
		if len(withoutSiteHead(layouts)) > 0 {
			findings.advice = append(findings.advice,
				findings.oldModuleAdvice())
		}
		return
	}
	findings.headNotes = map[string]headNote{}
	app := readAppCode(findings.dir, findings.module, static)
	findings.upgradeAppCode(app)
	findings.upgradeHeads(app)
	findings.adviseOnIcons(app, static)
	findings.adviseOnDescription(app)
}

func (findings *report) oldModuleAdvice() string {
	if findings.inWorkspace() {
		return doctorHeadOldWorkspace
	}
	return doctorHeadOldModule
}

// editHead records an edit, on top of any an earlier step made to the
// same file, so that each step's note is kept.
func (findings *report) editHead(path, src, edited string, note headNote) {
	_, edit := findings.editedOrRead(path)
	if edit == nil {
		findings.edit(path, []byte(src), edited)
	} else {
		note = headNote{
			before: findings.upgradeNote(*edit) + " " + note.before,
			done:   findings.editedNote(*edit) + "; " + note.done,
		}
		edit.lib = []byte(edited)
	}
	findings.headNotes[path] = note
}

func (findings *report) adviseAt(path string, line int, advice string) {
	findings.advice = append(findings.advice, fmt.Sprintf("%s:%d: %s",
		rel(findings.dir, path), line, advice))
}

// adviseAtEdited is adviseAt for a line of the file as -fix would leave
// it: the number printed is the one the line has now.
func (findings *report) adviseAtEdited(path string, line int, advice string) {
	if src, edit := findings.editedOrRead(path); edit != nil {
		line = sameLine(src, string(edit.app), line)
	}
	findings.adviseAt(path, line, advice)
}

// sameLine is the number in before of the line edited has at line. An
// edit only adds lines or changes others, so of several alike it is the
// one with as many above it.
func sameLine(edited, before string, line int) int {
	lines := strings.Split(edited, "\n")
	text, alike := lines[line-1], 0
	for _, above := range lines[:line] {
		if above == text {
			alike++
		}
	}
	for index, candidate := range strings.Split(before, "\n") {
		if candidate == text {
			alike--
		}
		if alike == 0 {
			return index + 1
		}
	}
	return line
}

func (findings *report) adviseOn(path, advice string) {
	findings.advice = append(findings.advice,
		rel(findings.dir, path)+": "+advice)
}
