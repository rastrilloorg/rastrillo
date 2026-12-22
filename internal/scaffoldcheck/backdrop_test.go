package scaffoldcheck

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Every new app's sign-in page had the same pattern behind it, drawn
// from the word "rastrillo". Each now has its own, and its AGENTS.md
// says to brand the page. The check it passes says so too.
func TestSigninPageStartsAsTheAppsOwn(t *testing.T) {
	t.Parallel()
	signs := newApp(t, "plumbus", "--auth=signin")
	stage := newApp(t, "frobnitz", "--shell=stage")
	const drawn = `{{block "backdrop" .}}{{stageArt %q}}{{end}}`
	for path, want := range map[string]string{
		filepath.Join(signs, "internal", "plumbus", "templates",
			"stage.html"): fmt.Sprintf(drawn, "plumbus"),
		filepath.Join(stage, "internal", "frobnitz", "templates",
			"layout.html"): fmt.Sprintf(drawn, "frobnitz"),
		filepath.Join(signs, "AGENTS.md"): "brand its sign-in screen",
	} {
		if !strings.Contains(readFile(t, path), want) {
			t.Errorf("%s does not hold %q", path, want)
		}
	}
	checked := run(t, signs, rastrilloBinary, "generate", "--check",
		"--templates=false")
	if !strings.Contains(checked, "stock sign-in backdrop") {
		t.Errorf("a passing check does not name the backdrop:\n%s", checked)
	}
}
