package securityreview

import (
	"os"
	"strings"
	"testing"
)

// TestA6CarriesTheShippedBrief keeps the brief the A6 area hands its
// reviewers equal to the one skill/security.md ships to apps.
func TestA6CarriesTheShippedBrief(t *testing.T) {
	shipped := fencedBrief(t, readFile(t, "../../skill/security.md"))
	area := readFile(t, "a6-apps.md")
	if !strings.HasSuffix(area, "\n\n"+shipped) {
		t.Fatal("a6-apps.md does not end with the brief fenced in " +
			"skill/security.md; copy the block's text over it")
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// fencedBrief is the text of the code fence under "## The brief".
func fencedBrief(t *testing.T, doc string) string {
	t.Helper()
	_, rest, found := strings.Cut(doc, "\n## The brief\n")
	if !found {
		t.Fatal("skill/security.md has no '## The brief' section")
	}
	_, rest, found = strings.Cut(rest, "\n```text\n")
	if !found {
		t.Fatal("the brief has no ```text fence")
	}
	brief, _, found := strings.Cut(rest, "\n```\n")
	if !found {
		t.Fatal("the brief's fence is not closed")
	}
	return brief + "\n"
}
