package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// reviewInterval is how old the newest full review may be.
const reviewInterval = 90

// securityLog is the review log's path below an app's root.
var securityLog = filepath.Join(".rastrillo", "security-reviews.txt")

// reviewStatus is what the log says about whether a review is due.
type reviewStatus struct {
	// LastFull is the newest full review, whatever its line's place in
	// the file; LastAny is the newest of any kind.
	LastFull, LastAny time.Time
	Version           string // the rastrillo version of the newest full
	Open              int    // its open findings
	Due               bool
	Reasons           []string
	// Problems names each line that could not be read.
	Problems []string
	// VersionUnknown says why the required version cannot be compared:
	// "replace" or "go.mod". Empty when it can.
	VersionUnknown string
}

// reviewEntry is one readable line of the log.
type reviewEntry struct {
	date    time.Time
	full    bool
	version string
	open    int
}

// readSecurityReviews reads dir's log and judges it at now. A line it
// cannot read is a problem, never a review, and the rest still count.
func readSecurityReviews(
	dir string, mod requirement, now time.Time,
) reviewStatus {
	var status reviewStatus
	entries, problems := loadReviews(dir, now)
	status.Problems = problems
	var newest reviewEntry
	for _, entry := range entries {
		if entry.date.After(status.LastAny) {
			status.LastAny = entry.date
		}
		if entry.full && !entry.date.Before(newest.date) {
			newest = entry
		}
	}
	status.LastFull = newest.date
	status.Version, status.Open = newest.version, newest.open
	if mod.replaced != "" {
		status.VersionUnknown = "replace"
	}
	status.Reasons = dueReasons(status, mod, now)
	status.Due = len(status.Reasons) > 0
	return status
}

// markUnreadable records a failure outside the log's lines (go.mod,
// -init). Like a bad line, it can only make a review due, never current.
func (status *reviewStatus) markUnreadable(problem string) {
	status.Problems = append(status.Problems, problem)
	status.Due = true
	if !slices.Contains(status.Reasons, unreadableReason) {
		status.Reasons = append(status.Reasons, unreadableReason)
	}
}

const unreadableReason = "the log or go.mod could not be read"

// dueReasons is why a review is due, or nil.
func dueReasons(
	status reviewStatus, mod requirement, now time.Time,
) []string {
	if status.LastFull.IsZero() {
		return []string{"none recorded"}
	}
	var reasons []string
	if len(status.Problems) > 0 {
		reasons = append(reasons, unreadableReason)
	}
	if age := daysBetween(status.LastFull, now); age >= reviewInterval {
		reasons = append(reasons, fmt.Sprintf(
			"last full review is %d days old", age))
	}
	if release := upgradeFixes(status.Version, mod); release != "" {
		reasons = append(reasons, fmt.Sprintf(
			"reviewed on %s, before %s added security fixes",
			status.Version, release))
	}
	return reasons
}

// upgradeFixes is the release with security fixes that the app now
// requires and the review predates, or "". An upgrade without them
// needs no review; a replace makes the requirement meaningless.
func upgradeFixes(reviewed string, mod requirement) string {
	if mod.replaced != "" || !semver.IsValid(mod.version) {
		return ""
	}
	return advisoryCrossed(reviewed, mod.version)
}

// daysBetween counts whole days from then to now, never below zero.
func daysBetween(then, now time.Time) int {
	days := int(now.UTC().Sub(then) / (24 * time.Hour))
	return max(days, 0)
}

// maxReviewLine is the longest log line read, what bufio.Scanner allowed
// when this read the log that way. A longer comment is still skipped; a
// longer review line is a problem.
const maxReviewLine = bufio.MaxScanTokenSize

// loadReviews reads the log's lines. A missing file is no entries and
// no problems: that is "none recorded", not damage.
func loadReviews(dir string, now time.Time) ([]reviewEntry, []string) {
	file, err := os.Open(filepath.Join(dir, securityLog))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []string{fmt.Sprintf("can't read %s: %v", securityLog, err)}
	}
	defer file.Close()
	return readReviews(file, now)
}

// readReviews parses the log's lines from source.
func readReviews(source io.Reader, now time.Time) ([]reviewEntry, []string) {
	var entries []reviewEntry
	var problems []string
	reader := bufio.NewReader(source)
	for number := 1; ; number++ {
		text, tooLong, err := readLine(reader)
		if err != nil {
			if err != io.EOF {
				problems = append(problems, fmt.Sprintf(
					"can't read %s: %v", securityLog, err))
			}
			return entries, problems
		}
		line := strings.TrimSpace(text)
		if strings.HasPrefix(line, "#") || line == "" && !tooLong {
			continue
		}
		entry, err := parseReview(line, tooLong, now)
		if err != nil {
			problems = append(problems, fmt.Sprintf(
				"can't read line %d: %v", number, err))
			continue
		}
		entries = append(entries, entry)
	}
}

// readLine returns the next line, or reports that it was too long and
// skips to the newline after it, so the lines below are still read. Any
// error but io.EOF comes back as it is, even after a fragment: ReadSlice
// hands over the data and the error together, so none is swallowed.
func readLine(reader *bufio.Reader) (text string, tooLong bool, err error) {
	var line []byte
	got := false
	for {
		part, err := reader.ReadSlice('\n')
		got = got || len(part) > 0
		if len(line)+len(part) > maxReviewLine {
			tooLong = true
		} else {
			line = append(line, part...)
		}
		switch {
		case err == nil, err == io.EOF && got:
			return string(line), tooLong, nil
		case err != bufio.ErrBufferFull:
			return "", false, err
		}
	}
}

// earliestZone is the first place on Earth to reach each date.
var earliestZone = time.FixedZone("UTC+14", 14*3600)

// latestReviewDate is the last date a log line may carry: the date that
// has already begun somewhere on Earth, so a reviewer ahead of this
// machine is never rejected and no date that has begun nowhere passes.
func latestReviewDate(now time.Time) time.Time {
	year, month, day := now.In(earliestZone).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// parseReview reads <date> <full|partial> <version> <commit>
// <reviewer...> <open findings>.
func parseReview(
	line string, tooLong bool, now time.Time,
) (reviewEntry, error) {
	if tooLong {
		return reviewEntry{}, fmt.Errorf(
			"longer than %d bytes", maxReviewLine)
	}
	fields := strings.Fields(line)
	if len(fields) < 6 {
		return reviewEntry{}, fmt.Errorf(
			"expected 6 fields, found %d", len(fields))
	}
	date, err := time.Parse(time.DateOnly, fields[0])
	if err != nil {
		return reviewEntry{}, fmt.Errorf(
			"%q is not a YYYY-MM-DD date", fields[0])
	}
	if date.After(latestReviewDate(now)) {
		return reviewEntry{}, fmt.Errorf("%s is in the future", fields[0])
	}
	if fields[1] != "full" && fields[1] != "partial" {
		return reviewEntry{}, fmt.Errorf(
			"%q is not full or partial", fields[1])
	}
	if !strings.HasPrefix(fields[2], "v") || !semver.IsValid(fields[2]) {
		return reviewEntry{}, fmt.Errorf(
			"%q is not a version like v0.54.0", fields[2])
	}
	if !isCommit(fields[3]) {
		return reviewEntry{}, fmt.Errorf(
			"%q is not a commit of 7 to 40 hex digits", fields[3])
	}
	open, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil || open < 0 {
		return reviewEntry{}, fmt.Errorf(
			"%q is not a count of open findings", fields[len(fields)-1])
	}
	return reviewEntry{
		date: date, full: fields[1] == "full", version: fields[2], open: open,
	}, nil
}

// isCommit reports whether text is a short or full hex sha.
func isCommit(text string) bool {
	if len(text) < 7 || len(text) > 40 {
		return false
	}
	return strings.Trim(text, "0123456789abcdefABCDEF") == ""
}

// print writes the status: one line, then a line per unreadable entry.
func (status reviewStatus) print(out io.Writer) {
	fmt.Fprintln(out, status.line(time.Now()))
	for _, problem := range status.Problems {
		fmt.Fprintf(out, "  %s\n", problem)
	}
}

// line is the one-line status.
func (status reviewStatus) line(now time.Time) string {
	if status.LastFull.IsZero() {
		return "Security review: none recorded; review due " +
			"(skill/security.md)" + status.versionNote()
	}
	days := daysBetween(status.LastFull, now)
	line := fmt.Sprintf("Security review: last full %s on %s (%d %s ago)",
		status.LastFull.Format(time.DateOnly), status.Version, days,
		dayWord(days))
	line += status.versionNote()
	if status.Due {
		line += ", due: " + strings.Join(status.Reasons, "; ")
	}
	if status.Open > 0 {
		line += fmt.Sprintf(", %d open %s", status.Open,
			findingWord(status.Open))
	}
	return line
}

// versionNote says why the required version was not compared.
func (status reviewStatus) versionNote() string {
	if status.VersionUnknown == "" {
		return ""
	}
	return ", version unknown (" + status.VersionUnknown + ")"
}

func dayWord(count int) string {
	if count == 1 {
		return "day"
	}
	return "days"
}

func findingWord(count int) string {
	if count == 1 {
		return "finding"
	}
	return "findings"
}

// runSecurity implements `rastrillo security [-strict] [-init] [dir]`.
// It exits 1 only with -strict and only when a review is due, so the
// gate can show the status without failing on it.
func runSecurity(args []string, out io.Writer) error {
	fset := flag.NewFlagSet("security", flag.ContinueOnError)
	strict := fset.Bool("strict", false, "exit 1 when a security review is due")
	initLog := fset.Bool("init", false, "write "+securityLog+" if it is absent")
	if err := fset.Parse(args); err != nil {
		return exitError{code: 2}
	}
	dir := "."
	if rest := fset.Args(); len(rest) > 0 {
		dir = rest[0]
	}
	var failures []string
	if *initLog {
		if err := writeSecurityLog(dir); err != nil {
			failures = append(failures, fmt.Sprintf(
				"can't write %s: %v", securityLog, err))
		}
	}
	mod, err := readRequirement(dir, rastrilloModule)
	status := readSecurityReviews(dir, mod, time.Now())
	if err != nil {
		status.VersionUnknown = "go.mod"
		failures = append(failures, err.Error())
	}
	for _, failure := range failures {
		status.markUnreadable(failure)
	}
	status.print(out)
	if *strict && status.Due {
		return exitError{code: 1}
	}
	return nil
}

// writeSecurityLog writes the header-only log unless one is there.
func writeSecurityLog(dir string) error {
	path := filepath.Join(dir, securityLog)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = io.WriteString(file, securityReviewsTemplate)
	return errors.Join(err, file.Close())
}
