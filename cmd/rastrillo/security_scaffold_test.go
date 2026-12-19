package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every new app tells its agent to run the security status and where
// the topic is. A bare app has no AGENTS.md, so its README does. The
// text is the app's own and names no model.
func TestScaffoldAsksForSecurityReview(t *testing.T) {
	variants := []struct {
		name  string
		args  []string
		agent string
		run   string
	}{
		{"full", nil, "AGENTS.md", "make security"},
		{"magic", []string{"--auth=magic"}, "AGENTS.md",
			"make security"},
		{"bare", []string{"--scaffold", "bare"}, "README.md",
			"cmd/rastrillo security"},
		{"plain", []string{"--scaffold", "bare",
			"--design-system=false"}, "README.md",
			"cmd/rastrillo security"},
	}
	models := regexp.MustCompile(`(?i)fable|opus|sonnet|haiku|glm|gemini|` +
		`astra|luna|gpt-\d`)
	for _, variant := range variants {
		t.Run(variant.name, func(t *testing.T) {
			dir, err := runNewInTemp(t, append(variant.args, "app")...)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "app", variant.agent))
			if err != nil {
				t.Fatal(err)
			}
			text := strings.Join(strings.Fields(string(raw)), " ")
			for _, want := range []string{"rastrillo security",
				"skill/security.md", "first public deploy",
				"security upgrade", "90 days", variant.run} {
				if !strings.Contains(text, want) {
					t.Errorf("%s lacks %q", variant.agent, want)
				}
			}
			if found := models.FindString(text); found != "" {
				t.Errorf("%s names a model: %q", variant.agent, found)
			}
		})
	}
}
