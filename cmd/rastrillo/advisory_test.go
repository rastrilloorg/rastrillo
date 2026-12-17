package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAdvisoryCrossed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		reviewed, required, want string
	}{
		{"v0.53.0", "v0.55.0", "v0.55.0"},
		{"v0.53.0", "v0.58.0", "v0.55.0"},
		{"v0.52.0", "v0.52.1", "v0.52.1"},
		{"v0.52.0", "v0.53.0", ""},
		{"v0.52.1", "v0.55.0", ""},
		{"v0.55.0", "v0.58.2", ""},
		{"v0.58.0", "v0.60.0", "v0.59.0"},
		{"v0.53.0", "v0.60.0", "v0.55.0"},
		{"v0.60.0", "v0.53.0", ""},
		{"v0.59.0", "v0.59.0", ""},
		{"v0.54.0", "v0.52.1", "v0.52.1"},
	} {
		got := advisoryCrossed(tc.reviewed, tc.required)
		if got != tc.want {
			t.Errorf("advisoryCrossed(%s, %s) = %q, want %q",
				tc.reviewed, tc.required, got, tc.want)
		}
	}
}

// TestAdvisoriesMatchTheChangelog fails the release prep that names a
// security release in CHANGELOG.md but not in advisories, which would
// let apps upgrade across it without a review.
func TestAdvisoriesMatchTheChangelog(t *testing.T) {
	path := filepath.Join(repoRootForVersion(t), "CHANGELOG.md")
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var marked []string
	version := ""
	for line := range strings.Lines(string(text)) {
		if heading, ok := strings.CutPrefix(line, "## "); ok {
			version = strings.TrimSpace(heading)
			continue
		}
		if !strings.HasPrefix(version, "v") ||
			slices.Contains(marked, version) {
			continue
		}
		if strings.HasPrefix(line, "### Security advisory") ||
			strings.HasPrefix(line, "**Fixed (security)") {
			marked = append(marked, version)
		}
	}
	var listed []string
	for _, fix := range advisories {
		listed = append(listed, fix...)
	}
	// One release may fix two advisories and so appear in two rows.
	slices.Sort(marked)
	slices.Sort(listed)
	listed = slices.Compact(listed)
	if !slices.Equal(marked, listed) {
		t.Errorf("CHANGELOG.md marks security releases %v; "+
			"advisories lists %v", marked, listed)
	}
}
