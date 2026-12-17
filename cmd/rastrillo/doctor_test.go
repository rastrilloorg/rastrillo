package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"amadan.net/rastrillo/rastrillo/internal/localecheck"
	"amadan.net/rastrillo/rastrillo/ui"
)

// doctorApp writes the smallest tree doctor recognises as an app: a
// go.mod, an internal/<pkg>/static with the vendored files in it, and
// the pin test beside it. Hand-built rather than scaffolded so a test
// can put one thing out of place and change nothing else.
func doctorApp(t *testing.T, version, theme string) string {
	t.Helper()
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "go.mod"), fmt.Sprintf(
		"module demoapp\n\ngo 1.24\n\nrequire (\n\t%s %s\n\tgorm.io/gorm v1.31.2\n)\n",
		rastrilloModule, version))

	assets, ok := ui.VendoredAssets(theme)
	if !ok {
		t.Fatalf("unknown theme %q", theme)
	}
	for name, body := range assets {
		mustWrite(t, filepath.Join(dir, "internal", "demoapp", "static", name), string(body))
	}
	for _, name := range headFiles { // the app's own, so -fix draws none
		mustWrite(t, filepath.Join(dir, "internal", "demoapp", "static",
			name), "ours")
	}
	mustWrite(t, demoPin(dir), fmt.Sprintf(`package demoapp_test

func TestVendoredAssetsMatchTheLibrary(t *testing.T) {}

const vendoredTheme = %q

var vendoredIsMine = map[string]bool{
	// "tokens.css": true,
}
`, theme))
	return dir
}

// demoPin is doctorApp's pin, beside the code as rastrillo new writes it.
func demoPin(dir string) string {
	return filepath.Join(dir, "internal", "demoapp", "vendored_test.go")
}

// olderPin moves doctorApp's pin to internal/demoapptest, where an app
// made before the tests moved beside the code keeps it, and returns it.
func olderPin(t *testing.T, dir string) string {
	t.Helper()
	pin := filepath.Join(dir, "internal", "demoapptest", "vendored_test.go")
	if err := os.MkdirAll(filepath.Dir(pin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(demoPin(dir), pin); err != nil {
		t.Fatal(err)
	}
	return pin
}

func mustWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exitCode(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var ex exitError
	if errors.As(err, &ex) {
		return ex.code
	}
	t.Fatalf("not an exit error: %v", err)
	return -1
}

// TestDoctorIsCleanOnAFreshScaffold is the baseline claim: run against
// what `rastrillo new` just wrote, doctor finds nothing. Everything
// else in this file is a departure from this state, so if this is
// wrong every other result is meaningless.
func TestDoctorIsCleanOnAFreshScaffold(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := runNew([]string{"freshapp"}); err != nil {
		t.Fatalf("runNew: %v", err)
	}
	dir, err := filepath.Abs("freshapp")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatalf("diagnose: %v", err)
	}
	if rep.drifted() || rep.skewed() {
		t.Fatalf("a fresh scaffold is not clean:\n%s", printed(rep, false))
	}
	if rep.theme != "day" || rep.themeFrom != "pinned by the app" {
		t.Errorf("theme %q from %q, want day pinned by the app", rep.theme, rep.themeFrom)
	}
	if len(rep.files) != len(ui.VendoredNames()) {
		t.Errorf("reported %d files, the library vendors %d", len(rep.files), len(ui.VendoredNames()))
	}
	for _, f := range rep.files {
		if f.state != fileOK {
			t.Errorf("%s: state %v on a fresh scaffold", f.name, f.state)
		}
	}
}

// TestDoctorNamesTheDriftedFile: the whole value of the tool is saying
// WHICH file and HOW, so both are asserted rather than the exit code
// alone.
func TestDoctorNamesTheDriftedFile(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	path := filepath.Join(dir, "internal", "demoapp", "static", "core.css")
	mustWrite(t, path, "/* hand edit */\n"+string(ui.CoreCSS()))

	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatalf("diagnose: %v", err)
	}
	if !rep.drifted() {
		t.Fatal("an edited core.css is not reported as drift")
	}
	if got := exitCode(t, rep.exit()); got != exitDrift {
		t.Errorf("exit %d, want %d", got, exitDrift)
	}
	out := printed(rep, false)
	for _, want := range []string{"drift    core.css",
		"first difference at line 1", "/* hand edit */", "--fix"} {
		if !strings.Contains(out, want) {
			t.Errorf("report does not contain %q:\n%s", want, out)
		}
	}
	// And it must not implicate the files that are fine.
	if strings.Contains(out, "drift    select.js") {
		t.Errorf("an untouched file was reported as drift:\n%s", out)
	}
}

// TestDoctorFixReCopies closes the loop --fix exists for: after it, the
// same app is clean.
func TestDoctorFixReCopies(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	path := filepath.Join(dir, "internal", "demoapp", "static", "select.js")
	mustWrite(t, path, "// gone\n")

	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatalf("diagnose: %v", err)
	}
	var buf bytes.Buffer
	if err := rep.applyFix(&buf, false); err != nil {
		t.Fatalf("applyFix: %v", err)
	}
	if !strings.Contains(buf.String(), "re-copied") {
		t.Errorf("--fix did not say what it wrote:\n%s", buf.String())
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, ui.SelectJS()) {
		t.Fatal("select.js was not restored to the library copy")
	}
	again, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if again.drifted() {
		t.Fatalf("still drifted after --fix:\n%s", printed(again, false))
	}
}

// TestDoctorDoesNotCallAnAbsentFileDrift: the framework documents
// deleting datetime.js as a supported choice for an app with no date
// field, and examples/blog has never had the three scripts at all. An
// absent file gets a line saying the library ships it — not a failing
// exit code. --fix still adds it, because --fix is an explicit request.
func TestDoctorDoesNotCallAnAbsentFileDrift(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	path := filepath.Join(dir, "internal", "demoapp", "static", "datetime.js")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.drifted() {
		t.Fatalf("a deliberately deleted file was reported as drift:\n%s", printed(rep, false))
	}
	if got := exitCode(t, rep.exit()); got != 0 {
		t.Errorf("exit %d for an absent file, want 0", got)
	}
	out := printed(rep, false)
	for _, want := range []string{"absent   datetime.js", "not drift"} {
		if !strings.Contains(out, want) {
			t.Errorf("report does not contain %q:\n%s", want, out)
		}
	}
	var buf bytes.Buffer
	if err := rep.applyFix(&buf, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("--fix did not write the missing file: %v", err)
	}
}

// Deleting light.js is the documented way to turn the light off (spec
// C16): the doctor says the library ships it and does not call the app
// drifted; --fix, an explicit request, still adds it back.
func TestDoctorReportsADeletedLightJSAsAbsentNotDrift(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	path := filepath.Join(dir, "internal", "demoapp", "static", "light.js")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.drifted() {
		t.Fatalf("a deleted light.js was reported as drift:\n%s", printed(rep, false))
	}
	if got := exitCode(t, rep.exit()); got != 0 {
		t.Errorf("exit %d for an absent light.js, want 0", got)
	}
	out := printed(rep, false)
	for _, want := range []string{"absent   light.js", "not drift"} {
		if !strings.Contains(out, want) {
			t.Errorf("report does not contain %q:\n%s", want, out)
		}
	}
	var buf bytes.Buffer
	if err := rep.applyFix(&buf, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("--fix did not write the missing file: %v", err)
	}
}

// A deleted light.js that the app has named in vendoredIsMine is a
// removal, and doctor says so (#104 item 3). Calling it "a deliberate
// edit" told the reader to go and look at an edit that is not there;
// the pin leaves it alone either way, and only --force writes it back.
func TestDoctorSaysARecordedDeletionWasRemovedOnPurpose(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	pin := demoPin(dir)
	src, _ := os.ReadFile(pin)
	mustWrite(t, pin, strings.Replace(string(src), `// "tokens.css": true,`, `"light.js": true,`, 1))
	path := filepath.Join(dir, "internal", "demoapp", "static", "light.js")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.drifted() {
		t.Fatalf("a recorded removal was reported as drift:\n%s", printed(rep, false))
	}
	out := printed(rep, false)
	if !strings.Contains(out, "yours    light.js (removed on purpose, "+
		"recorded in internal/demoapp/vendored_test.go)") {
		t.Errorf("the report does not say light.js was removed on purpose:\n%s", out)
	}
	if strings.Contains(out, "deliberate edit") {
		t.Errorf("a removal is called an edit:\n%s", out)
	}
	var buf bytes.Buffer
	if err := rep.applyFix(&buf, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("--fix wrote back a file the app recorded as removed")
	}
	if !strings.Contains(buf.String(), "left alone  light.js (removed on purpose; --force overrides)") {
		t.Errorf("--fix did not say the file was removed on purpose:\n%s", buf.String())
	}
	buf.Reset()
	if err := rep.applyFix(&buf, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("--fix --force did not write the removed file: %v", err)
	}
	if !strings.Contains(buf.String(), "wrote       internal/demoapp/static/light.js (") || !strings.Contains(buf.String(), "was removed)") {
		t.Errorf("--force did not say it wrote the removed file back:\n%s", buf.String())
	}
}

// TestDoctorSeparatesSkewFromDrift is the trap the design turns on. An
// app on a different version has files that are correct for ITS
// version, and calling that damage is the failure mode that teaches
// people to ignore the tool.
func TestDoctorSeparatesSkewFromDrift(t *testing.T) {
	dir := doctorApp(t, "v0.0.1-not-this-one", "day")
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.skewed() {
		t.Fatal("a different required version is not reported as skew")
	}
	if got := exitCode(t, rep.exit()); got != exitSkew {
		t.Errorf("exit %d, want %d — skew must not be reported as drift", got, exitSkew)
	}
	out := printed(rep, false)
	// The mismatch is the headline: it is on the second line, above
	// every file.
	head := strings.Split(out, "\n")
	if len(head) < 3 || !strings.Contains(head[1], "v0.0.1-not-this-one") {
		t.Errorf("the version mismatch is not the headline:\n%s", out)
	}
	if !strings.Contains(out, "these differences are expected") {
		t.Errorf("the report does not frame the differences as expected:\n%s", out)
	}
}

// TestDoctorFixRefusesAcrossVersions: copying this binary's assets into
// an app that compiles against an older module creates the exact fault
// doctor detects, and then reports it clean. It must not do that
// without being told to twice.
func TestDoctorFixRefusesAcrossVersions(t *testing.T) {
	dir := doctorApp(t, "v0.0.1-not-this-one", "day")
	path := filepath.Join(dir, "internal", "demoapp", "static", "core.css")
	mustWrite(t, path, "/* an old version's core */\n")

	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	err = rep.applyFix(&buf, false)
	if got := exitCode(t, err); got != exitSkew {
		t.Fatalf("--fix across versions exited %d, want %d", got, exitSkew)
	}
	if !strings.Contains(buf.String(), "Refusing to --fix") {
		t.Errorf("--fix refused without saying so:\n%s", buf.String())
	}
	body, _ := os.ReadFile(path)
	if string(body) != "/* an old version's core */\n" {
		t.Fatal("--fix overwrote a file across a version mismatch")
	}

	// --force is the second telling.
	buf.Reset()
	if err := rep.applyFix(&buf, true); err != nil {
		t.Fatalf("--fix --force: %v", err)
	}
	body, _ = os.ReadFile(path)
	if !bytes.Equal(body, ui.CoreCSS()) {
		t.Fatal("--force did not re-copy")
	}
}

// premoveApp is doctorApp in the shape issue #52 measured on four
// Oficina apps: it requires the current module, and ALSO requires the
// pre-move path directly, which is where its ui import comes from. The
// current requirement is the part that makes the app look up to date.
func premoveApp(t *testing.T) string {
	t.Helper()
	dir := doctorApp(t, rastrilloVersion(), "day")
	mustWrite(t, filepath.Join(dir, "go.mod"), fmt.Sprintf(
		"module demoapp\n\ngo 1.24\n\nrequire (\n\t%s v0.23.0\n\t%s %s\n)\n",
		preMoveModule, rastrilloModule, rastrilloVersion()))
	return dir
}

// TestDoctorCatchesAnAppOnThePreMovePath is issue #52: five of six apps
// served a month-old stylesheet, and every check they had passed,
// because each one compared the app against the same frozen module. The
// report has to lead with the path, not with a file list that would be
// read as ordinary drift and "fixed" with --fix.
func TestDoctorCatchesAnAppOnThePreMovePath(t *testing.T) {
	dir := premoveApp(t)
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.preMove != "v0.23.0" {
		t.Fatalf("preMove = %q, want v0.23.0", rep.preMove)
	}
	if got := exitCode(t, rep.exit()); got != exitPreMove {
		t.Errorf("exit %d, want %d", got, exitPreMove)
	}
	out := printed(rep, false)
	head := strings.Split(out, "\n")
	if len(head) < 2 || !strings.Contains(head[1], preMoveModule) || !strings.Contains(head[1], "v0.23.0") {
		t.Errorf("the old path is not the headline:\n%s", out)
	}
	// The recipe is the feature: the obvious `go get ...@upgrade` fails
	// with an error that names no way out, so each step is asserted. An
	// untagged binary asks for @latest rather than naming its fallback
	// constant, which a checkout newer than the last tag has outgrown.
	target, tagged := rastrilloVersionTagged()
	if !tagged {
		target = "latest"
	}
	for _, want := range []string{
		"perl -pi -e 's#github\\.com/carlosframework/rastrillo#amadan.net/rastrillo/rastrillo#g'",
		"':(glob,exclude)**/go.mod' ':(glob,exclude)**/go.sum'",
		"go mod edit -droprequire=" + preMoveModule,
		"-tool=" + rastrilloModule + "/cmd/rastrillo",
		"go get " + rastrilloModule + "@" + target,
		"go mod tidy",
		"go tool rastrillo doctor --fix",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not contain %q:\n%s", want, out)
		}
	}
	// A file list here would compare against a module the app does not
	// build its ui from, which is the false comparison the report exists
	// to stop.
	for _, bad := range []string{"drift ", "files compared", "ok       ", "theme:"} {
		if strings.Contains(out, bad) {
			t.Errorf("the report compares files it cannot fairly compare (%q):\n%s", bad, out)
		}
	}
}

// TestDoctorFixRefusesOnThePreMovePath: re-copying current assets into
// an app whose ui comes from v0.23.0 is new CSS against old markup, and
// --force does not change that — the migration is the fix, and there is
// no reading of the situation in which the re-copy is what someone
// meant.
func TestDoctorFixRefusesOnThePreMovePath(t *testing.T) {
	dir := premoveApp(t)
	path := filepath.Join(dir, "internal", "demoapp", "static", "tokens.css")
	mustWrite(t, path, "/* v0.23.0's tokens */\n")
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, force := range []bool{false, true} {
		var buf bytes.Buffer
		if got := exitCode(t, rep.applyFix(&buf, force)); got != exitPreMove {
			t.Errorf("--fix (force %v) exited %d, want %d", force, got, exitPreMove)
		}
		if !strings.Contains(buf.String(), "Refusing to --fix") {
			t.Errorf("--fix (force %v) refused without saying so:\n%s", force, buf.String())
		}
	}
	if body, _ := os.ReadFile(path); string(body) != "/* v0.23.0's tokens */\n" {
		t.Fatal("--fix wrote into an app on the pre-move path")
	}
}

// TestDoctorNamesNestedModulesOnThePreMovePath: the rewrite reaches
// every file in the tree, nested modules included, and the go mod steps
// only fix the module they run in. Each nested module left out would be
// importing a path its own go.mod does not require.
func TestDoctorNamesNestedModulesOnThePreMovePath(t *testing.T) {
	dir := premoveApp(t)
	mustWrite(t, filepath.Join(dir, "tools", "seed", "go.mod"),
		"module seed\n\ngo 1.24\n\nrequire "+preMoveModule+" v0.23.0\n")
	mustWrite(t, filepath.Join(dir, "tools", "other", "go.mod"), "module other\n\ngo 1.24\n")
	mustWrite(t, filepath.Join(dir, "tools", "fork", "go.mod"),
		"module fork\n\ngo 1.24\n\nrequire "+preMoveModule+" v0.23.0\n\nreplace "+preMoveModule+" => ../../old\n")
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join("tools", "fork"), filepath.Join("tools", "seed")}
	if strings.Join(rep.preMoveNested, ",") != strings.Join(want, ",") {
		t.Fatalf("preMoveNested = %q, want %q", rep.preMoveNested, want)
	}
	if out := printed(rep, false); !strings.Contains(out, "Run the go mod steps in each: "+strings.Join(want, ", ")) {
		t.Errorf("the report does not name the nested module:\n%s", out)
	}
}

// TestDoctorPreMoveNeedsNothingVendored: the path is the finding, and an
// app with no static/ still imports a frozen ui. Failing with "nothing
// vendored to check" would hide the one thing worth saying.
func TestDoctorPreMoveNeedsNothingVendored(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "go.mod"),
		"module bare\n\ngo 1.24\n\nrequire "+preMoveModule+" v0.22.0\n")
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatalf("diagnose: %v", err)
	}
	if rep.preMove != "v0.22.0" {
		t.Errorf("preMove = %q, want v0.22.0", rep.preMove)
	}
}

// TestDoctorIgnoresAnIndirectPreMoveRequirement: an indirect requirement
// means a dependency imports the old path, not the app. The app's own
// ui is current, and sending it through a rewrite of imports it does
// not have would be a false positive, which this tool cannot afford.
// A replace is left alone for the same reason as skew: the app builds
// against something doctor cannot see into.
func TestDoctorIgnoresAnIndirectPreMoveRequirement(t *testing.T) {
	for name, extra := range map[string]string{
		"indirect":                            "require " + preMoveModule + " v0.23.0 // indirect\n",
		"indirect with reason":                "require (\n\t" + preMoveModule + " v0.23.0 // indirect; pulled in by an addon\n)\n",
		"replaced":                            "require " + preMoveModule + " v0.23.0\n\nreplace " + preMoveModule + " => ../old\n",
		"replaced at its version":             "require " + preMoveModule + " v0.23.0\n\nreplace " + preMoveModule + " v0.23.0 => ../old\n",
		"replaced, then an unrelated version": "require " + preMoveModule + " v0.23.0\n\nreplace (\n\t" + preMoveModule + " v0.23.0 => ../active\n\t" + preMoveModule + " v0.22.0 => ../inactive\n)\n",
		"an unrelated version, then replaced": "require " + preMoveModule + " v0.23.0\n\nreplace (\n\t" + preMoveModule + " v0.22.0 => ../inactive\n\t" + preMoveModule + " v0.23.0 => ../active\n)\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := doctorApp(t, rastrilloVersion(), "day")
			src, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
			mustWrite(t, filepath.Join(dir, "go.mod"), string(src)+"\n"+extra)
			rep, err := diagnose(dir, "")
			if err != nil {
				t.Fatal(err)
			}
			if rep.preMove != "" {
				t.Errorf("preMove = %q for an %s requirement", rep.preMove, name)
			}
		})
	}
}

// TestDoctorReadsThePreMoveRequirementAsGoDoes: every spelling here is
// one the go command accepts as a direct requirement, and each one the
// check missed would send a frozen app to a clean report and a --fix
// that writes new CSS over it.
func TestDoctorReadsThePreMoveRequirementAsGoDoes(t *testing.T) {
	for name, gomod := range map[string]string{
		"a comment mentioning indirect": "require " + preMoveModule + " v0.23.0 // was indirect until the ui import\n",
		"a tab after require":           "require\t" + preMoveModule + " v0.23.0\n",
		"a quoted path":                 "require \"" + preMoveModule + "\" v0.23.0\n",
		"a quoted path in a block":      "require (\n\t\"" + preMoveModule + "\" v0.23.0\n)\n",
		"a replace for another version": "require " + preMoveModule + " v0.23.0\n\nreplace " + preMoveModule + " v0.22.0 => ../old\n",
		"require( with no space":        "require(\n\t" + preMoveModule + " v0.23.0\n)\n",
		"indirect; with nothing after":  "require " + preMoveModule + " v0.23.0 // indirect;\n",
		"indirect;word, no space":       "require " + preMoveModule + " v0.23.0 // indirect;was direct\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			mustWrite(t, filepath.Join(dir, "go.mod"), "module bare\n\ngo 1.24\n\n"+gomod)
			rep, err := diagnose(dir, "")
			if err != nil {
				t.Fatalf("diagnose: %v", err)
			}
			if rep.preMove != "v0.23.0" {
				t.Errorf("preMove = %q, want v0.23.0", rep.preMove)
			}
		})
	}
}

// TestDoctorLeavesADeliberateEditAlone: a file the app recorded as its
// own is not drift and is not overwritten. This is the whole reason
// vendoredIsMine exists.
func TestDoctorLeavesADeliberateEditAlone(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	pin := demoPin(dir)
	src, _ := os.ReadFile(pin)
	mustWrite(t, pin, strings.Replace(string(src), `// "tokens.css": true,`,
		`"core.css": true,`, 1))
	path := filepath.Join(dir, "internal", "demoapp", "static", "core.css")
	mustWrite(t, path, "/* mine, on purpose */\n")

	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.drifted() {
		t.Fatalf("a recorded deliberate edit was reported as drift:\n%s", printed(rep, false))
	}
	var buf bytes.Buffer
	if err := rep.applyFix(&buf, false); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(path)
	if string(body) != "/* mine, on purpose */\n" {
		t.Fatal("--fix overwrote a file the app recorded as a deliberate edit")
	}
	if !strings.Contains(buf.String(), "left alone  core.css") {
		t.Errorf("--fix did not say it left the file alone:\n%s", buf.String())
	}
}

// TestDoctorReadsTheOlderPinShape: apps scaffolded before vendoredIsMine
// recorded a deliberate edit by DELETING the file's line from the pin's
// map literal. They followed the instruction they were given, and
// doctor must read it — otherwise its first act on an older app is to
// report that app's own decisions as damage.
func TestDoctorReadsTheOlderPinShape(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	mustWrite(t, olderPin(t, dir), `package demoapptest

func TestVendoredAssetsMatchTheLibrary(t *testing.T) {
	const vendoredTheme = "day"
	for name, lib := range map[string][]byte{
		"theme.css":    themeCSS,
		"rastrillo.js": ui.ShimJS(),
		"select.js":    ui.SelectJS(),
		"datetime.js":  ui.DatetimeJS(),
	} {
	}
}
`)
	mustWrite(t, filepath.Join(dir, "internal", "demoapp", "static",
		"core.css"), "/* ours since 2025 */\n")

	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.drifted() {
		t.Fatalf("a deleted pin line was not read as a deliberate edit:\n%s", printed(rep, false))
	}
}

// TestDoctorDoesNotGuessAtACustomTheme is the false-positive rule made
// mechanical. A hand-written theme matches nothing shipped, and
// choosing the closest one to diff against would report an app's own
// design as damage.
func TestDoctorDoesNotGuessAtACustomTheme(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	// No pin file, so there is nothing to say which theme it should be.
	if err := os.Remove(demoPin(dir)); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, "internal", "demoapp", "static", "theme.css"),
		":root { --rst-bg: hotpink; }\n")

	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.drifted() {
		t.Fatalf("a custom theme was reported as drift:\n%s", printed(rep, false))
	}
	out := printed(rep, false)
	if !strings.Contains(out, "custom or drifted") {
		t.Errorf("the report does not say custom or drifted:\n%s", out)
	}
	// And --fix must not replace it with a guess.
	var buf bytes.Buffer
	if err := rep.applyFix(&buf, true); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(filepath.Join(dir, "internal", "demoapp", "static", "theme.css"))
	if string(body) != ":root { --rst-bg: hotpink; }\n" {
		t.Fatal("--fix --force replaced a custom theme with a guess")
	}
}

// TestDoctorMatchesAThemeByContent: an app with no pin file, running a
// shipped theme unedited, gets told which one it is rather than
// "custom".
func TestDoctorMatchesAThemeByContent(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "signal")
	if err := os.Remove(demoPin(dir)); err != nil {
		t.Fatal(err)
	}
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.theme != "signal" || rep.themeFrom != "matched by content" {
		t.Fatalf("theme %q from %q, want signal matched by content", rep.theme, rep.themeFrom)
	}
	if rep.drifted() {
		t.Fatalf("an unedited signal app is not clean:\n%s", printed(rep, false))
	}
}

// TestDoctorThemeFlagOverridesThePin: the escape hatch for an app that
// swapped its theme and did not update the pin.
func TestDoctorThemeFlagOverridesThePin(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "plain")
	// The pin says plain; the flag says the truth is elsewhere.
	rep, err := diagnose(dir, "signal")
	if err != nil {
		t.Fatal(err)
	}
	if rep.theme != "signal" || rep.themeFrom != "--theme" {
		t.Fatalf("theme %q from %q, want signal from --theme", rep.theme, rep.themeFrom)
	}
	if !rep.drifted() {
		t.Fatal("a plain theme compared against signal is not reported as differing")
	}
}

// TestDoctorFindsARootStaticDirectory: examples/blog and apps that
// predate the internal/<pkg>/static layout keep their vendored files at
// the root, and doctor is for exactly those apps.
func TestDoctorFindsARootStaticDirectory(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "go.mod"),
		fmt.Sprintf("module oldapp\n\ngo 1.24\n\nrequire %s %s\n", rastrilloModule, rastrilloVersion()))
	mustWrite(t, filepath.Join(dir, "static/core.css"), string(ui.CoreCSS()))

	rep, err := diagnose(dir, "day")
	if err != nil {
		t.Fatalf("diagnose: %v", err)
	}
	if rep.staticDir != "static" {
		t.Fatalf("static dir %q, want static", rep.staticDir)
	}
	// The files it does not have are absences, not findings — but
	// core.css, the one that matters, is clean.
	for _, f := range rep.files {
		if f.name == "core.css" && f.state != fileOK {
			t.Errorf("core.css: state %v, want ok", f.state)
		}
	}
}

// TestDoctorSaysWhatIsTrueOfAnAppWithNothingVendored: the failure has
// to name what it looked for, because "no" without a reason sends
// someone hunting through their own directory layout — and it must not
// doubt the app. examples/notes is manifest-shaped, has no static/ at
// all, and is a perfectly real rastrillo app; the honest answer there
// is "nothing to compare", not "is this a rastrillo app?".
func TestDoctorSaysWhatIsTrueOfAnAppWithNothingVendored(t *testing.T) {
	dir := t.TempDir()
	if _, err := diagnose(dir, ""); err == nil {
		t.Fatal("diagnose accepted a directory with no go.mod")
	}
	mustWrite(t, filepath.Join(dir, "go.mod"), "module bare\n\ngo 1.24\n")
	// No templates either is an app without a design system, which is
	// not an error (TestDoctorChecksAPlainBareApp). Templates with
	// nothing vendored are pages linking files that are not there.
	if rep, err := diagnose(dir, ""); err != nil || !rep.noDesign {
		t.Fatalf("diagnose on a module with no design system: %v, %+v",
			err, rep)
	}
	mustWrite(t, filepath.Join(dir, "internal", "bare", "templates",
		"layout.html"), "<!doctype html>")
	_, err := diagnose(dir, "")
	if err == nil {
		t.Fatal("diagnose accepted a module with nothing vendored in it")
	}
	if !strings.Contains(err.Error(), "nothing vendored to check") {
		t.Errorf("error %v, want one saying there is nothing to compare", err)
	}
	for _, want := range []string{"core.css", "internal", "static"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %v does not name %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "a rastrillo app?") {
		t.Errorf("the error doubts the app rather than reporting the state: %v", err)
	}
}

// An older app keeps static/ and templates/ at the root, which
// findStaticDir also looks in. Its layout with the vendored files gone
// is a broken app, not one without a design system, so it stays the
// error and --fix does not quietly succeed.
func TestDoctorRootLayoutWithNothingVendoredIsAnError(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "go.mod"), "module older\n\ngo 1.24\n")
	mustWrite(t, filepath.Join(dir, "templates", "layout.html"),
		"<!doctype html>")
	rep, err := diagnose(dir, "")
	if err == nil || !strings.Contains(err.Error(),
		"nothing vendored to check") {
		t.Fatalf("diagnose on a root layout with nothing vendored: %v, %+v",
			err, rep)
	}
}

// TestDoctorReplaceDirectiveIsNotSkew: a replace points the app at a
// checkout, so there is no second version to disagree with. Treating it
// as skew would refuse --fix for everyone developing against a local
// rastrillo, which is every example app in this repository.
func TestDoctorReplaceDirectiveIsNotSkew(t *testing.T) {
	dir := doctorApp(t, "v0.1.0", "day")
	src, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	mustWrite(t, filepath.Join(dir, "go.mod"),
		string(src)+"\nreplace "+rastrilloModule+" => ../..\n")

	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.skewed() {
		t.Fatal("a replace directive was read as version skew")
	}
	out := printed(rep, false)
	if !strings.Contains(out, "replaces rastrillo with ../..") {
		t.Errorf("the report does not say what the app was replaced with:\n%s", out)
	}
}

func TestModuleRequirement(t *testing.T) {
	for _, tc := range []struct {
		name, body, version, replaced string
	}{
		{"single line", "module x\n\nrequire " + rastrilloModule + " v0.20.0\n", "v0.20.0", ""},
		{"block", "module x\n\nrequire (\n\tgorm.io/gorm v1.0.0\n\t" + rastrilloModule + " v0.19.0 // indirect\n)\n", "v0.19.0", ""},
		{"replace", "module x\n\nrequire " + rastrilloModule + " v0.1.0\n\nreplace " + rastrilloModule + " => ../..\n", "v0.1.0", "../.."},
		{"replace block", "module x\n\nreplace (\n\t" + rastrilloModule + " v0.1.0 => ../..\n)\n", "", "../.."},
		{"replace to a version", "module x\n\nreplace " + rastrilloModule + " => " + rastrilloModule + " v0.9.9\n", "", rastrilloModule + " v0.9.9"},
		{"absent", "module x\n\nrequire gorm.io/gorm v1.0.0\n", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			mustWrite(t, filepath.Join(dir, "go.mod"), tc.body)
			v, r, err := moduleRequirement(dir, rastrilloModule)
			if err != nil {
				t.Fatal(err)
			}
			if v != tc.version || r != tc.replaced {
				t.Errorf("got (%q, %q), want (%q, %q)", v, r, tc.version, tc.replaced)
			}
		})
	}
}

func TestDescribeDiff(t *testing.T) {
	got := strings.Join(describeDiff([]byte("a\nCHANGED\nc\n"), []byte("a\nb\nc\n")), "\n")
	for _, want := range []string{"first difference at line 2", "yours      2: CHANGED", "library    2: b"} {
		if !strings.Contains(got, want) {
			t.Errorf("describeDiff does not contain %q:\n%s", want, got)
		}
	}
	// A file that differs only in its final newline differs, and the
	// sizes say so — but printing a sample of "" as the offending line
	// would send someone hunting for a change that is not there.
	got = strings.Join(describeDiff([]byte("a\nb"), []byte("a\nb\n")), "\n")
	if !strings.Contains(got, "trailing whitespace") {
		t.Errorf("a whitespace-only difference is not described as one:\n%s", got)
	}
}

// printed renders a report the way the command does, for tests that
// assert on the wording — which several do, because the wording IS the
// feature here.
func printed(r *report, fixing bool) string {
	var buf bytes.Buffer
	r.print(&buf, fixing)
	return buf.String()
}

// oldPinShape is the pin `rastrillo new` scaffolded at 36ee472 (#73),
// verbatim: three files, no theme.css, no datetime.js, no
// vendoredTheme. Both missing names joined the vendored set later
// (#104, #106), which is the whole point of this fixture — an app
// scaffolded in that window has a pin that never mentioned them, and
// absence there means "predates", not "deleted on purpose".
const oldPinShape = `package demoapptest

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"amadan.net/rastrillo/rastrillo/ui"
)

// The scaffold delivered these files once; they are app-owned from
// then on. If you edit one DELIBERATELY, delete its line below — the
// file is yours.
func TestVendoredAssetsMatchTheLibrary(t *testing.T) {
	for name, lib := range map[string][]byte{
		"tokens.css":   ui.CoreCSS(),
		"rastrillo.js": ui.ShimJS(),
		"select.js":    ui.SelectJS(),
	} {
		vendored, err := os.ReadFile(filepath.Join("..", "demoapp", "static", name))
		if err != nil {
			t.Errorf("read vendored %s: %v", name, err)
			continue
		}
		if !bytes.Equal(vendored, lib) {
			t.Errorf("static/%s differs from the library copy", name)
		}
	}
}
`

// TestDoctorOldPinPredatingAFileIsNotAClaim is the 2025 population, and
// the reason the old-shape fallback needs a second condition.
//
// The original pin listed three files. theme.css and datetime.js joined
// the vendored set afterwards, so a pin from that window is silent
// about both — and silence there cannot mean "the app deleted this
// pin line on purpose", because there was never a line to delete.
//
// The fixture is the shape those apps actually reach doctor in: the
// three pinned files clean, a theme.css the app really did hand-write
// (present, unlisted — a genuine claim), and no datetime.js at all
// (absent, unlisted — nothing was ever claimed). Calling the second one
// a deliberate edit tells an app something false about its own history
// AND makes --fix withhold a file it needs, with no override but
// --force, which would also flatten the theme.
func TestDoctorOldPinPredatingAFileIsNotAClaim(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	mustWrite(t, olderPin(t, dir), oldPinShape)
	// The app hand-wrote its theme, and never had datetime.js.
	mustWrite(t, filepath.Join(dir, "internal", "demoapp", "static", "theme.css"),
		":root { --rst-bg: #fff8f0; }\n")
	if err := os.Remove(filepath.Join(dir, "internal", "demoapp", "static", "datetime.js")); err != nil {
		t.Fatal(err)
	}

	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]fileState{}
	for _, f := range rep.files {
		states[f.name] = f.state
	}
	if states["datetime.js"] != fileAbsent {
		t.Errorf("datetime.js: state %v, want fileAbsent — the old pin never listed it, so its absence claims nothing",
			states["datetime.js"])
	}
	if got := printed(rep, false); strings.Contains(got, "yours    datetime.js") {
		t.Errorf("a file the pin never mentioned is reported as a deliberate edit:\n%s", got)
	}
	// The hand-written theme is still protected — by the theme rule
	// here, since this pin has no vendoredTheme to identify it by.
	if states["theme.css"] != fileUnknownTheme {
		t.Errorf("theme.css: state %v, want fileUnknownTheme", states["theme.css"])
	}

	// And --fix must deliver the file without --force, without touching
	// the theme.
	var buf bytes.Buffer
	if err := rep.applyFix(&buf, false); err != nil {
		t.Fatalf("applyFix: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "internal", "demoapp", "static", "datetime.js"))
	if err != nil {
		t.Fatalf("--fix did not deliver datetime.js: %v", err)
	}
	if !bytes.Equal(got, ui.DatetimeJS()) {
		t.Error("datetime.js is not the library copy")
	}
	theme, _ := os.ReadFile(filepath.Join(dir, "internal", "demoapp", "static", "theme.css"))
	if string(theme) != ":root { --rst-bg: #fff8f0; }\n" {
		t.Error("--fix overwrote a theme the app hand-wrote")
	}
}

// TestDoctorUsageErrorsExitTwo: cli.md tables 2 as usage, and a CI
// branching on it has to be able to see it. Before this, an unknown
// flag and an unknown theme both came out as 1, indistinguishable from
// "your app is broken in a way I could not read".
func TestDoctorUsageErrorsExitTwo(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"unknown flag", []string{"--badflag", dir}},
		{"unknown theme", []string{"--theme", "nosuchtheme", dir}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := exitCode(t, runDoctor(tc.args)); got != 2 {
				t.Errorf("exit %d, want 2", got)
			}
		})
	}
}

// TestDoctorAdviceNamesSomethingTheAppHas: an app on the older pin has
// no vendoredIsMine map, so telling it to add a name to one sends
// someone looking for a thing that is not in their file.
func TestDoctorAdviceNamesSomethingTheAppHas(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	mustWrite(t, olderPin(t, dir), oldPinShape)
	mustWrite(t, filepath.Join(dir, "internal", "demoapp", "static", "select.js"), "// drifted\n")

	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	out := printed(rep, false)
	if !strings.Contains(out, "delete the file's line from the pin in internal/demoapptest/vendored_test.go") {
		t.Errorf("an older app is not told how its own pin works:\n%s", out)
	}
	if strings.Contains(out, "vendoredIsMine") {
		t.Errorf("an older app is told to edit a map its pin does not have:\n%s", out)
	}
}

// TestClipDoesNotSplitARune: a drift sample is read by a person, and
// half a rune is not readable in any locale.
func TestClipDoesNotSplitARune(t *testing.T) {
	// Hindi, Arabic and Japanese — three of the eleven the framework
	// ships catalogs for, all multibyte.
	for _, s := range []string{
		strings.Repeat("क", 90), strings.Repeat("ب", 90), strings.Repeat("日", 90),
	} {
		got := clip(s, 68)
		if !utf8.ValidString(got) {
			t.Errorf("clip produced invalid UTF-8 from %.6s…", s)
		}
		if n := utf8.RuneCountInString(got); n != 69 { // 68 plus the ellipsis
			t.Errorf("clip kept %d runes, want 68 and an ellipsis", n)
		}
	}
	if got := clip("short", 68); got != "short" {
		t.Errorf("clip(%q) = %q, want it untouched", "short", got)
	}
}

// TestDoctorOldPinHonoursAnEditItCanSee: the other half of the same
// rule. A file an older pin does not list, which is present and DOES
// differ from the library, is the shape "delete its line" was invented
// for — an edit somebody made and wanted kept. Honour it.
func TestDoctorOldPinHonoursAnEditItCanSee(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	mustWrite(t, olderPin(t, dir), oldPinShape)
	path := filepath.Join(dir, "internal", "demoapp", "static", "datetime.js")
	mustWrite(t, path, "// our own date handling, since 2025\n")

	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range rep.files {
		if f.name == "datetime.js" && f.state != fileMine {
			t.Errorf("datetime.js: state %v, want fileMine — present, unlisted and edited is the old convention's claim", f.state)
		}
	}
	if rep.drifted() {
		t.Errorf("an edit the old convention claims was reported as drift:\n%s", printed(rep, false))
	}
	var buf bytes.Buffer
	if err := rep.applyFix(&buf, false); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(path)
	if string(body) != "// our own date handling, since 2025\n" {
		t.Fatal("--fix overwrote an edit the older pin claimed")
	}
}

// TestDoctorDoesNotExemptAFileItInstalled is why the rule resolves
// against the file's CONTENT and not merely its existence.
//
// The obvious reading — "unlisted and present means the app claimed
// it" — has a trap one step further on. --fix delivers datetime.js to a
// 2025 app; the file now exists and the old pin still does not mention
// it; so the very next run calls it a deliberate edit and doctor stops
// checking, forever, a file it installed itself. A pin line is deleted
// to protect an EDIT, so a file identical to the library has nothing to
// protect and every reason to stay checked.
func TestDoctorDoesNotExemptAFileItInstalled(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	mustWrite(t, olderPin(t, dir), oldPinShape)
	path := filepath.Join(dir, "internal", "demoapp", "static", "datetime.js")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	// --fix delivers it, exactly as the previous test's app would.
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := rep.applyFix(&buf, false); err != nil {
		t.Fatal(err)
	}

	// Run again: the file is present and unlisted, and must be checked.
	again, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range again.files {
		if f.name == "datetime.js" && f.state != fileOK {
			t.Fatalf("datetime.js: state %v after --fix installed it, want fileOK — doctor exempted a file it wrote itself", f.state)
		}
	}
	// And it is still checked once it drifts.
	mustWrite(t, path, "// somebody edited this later\n")
	third, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range third.files {
		if f.name == "datetime.js" && f.state != fileMine {
			t.Errorf("datetime.js: state %v once edited, want fileMine", f.state)
		}
	}
}

// The upgrade hazard the staged markup migration exists for, checked
// against the tool that is supposed to catch it.
//
// core.css is written into an app's static/ at scaffold time and
// frozen there while the partials upgrade with the module. An app
// scaffolded before the attribute spelling shipped has a class-only
// stylesheet; take the module that flipped the partials and every
// screen renders unstyled, with nothing failing and nothing to read.
// That is exactly the shape doctor is for, so it has to be the shape
// doctor reports — and after --fix, the app has to be clean.
func TestDoctorCatchesAnAppOnTheClassOnlyStylesheet(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	path := filepath.Join(dir, "internal", "demoapp", "static", "core.css")
	frozen := withoutAttributeSelectors(string(ui.CoreCSS()))
	// Outside its comments: the file's own header explains the grammar,
	// and quoting an attribute selector there styles nothing.
	if bare := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(frozen, ""); strings.Contains(bare, "[rst-") {
		t.Fatalf("the fixture still carries attribute selectors, so it is not the stylesheet an old app has: %s",
			bare[strings.Index(bare, "[rst-")-60:strings.Index(bare, "[rst-")+40])
	}
	if len(frozen) >= len(ui.CoreCSS()) {
		t.Fatal("stripping the attribute selectors made the file no smaller — the fixture is not what it claims")
	}
	mustWrite(t, path, frozen)

	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatalf("diagnose: %v", err)
	}
	if !rep.drifted() {
		t.Fatal("an app on the class-only stylesheet is not reported as drift; this is the case the staging exists for")
	}
	if got := exitCode(t, rep.exit()); got != exitDrift {
		t.Errorf("exit %d, want %d", got, exitDrift)
	}
	out := printed(rep, false)
	if !strings.Contains(out, "drift    core.css") ||
		!strings.Contains(out, "--fix") {
		t.Errorf("the report does not name core.css and say how to fix "+
			"it:\n%s", out)
	}

	var buf bytes.Buffer
	if err := rep.applyFix(&buf, false); err != nil {
		t.Fatalf("applyFix: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, ui.CoreCSS()) {
		t.Fatal("--fix did not restore the stylesheet that styles the attribute spelling")
	}
}

// withoutAttributeSelectors is the stylesheet an app scaffolded before
// the pairing landed has: every selector naming an rst- attribute
// removed, and a rule with nothing left removed with it. It descends
// into @media and @keyframes rather than copying them whole, because
// that is where the shells' rules live and copying them would leave the
// fixture styling half of what it claims not to.
func withoutAttributeSelectors(css string) string {
	var out strings.Builder
	i, seg := 0, 0
	for i < len(css) {
		switch {
		case strings.HasPrefix(css[i:], "/*"):
			j := strings.Index(css[i+2:], "*/")
			if j < 0 {
				i = len(css)
				continue
			}
			i += 2 + j + 2
		case css[i] == '{':
			lead, selectors := splitPrelude(css[seg:i])
			if strings.HasPrefix(strings.TrimSpace(selectors), "@") || strings.TrimSpace(selectors) == "" {
				out.WriteString(css[seg : i+1]) // an at-rule, or a keyframe stop: descend
				i++
				seg = i
				continue
			}
			var kept []string
			for _, sel := range strings.Split(selectors, ",") {
				if !strings.Contains(sel, "[rst-") {
					kept = append(kept, sel)
				}
			}
			k := i + strings.IndexByte(css[i:], '}')
			if len(kept) > 0 {
				out.WriteString(lead + strings.Join(kept, ",") + css[i:k+1])
			}
			i, seg = k+1, k+1
		case css[i] == '}':
			out.WriteString(css[seg : i+1])
			i++
			seg = i
		default:
			i++
		}
	}
	out.WriteString(css[seg:])
	return out.String()
}

// splitPrelude cuts a rule's prelude into whatever comes before its
// last comment and the selector list itself, so a comment that quotes
// an attribute selector cannot delete the rule it documents.
func splitPrelude(prelude string) (lead, selectors string) {
	if k := strings.LastIndex(prelude, "*/"); k >= 0 {
		return prelude[:k+2], prelude[k+2:]
	}
	return "", prelude
}

// doctor cannot diff a layout (it is the app's own), but it can
// recognise the two shapes a layout written before the phone index
// takes: the drawer, or a sidebar or console root with no view block.
// It says so in one line naming the upgrade notes, and the exit code
// does not change.
func TestDoctorAdvisesAnOldShellLayout(t *testing.T) {
	for _, c := range []struct {
		name   string
		layout func(t *testing.T) []byte
		advise bool
	}{
		{"old sidebar", func(t *testing.T) []byte { b, _ := os.ReadFile("../../ui/testdata/legacy/sidebar.html"); return b }, true},
		{"old console", func(t *testing.T) []byte { b, _ := os.ReadFile("../../ui/testdata/legacy/console.html"); return b }, true},
		{"today's sidebar", func(t *testing.T) []byte { b, _ := ui.Layout("sidebar"); return b }, false},
		{"today's console", func(t *testing.T) []byte { b, _ := ui.Layout("console"); return b }, false},
		{"topbar", func(t *testing.T) []byte { b, _ := ui.Layout("topbar"); return b }, false},
	} {
		dir := doctorApp(t, rastrilloVersion(), "day")
		body := c.layout(t)
		if len(body) == 0 {
			t.Fatalf("%s: no layout to test with", c.name)
		}
		mustWrite(t, filepath.Join(dir, "internal", "demoapp", "templates", "layout.html"), string(body))
		rep, err := diagnose(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		out := printed(rep, false)
		line := filepath.Join("internal", "demoapp", "templates", "layout.html") + ": " + doctorLayoutAdvisory
		if got := strings.Contains(out, line); got != c.advise {
			t.Errorf("%s: advisory printed %v, want %v:\n%s", c.name, got, c.advise, out)
		}
		if code := exitCode(t, rep.exit()); code != 0 {
			t.Errorf("%s: exit %d; the advisory must not change the exit code", c.name, code)
		}
	}
	if strings.Contains(doctorLayoutAdvisory, "\u2014") {
		t.Error("the advisory carries an em dash")
	}
}

// A template comment that merely mentions the old drawer class must
// never trip the advisory: oldShellLayout reads markup, not prose about
// markup, or an upgrade note explaining the old shell to a reader would
// falsely flag itself. Both comment forms are covered: the plain
// {{/* ... */}} and the whitespace-trimming {{- /* ... */ -}}.
func TestOldShellLayoutIgnoresTemplateComments(t *testing.T) {
	for _, c := range []struct{ name, src string }{
		{
			"plain comment",
			`{{/* an upgrade note mentioning rst-shell-chrome for a reader */}}` + "\n" +
				`<div rst-shell-sidebar>{{block "view" .}}page{{end}}</div>`,
		},
		{
			"trimmed comment",
			`{{- /* an upgrade note mentioning rst-shell-chrome for a reader */ -}}` + "\n" +
				`<div rst-shell-console>{{block "view" .}}page{{end}}</div>`,
		},
	} {
		if oldShellLayout(c.src) {
			t.Errorf("%s: a comment naming the old markup must not trigger the advisory:\n%s", c.name, c.src)
		}
	}
}

// A view block written with spaces inside the braces or with trim
// markers is the same block: gofmt does not touch templates, and an app
// that spaces its actions out must not be told its layout is old.
func TestOldShellLayoutReadsAViewBlockInAnySpelling(t *testing.T) {
	for _, block := range []string{
		`{{block "view" .}}page{{end}}`,
		`{{ block "view" . }}page{{ end }}`,
		`{{- block "view" . -}}page{{- end -}}`,
		"{{-\tblock  \"view\" .}}page{{end}}",
	} {
		for _, shell := range []string{"rst-shell-sidebar", "rst-shell-console"} {
			src := `<div ` + shell + `>` + block + `</div>`
			if oldShellLayout(src) {
				t.Errorf("a layout with a view block reads as old: %s", src)
			}
		}
	}
	// And a block of another name is still no view block.
	if !oldShellLayout(`<div rst-shell-sidebar>{{ block "views" . }}page{{ end }}</div>`) {
		t.Error(`a sidebar layout whose only block is "views" reads as having a view block`)
	}
}

// A sidebar layout with the profile menu, and a template whose account
// block still holds the person (rst-person, or the old rail's
// rst-shell-account wrapper), and no template defining profile: the
// person would show up inside the menu under a placeholder avatar.
// Doctor says so in one line, naming the layout, and the exit code does
// not change. An app that has moved the person to profile, or whose
// account block is only links, hears nothing, and neither does an old
// layout with no profile menu, which the layout advisory covers.
func TestDoctorAdvisesMovingThePersonToProfile(t *testing.T) {
	sidebar, _ := ui.Layout("sidebar")
	legacy, _ := os.ReadFile("../../ui/testdata/legacy/sidebar.html")
	person := `{{define "account"}}<div rst-shell-account><a rst-person href="/me"><span rst-person-av aria-hidden="true">A</span><span rst-person-meta><span rst-person-name>Ada</span></span></a></div>{{end}}`
	links := `{{define "account"}}<a href="/settings">Settings</a>{{end}}`
	profile := `{{define "profile"}}<span rst-person-av aria-hidden="true">A</span><span rst-person-name>Ada</span>{{end}}`
	for _, c := range []struct {
		name   string
		layout []byte
		pages  map[string]string
		advise bool
	}{
		{"person in account", sidebar, map[string]string{"index.html": person}, true},
		{"the old wrapper alone", sidebar, map[string]string{"index.html": `{{define "account"}}<div rst-shell-account><a href="/me">Ada</a></div>{{end}}`}, true},
		{"person moved to profile", sidebar, map[string]string{"index.html": person, "shared.html": profile}, false},
		{"links only", sidebar, map[string]string{"index.html": links}, false},
		{"no profile menu in the layout", legacy, map[string]string{"index.html": person}, false},
	} {
		dir := doctorApp(t, rastrilloVersion(), "day")
		tdir := filepath.Join(dir, "internal", "demoapp", "templates")
		mustWrite(t, filepath.Join(tdir, "layout.html"), string(c.layout))
		for name, body := range c.pages {
			mustWrite(t, filepath.Join(tdir, name), body)
		}
		rep, err := diagnose(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		out := printed(rep, false)
		line := filepath.Join("internal", "demoapp", "templates", "layout.html") + ": " + doctorProfileAdvisory
		if got := strings.Contains(out, line); got != c.advise {
			t.Errorf("%s: advisory printed %v, want %v:\n%s", c.name, got, c.advise, out)
		}
		if code := exitCode(t, rep.exit()); code != 0 {
			t.Errorf("%s: exit %d; the advisory must not change the exit code", c.name, code)
		}
	}
	if strings.Contains(doctorProfileAdvisory, "\u2014") {
		t.Error("the advisory carries an em dash")
	}
}

// Markup named in a template comment is prose about markup, not
// markup: a comment in the layout mentioning rst-shell-profile, or one
// in a page mentioning rst-person or a profile define, must not trip
// the advisory or stop it.
func TestProfileAdvisoryIgnoresTemplateComments(t *testing.T) {
	sidebar, _ := ui.Layout("sidebar")
	topbar, _ := ui.Layout("topbar")
	person := `{{define "account"}}<a rst-person href="/me">Ada</a>{{end}}`
	for _, c := range []struct {
		name   string
		layout string
		pages  map[string]string
		want   bool
	}{
		{"a layout comment naming the profile menu", `{{/* rst-shell-profile is the sidebar's */}}` + string(topbar), map[string]string{"a.html": person}, false},
		{"an account comment naming rst-person", string(sidebar), map[string]string{"a.html": `{{define "account"}}{{- /* no rst-person here */ -}}<a href="/s">Settings</a>{{end}}`}, false},
		{"a comment naming a profile define", string(sidebar), map[string]string{"a.html": person + `{{/* {{define "profile"}} goes here one day */}}`}, true},
	} {
		if got := profileAdvisory(c.layout, c.pages); got != c.want {
			t.Errorf("%s: advisory %v, want %v", c.name, got, c.want)
		}
	}
}

// Astra's finding 2: plain doctor never runs the app. The app's code
// runs before any guard the probe has, so a file its init() writes
// appears only when doctor is asked to run it, with --probe.
func TestDoctorRunsTheAppOnlyWithProbe(t *testing.T) {
	if testing.Short() {
		t.Skip("scaffolds, type-checks and builds a whole app")
	}
	dir := scaffoldApp(t, "initapp")
	mustWrite(t, filepath.Join(dir, "cmd", "initapp", "ran.go"), "package main\n\nimport \"os\"\n\nfunc init() { os.WriteFile(\"ran\", nil, 0o644) }\n")
	ran := filepath.Join(dir, "ran")
	if err := runDoctor([]string{dir}); err != nil {
		t.Fatalf("doctor: %v", err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("plain doctor ran the app")
	}
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if code := exitCode(t, rep.status(rep.appChecks(t.Context(), &out, false))); code != 0 || !strings.Contains(out.String(), localecheck.NotProbed) {
		t.Errorf("plain doctor: exit %d, want 0 and the line saying it did not run the app:\n%s", code, out.String())
	}
	if err := runDoctor([]string{"--probe", dir}); err != nil {
		t.Fatalf("doctor --probe: %v", err)
	}
	if _, err := os.Stat(ran); err != nil {
		t.Fatal("doctor --probe did not run the app")
	}
}

// Doctor runs the template preflight on every app, and the locale probe
// with --probe. A fresh scaffold is clean on both, so doctor exits 0 on
// day one. One template in the old syntax and one Go file binding a
// per-request T then make it exit 6 and name both, while the probe
// still reports the configuration it accepted.
func TestDoctorRunsThePreflightAndTheProbe(t *testing.T) {
	if testing.Short() {
		t.Skip("scaffolds, type-checks and builds a whole app")
	}
	dir := scaffoldApp(t, "freshapp")
	doctor := func() (string, int) {
		rep, err := diagnose(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		code := exitCode(t, rep.status(rep.appChecks(t.Context(), &out, true)))
		return out.String(), code
	}
	out, code := doctor()
	if code != 0 {
		t.Errorf("doctor on a fresh scaffold: exit %d, want 0\n%s", code, out)
	}
	for _, want := range []string{"Templates:", "Locales:", `"ok":true`} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor's report lacks %q:\n%s", want, out)
		}
	}

	mustWrite(t, filepath.Join(dir, "internal", "freshapp", "templates", "old.html"), `{{define "old"}}{{T "rastrillo.ui.shell_skip"}}{{end}}`)
	mustWrite(t, filepath.Join(dir, "internal", "freshapp", "legacy.go"), "package freshapp\n\nimport \"amadan.net/rastrillo/rastrillo/ui\"\n\nvar _ = ui.WithT(nil)\n")
	out, code = doctor()
	// "ok":true: exit 6 outranks 7, so without it a probe that broke on
	// doctor's side would leave this half green.
	for _, want := range []string{"pending: ", "old.html", "legacy.go:5", "ui.WithT (a per-request T binding)", `"ok":true`} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor's report lacks %q:\n%s", want, out)
		}
	}
	if code != exitTemplates {
		t.Errorf("doctor with an unmigrated template: exit %d, want %d\n%s", code, exitTemplates, out)
	}
}

// The new codes rank below the three file and version findings, and
// templates above locales.
func TestDoctorExitPrecedence(t *testing.T) {
	drifted := &report{files: []vendoredFile{{state: fileDiffers}}}
	clean := &report{}
	for _, c := range []struct {
		rep    *report
		checks int
		want   int
	}{
		{drifted, exitTemplates, exitDrift},
		{drifted, 0, exitDrift},
		{clean, exitTemplates, exitTemplates},
		{clean, exitLocales, exitLocales},
		{clean, 0, 0},
	} {
		if got := exitCode(t, c.rep.status(c.checks)); got != c.want {
			t.Errorf("status(%d) with drift %v = %d, want %d", c.checks, c.rep.drifted(), got, c.want)
		}
	}
}

// A layout written before the one-header-row shell still has the phone
// Menu card or the back strip: rst-shell-menu, rst-shell-tail or
// rst-shell-back as an attribute, or the class forms rst-shell__menu
// and rst-shell__back, and no rst-shell-up. Doctor names the file in
// one line and the exit code does not change. A current layout gets
// none, though it too says rst-shell-menu as a details group name, and
// so does a comment about the old markup.
func TestDoctorNamesAnOldPhoneMenu(t *testing.T) {
	sidebar, _ := ui.Layout("sidebar")
	topbar, _ := ui.Layout("topbar")
	console, _ := ui.Layout("console")
	const oldCard = `<div rst-shell-menu><a rst-shell-back href="/">B</a></div>`
	const upLink = `<a rst-shell-up href="/">Up</a>`
	old := map[string]string{
		"menu attribute": oldCard,
		"menu alone":     `<nav rst-shell-menu>x</nav>`,
		"tail attribute": `<div rst-shell-tail>x</div>`,
		"back attribute": `<a rst-shell-back href="/">Back</a>`,
		// markup-spelling: old-spelling begin — doctor reads the class
		// spelling of the old menu too, so the fixtures are written in it.
		"menu class": `<div class="rst-shell__menu">x</div>`,
		"back class": `<a class="foo rst-shell__back" href="/">B</a>`,
		// markup-spelling: old-spelling end
		"up in a comment": `<!-- migrate to rst-shell-up later -->` +
			`<nav rst-shell-menu>x</nav>`,
		"up in a value": `<a title="rst-shell-up"></a>` +
			`<nav rst-shell-menu>x</nav>`,
	}
	current := map[string]string{
		"sidebar":            string(sidebar),
		"topbar":             string(topbar),
		"console":            string(console),
		"group name":         upLink + `<details name="rst-shell-menu">`,
		"group name, no up":  `<details name="rst-shell-menu"></details>`,
		"old and new":        upLink + `<div rst-shell-menu>x</div>`,
		"comment only":       `{{/* old rst-shell-menu is gone */}}` + upLink,
		"HTML comment only":  `<!-- old rst-shell-menu -->` + upLink,
		"title value":        upLink + `<div title="old rst-shell-menu e.g.">`,
		"title value, no up": `<div title="old rst-shell-menu example">x</div>`,
		// markup-spelling: old-spelling begin — a class value that names
		// the attribute is not the attribute.
		"class value, other": `<div class="rst-shell-menu">x</div>`,
		// markup-spelling: old-spelling end
	}
	for name, src := range old {
		if !oldPhoneMenu(src) {
			t.Errorf("%s: not read as an old phone menu", name)
		}
	}
	for name, src := range current {
		if oldPhoneMenu(src) {
			t.Errorf("%s: read as an old phone menu", name)
		}
	}

	file := filepath.Join("internal", "demoapp", "templates", "layout.html")
	want := file + ": " + doctorPhoneMenuAdvisory
	for _, layout := range []struct {
		src    string
		advise bool
	}{
		{oldCard, true},
		{string(sidebar), false},
	} {
		dir := doctorApp(t, rastrilloVersion(), "day")
		mustWrite(t, filepath.Join(dir, file), layout.src)
		rep, err := diagnose(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		out := printed(rep, false)
		if got := strings.Contains(out, want); got != layout.advise {
			t.Errorf("printed %v, want %v:\n%s", got, layout.advise, out)
		}
		if code := exitCode(t, rep.exit()); code != 0 {
			t.Errorf("exit %d; the advisory must not change it", code)
		}
	}
	const section = `"Upgrading to one header row"`
	if !strings.Contains(doctorPhoneMenuAdvisory, section) {
		t.Error("the advisory does not name the docs section")
	}
	// The section must exist, or the line sends a reader nowhere.
	guide, err := os.ReadFile(filepath.Join("..", "..", "docs", "site",
		"templates.md"))
	if err != nil {
		t.Fatal(err)
	}
	if heading := "\n### " + strings.Trim(section, `"`) + "\n"; !strings.
		Contains(string(guide), heading) {
		t.Errorf("docs/site/templates.md has no heading %q", heading)
	}
	if strings.Contains(doctorPhoneMenuAdvisory, "\u2014") {
		t.Error("the advisory carries an em dash")
	}
}
