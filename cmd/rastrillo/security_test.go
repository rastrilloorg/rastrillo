package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

var securityNow = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

// daysAgo is the log date for a review that many days before securityNow.
func daysAgo(days int) string {
	return securityNow.AddDate(0, 0, -days).Format(time.DateOnly)
}

func securityApp(t *testing.T, log string) string {
	t.Helper()
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "go.mod"),
		"module demoapp\n\ngo 1.24\n\nrequire "+rastrilloModule+
			" v0.54.0\n")
	if log != "" {
		mustWrite(t, filepath.Join(dir, securityLog), log)
	}
	return dir
}

func TestReadSecurityReviews(t *testing.T) {
	t.Parallel()
	mod := requirement{version: "v0.54.0"}
	for _, tc := range []struct {
		name     string
		log      string
		mod      requirement
		due      bool
		reason   string
		lastFull string
		problems []string
		open     int
		unknown  string
	}{
		{name: "no file", due: true, reason: "none recorded"},
		{name: "recent full", log: "{30} full v0.54.0 abcdef1 alice 0\n",
			lastFull: "{30}"},
		{name: "old full", log: "{91} full v0.54.0 abcdef1 alice 0\n",
			due: true, reason: "91 days old", lastFull: "{91}"},
		{name: "eighty-nine days", log: "{89} full v0.54.0 abcdef1 alice 0\n",
			lastFull: "{89}"},
		{name: "ninety days", log: "{90} full v0.54.0 abcdef1 alice 0\n",
			due: true, reason: "90 days old", lastFull: "{90}"},
		{name: "future full does not hide a stale one",
			log: "{200} full v0.54.0 abcdef1 alice 0\n" +
				"2027-01-01 full v0.54.0 abcdef1 alice 0\n",
			due: true, reason: "200 days old", lastFull: "{200}",
			problems: []string{"line 2: 2027-01-01 is in the future"}},
		{name: "long comment is skipped",
			log: "{30} full v0.54.0 abcdef1 alice 0\n# " +
				strings.Repeat("x", 70000) + "\n",
			lastFull: "{30}"},
		{name: "oversized review resumes at next line",
			log: "{30} full v0.54.0 abcdef1 alice 0\n" +
				"{20} full v0.54.0 abcdef1 " + strings.Repeat("y", 70000) +
				" 0\n{10} full v0.54.0 abcdef1 alice 0\n",
			due: true, reason: "could not be read", lastFull: "{10}",
			problems: []string{"line 2: longer than"}},
		{name: "long but allowed review line",
			log: "{10} full v0.54.0 abcdef1 " + strings.Repeat("y", 60000) +
				" 0\n",
			lastFull: "{10}"},
		{name: "bad line before a valid full",
			log: "2026-13-01 full v0.54.0 abcdef1 alice 0\n" +
				"{30} full v0.54.0 abcdef1 alice 0\n",
			due: true, reason: "could not be read", lastFull: "{30}",
			problems: []string{"line 1"}},
		{name: "partial does not reset",
			log: "{200} full v0.54.0 abcdef1 alice 0\n" +
				"{5} partial v0.54.0 abcdef1 alice 0\n",
			due: true, reason: "200 days old", lastFull: "{200}"},
		{name: "only partial", log: "{5} partial v0.54.0 abcdef1 alice 0\n",
			due: true, reason: "none recorded"},
		{name: "minor moved", log: "{30} full v0.53.0 abcdef1 alice 0\n",
			mod: requirement{version: "v0.54.1"}, lastFull: "{30}"},
		{name: "upgrade across an advisory",
			log: "{30} full v0.53.0 abcdef1 alice 0\n",
			mod: requirement{version: "v0.56.0"}, due: true,
			reason: "reviewed on v0.53.0, " +
				"before v0.55.0 added security fixes",
			lastFull: "{30}"},
		{name: "patch moved", log: "{30} full v0.54.0 abcdef1 alice 0\n",
			mod: requirement{version: "v0.54.2"}, lastFull: "{30}"},
		{name: "local replace", log: "{30} full v0.53.0 abcdef1 alice 0\n",
			mod: requirement{version: "v0.56.0",
				replaced: "../rastrillo"},
			lastFull: "{30}", unknown: "replace"},
		{name: "versioned replace", log: "{30} full v0.53.0 abcdef1 alice 0\n",
			mod: requirement{version: "v0.56.0",
				replaced: "example.com/fork v1.0.0"},
			lastFull: "{30}", unknown: "replace"},
		{name: "replace still ages",
			log: "{100} full v0.53.0 abcdef1 alice 0\n",
			mod: requirement{replaced: "../rastrillo"}, due: true,
			reason: "100 days old", lastFull: "{100}", unknown: "replace"},
		{name: "out of order",
			log: "{10} full v0.54.0 abcdef1 alice 0\n" +
				"{40} full v0.54.0 abcdef1 alice 2\n",
			lastFull: "{10}"},
		{name: "short sha", log: "{30} full v0.54.0 abcdef1 alice 0\n",
			lastFull: "{30}"},
		{name: "full sha", log: "{30} full v0.54.0 " +
			"0123456789abcdef0123456789abcdef01234567 alice 0\n",
			lastFull: "{30}"},
		{name: "sha of 6", log: "{30} full v0.54.0 abcdef alice 0\n",
			due: true, reason: "none recorded", problems: []string{"line 1"}},
		{name: "sha of 41", log: "{30} full v0.54.0 " +
			"0123456789abcdef0123456789abcdef012345678 alice 0\n",
			due: true, reason: "none recorded", problems: []string{"line 1"}},
		{name: "non-hex sha", log: "{30} full v0.54.0 ghijklm alice 0\n",
			due: true, reason: "none recorded", problems: []string{"line 1"}},
		{name: "bad date on line 2",
			log: "{30} full v0.54.0 abcdef1 alice 0\n" +
				"2026-13-01 full v0.54.0 abcdef1 alice 0\n",
			due: true, reason: "could not be read", lastFull: "{30}",
			problems: []string{"line 2"}},
		{name: "bad lines never make it current",
			log: "{1} full 0.54.0 abcdef1 alice 0\n{1} full v0.54.0\n",
			due: true, reason: "none recorded",
			problems: []string{"line 1", "line 2"}},
		{name: "open findings",
			log: "{30} full v0.54.0 abcdef1 alice 3\n", lastFull: "{30}",
			open: 3},
		{name: "comments and blanks",
			log:      "# a comment\n\n   \n{30} full v0.54.0 abcdef1 alice 0\n",
			lastFull: "{30}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			required := tc.mod
			if required == (requirement{}) {
				required = mod
			}
			log := expandDays(tc.log)
			status := readSecurityReviews(securityApp(t, log), required,
				securityNow)
			if status.Due != tc.due {
				t.Errorf("Due = %v, want %v (%v)", status.Due, tc.due,
					status.Reasons)
			}
			if tc.reason != "" && !strings.Contains(
				strings.Join(status.Reasons, ";"), tc.reason) {
				t.Errorf("Reasons = %v, want one with %q", status.Reasons,
					tc.reason)
			}
			got := status.LastFull.Format(time.DateOnly)
			if tc.lastFull != "" && got != expandDays(tc.lastFull) {
				t.Errorf("LastFull = %s, want %s", got, expandDays(tc.lastFull))
			}
			if status.Open != tc.open || status.VersionUnknown != tc.unknown {
				t.Errorf("Open = %d, VersionUnknown = %q", status.Open,
					status.VersionUnknown)
			}
			joined := strings.Join(status.Problems, "\n")
			for _, want := range tc.problems {
				if !strings.Contains(joined, want) {
					t.Errorf("Problems = %q, want %q", joined, want)
				}
			}
			if len(status.Problems) != len(tc.problems) {
				t.Errorf("Problems = %q, want %d", joined, len(tc.problems))
			}
		})
	}
}

// expandDays turns {N} into the date N days before securityNow.
func expandDays(log string) string {
	for days := 0; days <= 400; days++ {
		log = strings.ReplaceAll(log, "{"+strconv.Itoa(days)+"}",
			daysAgo(days))
	}
	return log
}

func TestSecurityStatusLines(t *testing.T) {
	t.Parallel()
	dir := securityApp(t, "")
	none := readSecurityReviews(dir, requirement{}, securityNow)
	want := "Security review: none recorded; review due (skill/security.md)"
	if got := none.line(securityNow); got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
	mustWrite(t, filepath.Join(dir, securityLog),
		"2026-11-21 full v0.54.0 abcdef1 alice 2\n")
	status := readSecurityReviews(dir, requirement{version: "v0.54.0"},
		securityNow)
	want = "Security review: last full 2026-11-21 on v0.54.0 " +
		"(12 days ago), 2 open findings"
	if got := status.line(securityNow); got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
	status = readSecurityReviews(dir, requirement{version: "v0.55.0"},
		securityNow)
	want = "Security review: last full 2026-11-21 on v0.54.0 " +
		"(12 days ago), due: reviewed on v0.54.0, " +
		"before v0.55.0 added security fixes, 2 open findings"
	if got := status.line(securityNow); got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
	status = readSecurityReviews(dir, requirement{replaced: "../r"},
		securityNow)
	if got := status.line(securityNow); !strings.Contains(got,
		"version unknown (replace)") {
		t.Errorf("line = %q, want it to say the version is unknown", got)
	}
	status = readSecurityReviews(t.TempDir(),
		requirement{replaced: "../r"}, securityNow)
	want = "Security review: none recorded; review due (skill/security.md), " +
		"version unknown (replace)"
	if got := status.line(securityNow); got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
}

func TestNewWritesSecurityReviewsLog(t *testing.T) {
	for _, flags := range [][]string{
		{"--scaffold", "single"},
		{"--scaffold", "accounts"},
		{"--scaffold", "bare"},
		{"--scaffold", "bare", "--design-system=false"},
	} {
		t.Run(strings.Join(flags, " "), func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := runNew(append(slices.Clone(flags), "demo")); err != nil {
				t.Fatal(err)
			}
			got := readScaffold(t, "demo", ".rastrillo", "security-reviews.txt")
			if got != securityReviewsTemplate {
				t.Errorf("log = %q, want the header-only template", got)
			}
			for _, line := range strings.Split(got, "\n") {
				if line != "" && !strings.HasPrefix(line, "#") {
					t.Errorf("template has a non-comment line %q", line)
				}
			}
		})
	}
}

func TestDoctorFixLeavesSecurityLogAlone(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	rep, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	rep.print(&buf, true)
	if got := exitCode(t, rep.applyFix(&buf, false)); got != 0 {
		t.Fatalf("applyFix exited %d:\n%s", got, buf.String())
	}
	if _, err := os.Stat(filepath.Join(dir, securityLog)); !os.IsNotExist(err) {
		t.Errorf("doctor --fix wrote the log: %v", err)
	}
	if !strings.Contains(buf.String(), "Security review: none recorded") {
		t.Errorf("doctor printed no security line:\n%s", buf.String())
	}
}

func TestSecurityInitWritesLog(t *testing.T) {
	dir := securityApp(t, "")
	var out bytes.Buffer
	if err := runSecurity([]string{"-init", dir}, &out); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, securityLog)
	if got := readScaffold(t, path); got != securityReviewsTemplate {
		t.Errorf("log = %q", got)
	}
	mustWrite(t, path, "kept\n")
	if err := runSecurity([]string{"-init", dir}, &out); err != nil {
		t.Fatal(err)
	}
	if got := readScaffold(t, path); got != "kept\n" {
		t.Errorf("-init overwrote the log: %q", got)
	}
}

func TestSecurityStrictExitsOneWhenDue(t *testing.T) {
	dir := securityApp(t, "")
	var out bytes.Buffer
	strict := []string{"-strict", dir}
	if got := exitCode(t, runSecurity(strict, &out)); got != 1 {
		t.Errorf("-strict with no review exited %d, want 1", got)
	}
	if got := exitCode(t, runSecurity([]string{dir}, &out)); got != 0 {
		t.Errorf("without -strict exited %d, want 0", got)
	}
	mustWrite(t, filepath.Join(dir, securityLog),
		time.Now().Format(time.DateOnly)+" full v0.54.0 abcdef1 alice 0\n")
	if got := exitCode(t, runSecurity(strict, &out)); got != 0 {
		t.Errorf("-strict with a fresh review exited %d, want 0", got)
	}
}

func TestDoctorSecurityDueKeepsExitCode(t *testing.T) {
	dir := doctorApp(t, rastrilloVersion(), "day")
	for _, fix := range []bool{false, true} {
		rep, err := diagnose(dir, "")
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		rep.print(&buf, fix)
		var err2 error
		if fix {
			err2 = rep.applyFix(&buf, false)
		} else {
			err2 = rep.status(0)
		}
		if got := exitCode(t, err2); got != 0 {
			t.Errorf("fix=%v: exit %d with a due review, want 0:\n%s",
				fix, got, buf.String())
		}
		if !strings.Contains(buf.String(), "none recorded; review due") {
			t.Errorf("fix=%v: no due line:\n%s", fix, buf.String())
		}
	}
}

func TestSecurityStrictExitsOneForADamagedLog(t *testing.T) {
	log := time.Now().Format(time.DateOnly) + " full v0.54.0 abcdef1 a 0\n" +
		"2026-13-01 full v0.54.0 abcdef1 alice 0\n"
	dir := securityApp(t, log)
	var out bytes.Buffer
	strict := []string{"-strict", dir}
	if got := exitCode(t, runSecurity(strict, &out)); got != 1 {
		t.Errorf("-strict exited %d, want 1:\n%s", got, out.String())
	}
	if !strings.Contains(out.String(), "can't read line 2") {
		t.Errorf("status names no line 2:\n%s", out.String())
	}
}

func TestSecurityPrintsStatusWhenGoModOrInitFail(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T) string{
		"no go.mod": func(t *testing.T) string { return t.TempDir() },
		"bad go.mod": func(t *testing.T) string {
			dir := t.TempDir()
			mustWrite(t, filepath.Join(dir, "go.mod"), "module (\n")
			return dir
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := setup(t)
			var out bytes.Buffer
			err := runSecurity([]string{dir}, &out)
			if got := exitCode(t, err); got != 0 {
				t.Errorf("exited %d, want 0", got)
			}
			for _, want := range []string{"Security review:",
				"version unknown (go.mod)", "go.mod"} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out.String())
				}
			}
			out.Reset()
			err = runSecurity([]string{"-strict", dir}, &out)
			if got := exitCode(t, err); got != 1 {
				t.Errorf("-strict exited %d, want 1", got)
			}
		})
	}
	t.Run("init fails", func(t *testing.T) {
		dir := securityApp(t, "")
		mustWrite(t, filepath.Join(dir, ".rastrillo"), "a file, not a dir\n")
		var out bytes.Buffer
		err := runSecurity([]string{"-init", dir}, &out)
		if got := exitCode(t, err); got != 0 {
			t.Errorf("exited %d, want 0", got)
		}
		if !strings.Contains(out.String(), "can't write") ||
			!strings.Contains(out.String(), "Security review:") {
			t.Errorf("no status and error:\n%s", out.String())
		}
	})
}

func TestSecurityUsageErrorsExitTwo(t *testing.T) {
	for _, args := range [][]string{{"-nope"}, {"-h"}} {
		var out bytes.Buffer
		if got := exitCode(t, runSecurity(args, &out)); got != 2 {
			t.Errorf("%v exited %d, want 2", args, got)
		}
	}
}

func TestReviewDatesNeedToHaveBegunSomewhere(t *testing.T) {
	t.Parallel()
	plus1 := time.FixedZone("plus1", 3600)
	minus12 := time.FixedZone("minus12", -12*3600)
	at := func(hour, minute int, loc *time.Location) time.Time {
		return time.Date(2026, 12, 3, hour, minute, 0, 0, loc)
	}
	for _, tc := range []struct {
		name string
		now  time.Time
		date string
		ok   bool
	}{
		{"00:30 UTC, today", at(0, 30, time.UTC), "2026-12-03", true},
		{"00:30 UTC, tomorrow", at(0, 30, time.UTC), "2026-12-04", false},
		{"11:00 UTC, tomorrow", at(11, 0, time.UTC), "2026-12-04", true},
		{"11:00 UTC, day after", at(11, 0, time.UTC), "2026-12-05", false},
		{"UTC+1 00:30, today", at(0, 30, plus1), "2026-12-03", true},
		{"UTC+1 00:30, tomorrow", at(0, 30, plus1), "2026-12-04", false},
		{"UTC-12 23:59, already Dec 5 in UTC+14", at(23, 59, minus12),
			"2026-12-05", true},
		{"UTC-12 23:59, Dec 6", at(23, 59, minus12), "2026-12-06", false},
	} {
		line := tc.date + " full v0.54.0 abcdef1 alice 0\n"
		entries, problems := readReviews(strings.NewReader(line), tc.now)
		if got := len(entries) == 1 && len(problems) == 0; got != tc.ok {
			t.Errorf("%s: accepted = %v, want %v (%v)", tc.name, got, tc.ok,
				problems)
		}
	}
}

// errThenEOF returns its data, then one non-EOF error, then io.EOF,
// as a flaky read can.
type errThenEOF struct {
	data string
	err  error
	step int
}

func (stub *errThenEOF) Read(buffer []byte) (int, error) {
	stub.step++
	switch stub.step {
	case 1:
		return copy(buffer, stub.data), nil
	case 2:
		return 0, stub.err
	}
	return 0, io.EOF
}

func TestReadErrorAfterAFragmentIsAProblem(t *testing.T) {
	t.Parallel()
	source := &errThenEOF{
		data: "2026-12-01 full v0.54.0 abcdef1 alice 0",
		err:  errors.New("boom"),
	}
	entries, problems := readReviews(source, securityNow)
	if len(entries) != 0 {
		t.Errorf("entries = %v, want the truncated line dropped", entries)
	}
	if len(problems) != 1 || !strings.Contains(problems[0], "boom") {
		t.Errorf("problems = %q, want the read error", problems)
	}
}

func TestOversizedBlankPrefixIsAProblem(t *testing.T) {
	t.Parallel()
	log := daysAgo(5) + " full v0.54.0 abcdef1 alice 0\n" +
		strings.Repeat(" ", maxReviewLine+10) + "garbage\n"
	entries, problems := readReviews(strings.NewReader(log), securityNow)
	if len(entries) != 1 || len(problems) != 1 ||
		!strings.Contains(problems[0], "line 2") {
		t.Errorf("entries %v, problems %q", entries, problems)
	}
}
