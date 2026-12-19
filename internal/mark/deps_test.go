package mark

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// The rasteriser is a build-time tool: an app must never link it, so
// only the CLI may reach this package.
func TestOnlyTheCLIImportsMark(t *testing.T) {
	if testing.Short() {
		t.Skip("lists every package's dependencies")
	}
	const module = "amadan.net/rastrillo/rastrillo"
	const rasteriser = " github.com/srwiley/"
	cmd := exec.Command("go", "list",
		"-f", "{{.ImportPath}}{{range .Deps}} {{.}}{{end}}", "./...")
	cmd.Dir = "../.."
	out, err := cmd.Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		t.Fatalf("go list: %v\n%s", err, exit.Stderr)
	}
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	listed := false
	for line := range strings.Lines(string(out)) {
		pkg, deps, _ := strings.Cut(strings.TrimSpace(line), " ")
		uses := strings.Contains(" "+deps, rasteriser)
		switch {
		case pkg == module+"/internal/mark":
			listed = uses
		case pkg == module+"/cmd/rastrillo",
			strings.HasPrefix(pkg, module+"/cmd/rastrillo/"):
		case uses:
			t.Errorf("%s depends on%s…", pkg, rasteriser)
		}
	}
	if !listed {
		t.Errorf("internal/mark does not list%s…, so this test "+
			"would miss it elsewhere", rasteriser)
	}
}
