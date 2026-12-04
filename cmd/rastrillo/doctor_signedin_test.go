package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// untimedAPITest is the api_test.go rastrillo new wrote before a
// session with no AuthTime stopped counting as fresh (v0.53.0), and
// timedAPITest the one it writes since, with the same two edits the
// scaffold made.
func untimedAPITest(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile("testdata/signedin/api_test-0.53.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func timedAPITest(t *testing.T) string {
	t.Helper()
	timed := strings.NewReplacer(
		untimedMint, `cookie, err := signins.Mint(sessions.Session{`+
			`Subject: "1",`+"\n\t\tAuthTime: time.Now()})",
		"\t\"testing\"\n", "\t\"testing\"\n\t\"time\"\n",
	).Replace(untimedAPITest(t))
	if strings.Count(timed, "AuthTime: time.Now()") != 1 ||
		strings.Count(timed, "\t\"time\"\n") != 1 {
		t.Fatal("the scaffold's api_test.go no longer has the mint and " +
			"imports this test edits")
	}
	return timed
}

// withAPITest is doctorApp with api_test.go beside the code.
func withAPITest(t *testing.T, body string) (dir, path string) {
	t.Helper()
	dir = doctorApp(t, rastrilloVersion(), "day")
	path = filepath.Join(dir, "internal", "demoapp", "api_test.go")
	mustWrite(t, path, body)
	return dir, path
}

// An app made before the change has a test session with no sign-in
// time, which RequireFresh now refuses: doctor says so, and -fix makes
// the file the scaffold writes today.
func TestFixGivesTheScaffoldsTestSessionASignInTime(t *testing.T) {
	dir, path := withAPITest(t, untimedAPITest(t))
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	advice := "internal/demoapp/api_test.go: " + doctorSignedInUpgrade
	if output := printed(report, false); !strings.Contains(output, advice) {
		t.Errorf("doctor did not say %q:\n%s", advice, output)
	}
	output := fixed(t, dir, false)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != timedAPITest(t) {
		t.Errorf("-fix wrote\n%s\nwant the scaffold's\n%s", body,
			timedAPITest(t))
	}
	edited := "  edited      internal/demoapp/api_test.go (" +
		doctorEditedSignedIn + ")"
	if !strings.Contains(output, edited) {
		t.Errorf("-fix did not say %q:\n%s", edited, output)
	}
}

// A file that already gives its session a sign-in time, as one made
// after the change does, is left exactly as it is.
func TestFixLeavesATestSessionThatHasASignInTime(t *testing.T) {
	dir, path := withAPITest(t, timedAPITest(t))
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(report.edits)+len(report.advice) > 0 {
		t.Fatalf("doctor would change a file that sets AuthTime:\n%s",
			printed(report, false))
	}
	before := filesUnder(t, dir)
	output := fixed(t, dir, false)
	if !strings.Contains(output, "Nothing re-copied") {
		t.Errorf("-fix on a current app said:\n%s", output)
	}
	sameFiles(t, before, filesUnder(t, dir))
	if body, _ := os.ReadFile(path); string(body) != timedAPITest(t) {
		t.Errorf("-fix changed api_test.go:\n%s", body)
	}
}

// A session doctor does not recognise is pointed out, never edited.
func TestFixPointsOutATestSessionItCannotEdit(t *testing.T) {
	changed := strings.Replace(untimedAPITest(t), untimedMint,
		`cookie, err := signins.Mint(sessions.Session{Subject: "7"})`, 1)
	dir, path := withAPITest(t, changed)
	report, err := diagnose(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	output := printed(report, false)
	if len(report.edits) > 0 || !strings.Contains(output,
		"internal/demoapp/api_test.go:") ||
		!strings.Contains(output, doctorSignedInLeft) {
		t.Fatalf("doctor on an unrecognised session said:\n%s", output)
	}
	fixed(t, dir, false)
	if body, _ := os.ReadFile(path); string(body) != changed {
		t.Errorf("-fix edited a line it does not recognise:\n%s", body)
	}
}
