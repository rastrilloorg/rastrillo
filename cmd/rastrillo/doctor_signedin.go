package main

import (
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The lines doctor prints about the test session -fix gives a sign-in
// time. They are user-facing copy, so a change goes through the copy
// review.
const (
	doctorSignedInUpgrade = `This test signs in with a session that ` +
		`has no sign-in time, which no longer counts as recent. ` +
		`rastrillo doctor -fix adds AuthTime: time.Now().`
	doctorSignedInLeft = `This test signs in with a session that has ` +
		`no sign-in time, which no longer counts as recent, and ` +
		`rastrillo doctor -fix does not recognise the line. Add ` +
		`AuthTime: time.Now() to the sessions.Session.`
	doctorEditedSignedIn = "its test session now has a sign-in time"
)

// untimedMint is the line the scaffold's api_test.go signed its test
// session in with, before a session with no AuthTime stopped counting
// as fresh; signedInFunc is the function it sits in.
const (
	untimedMint  = `cookie, err := signins.Mint(sessions.Session{Subject: "1"})`
	signedInFunc = "func signedInTokenPage("
)

// adviseOnSignedInTests gives the scaffold's test session a sign-in
// time in the tests beside the code, and in internal/<pkg>test where
// older apps keep them, building on an edit another step already made
// to the same file.
func (findings *report) adviseOnSignedInTests(dir, code string) {
	tests, _ := filepath.Glob(filepath.Join(code, "*_test.go"))
	older, _ := filepath.Glob(filepath.Join(dir, "internal", "*",
		"*_test.go"))
	tests = append(tests, older...)
	slices.Sort(tests)
	for _, path := range slices.Compact(tests) {
		src, edit := findings.editedOrRead(path)
		if src == "" {
			continue
		}
		edited, changed, left := timeTheTestSession(src)
		for _, line := range left {
			findings.advice = append(findings.advice, fmt.Sprintf(
				"%s:%d: %s", rel(dir, path), line, doctorSignedInLeft))
		}
		if !changed {
			continue
		}
		if edit != nil {
			edit.lib = []byte(edited)
		} else {
			body := []byte(src)
			findings.edit(path, body, edited)
		}
		findings.signedIn = append(findings.signedIn, path)
	}
}

// editedOrRead is the file as an earlier step left it, with that
// step's edit, else as it is on disk; "" when it cannot be read.
func (findings *report) editedOrRead(path string) (string, *vendoredFile) {
	for index := range findings.edits {
		if findings.edits[index].path == path {
			return string(findings.edits[index].lib), &findings.edits[index]
		}
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return "", nil
	}
	return string(body), nil
}

// timeTheTestSession adds AuthTime: time.Now() to the scaffold's mint
// in signedInTokenPage, and imports time beside testing. A file that
// already sets AuthTime there is left as it is. left holds the lines
// of another session in that function with no AuthTime, which doctor
// cannot edit safely; so does a file whose import block or result it
// cannot read, which is left whole.
func timeTheTestSession(src string) (edited string, changed bool,
	left []int) {
	lines := strings.Split(src, "\n")
	within := false
	for index, line := range lines {
		within = within && line != "}" ||
			strings.HasPrefix(line, signedInFunc)
		if !within || !strings.Contains(line, "sessions.Session{") ||
			setsAuthTime(lines[index:]) {
			continue
		}
		if strings.TrimSpace(line) != untimedMint {
			left = append(left, index+1)
			continue
		}
		indent := line[:len(line)-len(strings.TrimLeft(line, "\t"))]
		lines[index] = indent + strings.TrimSuffix(untimedMint, "})") +
			",\n" + indent + "\tAuthTime: time.Now()})"
		changed = true
	}
	if !changed {
		return src, false, left
	}
	return importingTime(strings.Join(lines, "\n"), src, left)
}

// setsAuthTime is whether the session literal starting on the first
// line sets AuthTime before it closes, on that line or one after.
func setsAuthTime(lines []string) bool {
	for _, line := range lines {
		if strings.Contains(line, "AuthTime") {
			return true
		}
		if strings.Contains(line, "}") {
			return false
		}
	}
	return false
}

// importingTime adds "time" beside "testing" in the import block and
// lets gofmt put it in order. Only a file gofmt already leaves alone
// is edited, so nothing else in it moves.
func importingTime(edited, src string, left []int) (string, bool,
	[]int) {
	const testingImport = "\n\t\"testing\"\n"
	const timeImport = "\n\t\"time\"\n"
	if !strings.Contains(edited, timeImport) {
		edited = strings.Replace(edited, testingImport,
			testingImport+"\t\"time\"\n", 1)
	}
	before, err := format.Source([]byte(src))
	formatted, failed := format.Source([]byte(edited))
	if err != nil || failed != nil || string(before) != src ||
		!strings.Contains(string(formatted), timeImport) {
		return src, false, append(left, mintLine(src))
	}
	return string(formatted), true, left
}

// mintLine is the line of the scaffold's mint in src.
func mintLine(src string) int {
	for index, line := range strings.Split(src, "\n") {
		if strings.TrimSpace(line) == untimedMint {
			return index + 1
		}
	}
	return 0
}

// upgradeNote is what doctor says about an edit -fix makes.
func (findings *report) upgradeNote(file vendoredFile) string {
	if note, ok := findings.headNotes[file.path]; ok {
		return note.before
	}
	switch {
	case slices.Contains(findings.signedIn, file.path):
		return doctorSignedInUpgrade
	case strings.HasSuffix(file.name, "_test.go"):
		return doctorTestUpgrade
	}
	return doctorLayoutUpgrade
}
