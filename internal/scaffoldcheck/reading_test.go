package scaffoldcheck

import (
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// What an agent read to learn a new app's shape before the readable-code
// design's step 4 (0fef47c6): the bytes of every file outside gen/ and
// static/, and of AGENTS.md alone; and the share of the total that must
// go. Plain loses a quarter. --auth=magic loses 19%: that is what the
// prose cuts reach, and the rest of its bytes are sign-in code, not
// prose. Neither total may grow again: Task 4's manifest recipe pays for
// any bytes it adds by trimming elsewhere.
//
// migrationCheck is the first allowance on top of the cut: the migration
// check moved from the Makefile into the app's own test,
// migrations_test.go (scaffold-shapes spec §4.2 item 3), which adds 549
// bytes to either app. Each allowance is the part of those 549 that did
// not fit under the old limit, and no more.
//
// defaultSignin is the second: the default sign-in (default-signin
// branch) gives --auth=magic's app a passkey, an authenticator app and
// a passphrase through signin, which adds 3,934 bytes, magicapp being
// exactly at its limit before: signin.New, the sweep and the page that
// draws every signin View in auth.go (1,305), the chooser, offer and
// account-page tests in signin_test.go (1,945), and the schemas, gate,
// Sign-in options links and AGENTS.md line elsewhere (684). The final
// review added 1,118 more: with no instance key the app leaves the
// authenticator off and says so, and a test checks it, while the
// tests' TestMain sets a key (5,052 in all). The sign-in page's head
// line, signin-view-head loading the passkey probe that shows the door
// before the first paint (discussion #433), is 104 bytes, of which 99
// went over: 5,151.
//
// lintGate is the third: make ci gained go fix and golangci-lint
// (bench/agent/results/lint-sweep-groomer.md), with both apps at their
// limits. .golangci.yml (491), the two lanes in the Makefile and their
// ci.d steps (462), AGENTS.md naming them (100), and the scaffold's own
// tests passing them (191: closeAll's error checked, a strings.Builder
// for go fix): 1,244. magicapp's TestMain also checks os.Setenv (40).
//
// auditCheck is the fourth: every table says whose data it holds
// (audit spec §1), and the app checks that in its own test, as it does
// the migration check. audit_test.go (286), the notes table's
// declaration in migrations.go (84) and the manifest recipe declaring
// its generated table (39): 409, with both apps at their limits.
// magicapp's notes gain an owner holding the session subject, so its
// declaration says Personal, owned by that column and erased with the
// row: 76 more, 485. Saying ownerOf holds the subject, not the address,
// cost no bytes: its comment was trimmed to pay for it.
//
// headEarly is the fifth: every shell gained a head-early block before
// its stylesheets, so the sign-in page's passkey probe never waits for
// them (discussion #437: the frame drawn after it moved the card). Each
// layout copy grows 102 bytes, the block (32) and a one-line comment on
// why it sits there (70); what it is for is in the docs. plainapp has
// one copy, magicapp two (layout.html and stage.html) and its sign-in
// page's define "head-early" (6): 102 and 210, with both apps 8 bytes
// under their limits, so 94 and 202 went over.
//
// connectors is the sixth: every app mounts /api/v1/mcp, and an agent
// porting an app with no sign-in put a secret in the MCP URL so that
// claude.ai could connect, because nothing in the app said connectors
// take OAuth and OAuth takes sign-in. AGENTS.md's Growing section now
// says so in one bullet, with the clients and why a URL leaks (230),
// and plainapp's sign-in pointer names skill/add-signin.md, the recipe
// for an app with none (4). magicapp's AGENTS.md sits at its own cap,
// so its bullet is shorter and omits the sign-in it already has (147).
// Both apps were at their limits: 234 and 147.
//
// dataSheets is the seventh: every shell links Fiesta's data.css on a
// page that shows a data table or a chart, after its theme
// (data-partials), with one line of 85 bytes and no comment: what it is
// for is in the docs. plainapp has one layout copy and magicapp two,
// both at their limits: 85 and 170.
//
// releaseCheck is the ninth: a git tag name can hold $( ) or a
// backtick, and the Makefile pasted git describe's output into release's
// shell lines, so a hostile tag ran on the machine that deploys (2026-12
// security review, F093). The Makefile now exports VERSION to release
// and version-check and reads "$$VERSION", with a one-line comment on
// why, and version-check refuses any character but letters, digits and
// . _ + - with a two-line message: 345 bytes, both apps at their limits.
// Review added 80: a VERSION passed on the command line or in the
// environment is taken literally ($(value)), or make would run a
// $(shell) in it before version-check saw it.
//
// proxyHops is the tenth: behind a proxy of the operator's own, one
// visitor could pause sign-in for everyone, and only editing code could
// stop it (security review A003). auth.go reads the number of proxies
// from a variable and gives it to auth and signin (705), and a test
// shows a second visitor keeps their budget (1,057): 1,762. On its
// own branch magicapp had 4 bytes of slack, so it counted 1,758; the
// fresh mint spent the same slack, so together it is the whole 1,762.
// plainapp has no sign-in.
//
// freshMint is the eleventh: sessions.Fresh no longer counts a session
// with no AuthTime (2026-12 security review), so api_test.go's minted
// session says it was signed in now: the time import and a wrapped
// line, 28 bytes in each app, both at their limits.
//
// adminCheck is the twelfth: a resource with no scope is for admins.
// api.go's authorize refuses anyone else and isAdmin reads the
// <APP>_ADMINS list, trimming each address (711), and the manifest
// recipe mounts the screens behind the session guard, names the admins,
// makes the perf test's client one, and sends an app with no sign-in
// to add it (387). AGENTS.md's bullet on authorize was reworded a byte
// shorter: 1,093 on its own branch. plainapp was at its limit once the
// release-check, proxy-hops and fresh-mint allowances landed, so 1,097
// went over (the 4 bytes of slack it had there are gone); magicapp
// still had 718 bytes of room, so 375 went over. The copy review of
// the recipe's admin lines added 21 bytes to each app's README: 1,118
// and 396. The A7 fixes then spent 311 bytes of magicapp's room on
// their own branch (the live hub's viewer and the hop count's trim),
// so merged with them 707 went over.
//
// advisoryWeight is the thirteenth: page weight became advice unless an
// app opts in, and AGENTS.md says so in one sentence, since an agent
// that sees the perf lane's summary needs to know what makes it fail.
// Paul chose to raise the limit rather than leave the sentence out
// (2026-11-24). plainapp was 4 bytes under its limit and magicapp 12,
// so 159 and 151 went over. AGENTS.md's own limit gets the same.
//
// siteHead is the fourteenth: every shell writes the app's icon,
// description and link-preview tags through the site-head partial
// (app-head design), and an untitled page says the app's name. A layout
// copy gains the call (27) and the name (25), and layout.html's comment
// on its head slot no longer offers it for a favicon (11 back). The tags
// and their why are in the partial, which no app holds. plainapp has one
// copy and magicapp two, with stage.html, both at their limits: 41 and
// 93. The rest is what fills the tags: render.go's ui.Site and Origin
// (193), the origin guard in routes.go (90), AGENTS.md on when to ask
// for a logo (368), and a browser test that fetches every icon, the
// manifest and the card, each by its tag's role, at the root and under a
// base path (2,066), as a missing one shows only in someone else's chat:
// 2,717. magicapp's sign-in page previews as the app and shows its mark,
// in auth.go (494) and signin.html (164), and a test holds it to leaving
// out where the visitor was going (980): 4,355.
//
// signinBrand is the fifteenth: every new app went out with the sign-in
// page it was made with, because nothing in the app said to change it.
// AGENTS.md now does, in one bullet of 145 bytes. magicapp was at both
// its limits, so 140 went over; plainapp has no sign-in.
//
// look, the sixteenth, is one constant: lookPrompt.
var before = map[string]struct {
	total, agents, cutPercent, migrationCheck, defaultSignin,
	lintGate, auditCheck, headEarly, connectors, dataSheets,
	releaseCheck, proxyHops, freshMint, adminCheck,
	advisoryWeight, siteHead, signinBrand int
}{
	// plainapp was 41 bytes under its limit, so 508 of the 549 went over.
	"plainapp": {73438, 6536, 25, 508, 0, 1244, 409, 94, 234, 85, 425, 0,
		28, 1118, 159, 2758, 0},
	// magicapp was already 495 bytes under its limit, so only 54 of the
	// 549 went over.
	"magicapp": {91400, 7360, 19, 54, 5151, 1284, 485, 202, 147, 170,
		425, 1762, 28, 707, 151, 4448, 140},
}

// securityLog and securityPrompt are the eighth allowance, for the
// security review (skill/security.md). Every app starts with
// .rastrillo/security-reviews.txt, whose comment header says what a
// line holds and what resets the clock (459 bytes), so that
// `rastrillo security` has a log to read. AGENTS.md gains a section of
// 640 bytes telling the agent to run the command at the start of a
// session and offer a review, with the triggers and the 90 days, since
// the command sees only dates and versions, `make security` runs the
// app's pinned Rastrillo (a PATH copy may predate it), and nothing else
// reaches an agent that has not read the topic. Both apps were at their
// limits.
const (
	securityLog    = 459
	securityPrompt = 640
)

// siteHeadPrompt is siteHead's part of AGENTS.md's own limit: its section
// on the name and logo is 368 bytes, and plainapp had 34 to spare.
const siteHeadPrompt = 334

// lookPrompt is the sixteenth allowance: new apps went out in the shipped
// theme because nothing in them said to choose a look. AGENTS.md now has
// two sentences, 145 bytes, sending the agent to skill/look.md and to the
// app's own DESIGN.md. Both apps were at their limits.
const lookPrompt = 145

// weightGrammar is the rest of the thirteenth: .rastrillo/budgets.txt's
// header lists the records it takes, and left out weight, the one a
// developer opens the file to add. Both apps were at their limits.
const weightGrammar = 118

// iconGrowth is the code, not prose, that Fiesta 1.4.0's icons added to
// every app's icons/icons.go (605e2239): sun, moon and monitor for the
// scheme control, chevron-left for the up link. Every set covers every
// slug, so no shell drops one. plainapp went from 55,077 to 56,328
// bytes and magicapp from 73,578 to 74,829.
//
// The eight editor icons must also ship in every set or adding a rich
// field to an app can leave toolbar buttons blank. The generated
// icons/icons.go grows from 5,014 to 7,521 bytes in both variants.
const iconGrowth = 1251 + 2507

// main.go exited on each error, which skipped database.Close. Building
// the app apart, in a function that returns its errors, takes 466 bytes
// in both variants.
const closeOnError = 466

// The shape is read in fewer bytes than before, and AGENTS.md grows by
// at most 1,000 to hold the guidance that left the comments.
func TestNewAppsReadInFewerBytes(t *testing.T) {
	t.Parallel()
	for _, variant := range variants {
		directory := newApp(t, variant.name, variant.flags...)
		was := before[variant.name]
		total := bytesToRead(t, directory)
		limit := was.total*(100-was.cutPercent)/100 + iconGrowth +
			closeOnError +
			securityLog + securityPrompt + weightGrammar + lookPrompt +
			was.migrationCheck + was.defaultSignin + was.lintGate +
			was.auditCheck + was.headEarly + was.connectors +
			was.dataSheets + was.releaseCheck + was.proxyHops +
			was.freshMint + was.adminCheck + was.advisoryWeight +
			was.siteHead + was.signinBrand
		if total > limit {
			t.Errorf("%s: %d bytes outside gen/ and static/, over %d, "+
				"%d%% less than %d, %d for the migration check, %d "+
				"for the default sign-in, %d for the lint gate, %d "+
				"for the audit check, %d for head-early, %d for "+
				"connectors, %d for data.css, %d for the release "+
				"check, %d for proxy hops, %d for the fresh mint, "+
				"%d for the admin check, %d for advisory weight, "+
				"%d for the site head and %d for the sign-in brand",
				variant.name, total, limit, was.cutPercent, was.total,
				was.migrationCheck, was.defaultSignin, was.lintGate,
				was.auditCheck, was.headEarly, was.connectors,
				was.dataSheets, was.releaseCheck, was.proxyHops,
				was.freshMint, was.adminCheck, was.advisoryWeight,
				was.siteHead, was.signinBrand)
		}
		agents := len(readFile(t, filepath.Join(directory, "AGENTS.md")))
		limit = was.agents + 1000 + securityPrompt + was.advisoryWeight +
			siteHeadPrompt + was.signinBrand + lookPrompt
		if agents > limit {
			t.Errorf("%s: AGENTS.md is %d bytes, over %d", variant.name,
				agents, limit)
		}
	}
}

// bytesToRead adds up every file rastrillo new wrote outside gen/ and
// static/.
func bytesToRead(t *testing.T, root string) int {
	t.Helper()
	total := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry,
		err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (entry.Name() == "static" ||
			path == filepath.Join(root, "gen")) {
			return filepath.SkipDir
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		total += int(info.Size())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return total
}

// The instructions an agent cannot work without survive the cut: where a
// subsystem's schema goes, scoping owned rows, writing a migration, the
// gates, raising Go for a security release, that connectors take OAuth
// and sign-in, never a secret in the URL, and where a look comes from.
func TestAgentsMDKeepsTheEssentialInstructions(t *testing.T) {
	t.Parallel()
	owned := map[string]string{
		"plainapp": "`scope.Owned`", "magicapp": "`app.owned(request)`",
	}
	// The signed-in app has sign-in, so its line need not ask for it.
	oauth := map[string]string{
		"plainapp": "through OAuth (`skill/mcp.md`), which needs sign-in",
		"magicapp": "via OAuth: `skill/mcp.md`",
	}
	for _, variant := range variants {
		directory := newApp(t, variant.name, variant.flags...)
		agents := strings.Join(strings.Fields(readFile(t,
			filepath.Join(directory, "AGENTS.md"))), " ")
		for _, want := range []string{
			"`BootSchema`", "never in `Schema`", owned[variant.name],
			"rastrillo migration generate", "rastrillo migration new",
			"Never edit a migration that has shipped",
			"`make ci`", "`make code`", "`make routes`", "`make csp`",
			"Raise the Makefile's `GOTOOLCHAIN` with each Go security",
			"Claude Code, Codex, claude.ai and ChatGPT", oauth[variant.name],
			"Never put a secret in",
			"Read `skill/look.md` before you style a page",
			"If there is a `DESIGN.md`, follow it",
		} {
			if !strings.Contains(agents, want) {
				t.Errorf("%s: AGENTS.md lost %q", variant.name, want)
			}
		}
		// Its sign-in keeps no *sessions.Sessions for the token page.
		if variant.name == "magicapp" &&
			strings.Contains(agents, "app.tokens.Mount") {
			t.Errorf("magicapp: AGENTS.md says to mount the token page")
		}
	}
}

// skillCode is how AGENTS.md names the code topic: in the module this app
// builds against, never another copy.
const skillCode = "$(go list -m -f '{{.Dir}}' " +
	"amadan.net/rastrillo/rastrillo)/skill/code.md"

// AGENTS.md's Code section says what SKILL.md's "Write code that reads
// like a sentence" says: the four limits word for word, the seven rules
// each starting as SKILL.md's does, and a pointer at skill/code.md.
func TestAgentsMDStatesTheCodeRules(t *testing.T) {
	t.Parallel()
	skill := strings.Join(strings.Fields(section(readFile(t,
		filepath.Join(repositoryRoot(), "SKILL.md")),
		"## Write code that reads like a sentence")), " ")
	directory := newApp(t, "plainapp")
	code := section(readFile(t, filepath.Join(directory, "AGENTS.md")),
		"## Code")
	limits, rules := itemsOf(code)
	if len(limits) != 4 || len(rules) != 7 {
		t.Fatalf("AGENTS.md's Code section has %d limits and %d rules, "+
			"want 4 and 7:\n%s", len(limits), len(rules), code)
	}
	// A limit is its numbers, so each is compared whole; a rule by the
	// claim it opens with, so its example may differ.
	for _, limit := range limits {
		if !strings.Contains(skill, limit) {
			t.Errorf("SKILL.md does not state the limit %q", limit)
		}
	}
	for _, rule := range rules {
		if opening := openingOf(rule); !strings.Contains(skill, opening) {
			t.Errorf("SKILL.md does not say %q, as AGENTS.md does", opening)
		}
	}
	if !strings.Contains(code, skillCode) {
		t.Errorf("the Code section does not point at %s:\n%s", skillCode,
			code)
	}
}

// section is the text under heading, up to the next heading of its level.
func section(document, heading string) string {
	_, after, found := strings.Cut(document, "\n"+heading+"\n")
	if !found {
		return ""
	}
	body, _, _ := strings.Cut(after, "\n## ")
	return body
}

var numbered = regexp.MustCompile(`^\d+\. `)

// itemsOf is a section's bullets and numbered items, each joined onto one
// line however it wraps.
func itemsOf(text string) (bullets, numberedItems []string) {
	var current *[]string
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(line, "- "):
			bullets = append(bullets, line[2:])
			current = &bullets
		case numbered.MatchString(line):
			numberedItems = append(numberedItems,
				numbered.ReplaceAllString(line, ""))
			current = &numberedItems
		case strings.HasPrefix(line, "  ") && current != nil:
			(*current)[len(*current)-1] += " " + strings.TrimSpace(line)
		default:
			current = nil
		}
	}
	return bullets, numberedItems
}

// openingOf is an item up to its first comma, colon, semicolon or bracket:
// the claim itself, before any example.
func openingOf(item string) string {
	if cut := strings.IndexAny(item, ",:;("); cut > 0 {
		return strings.TrimSpace(item[:cut])
	}
	return strings.TrimSuffix(item, ".")
}
