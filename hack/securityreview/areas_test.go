package securityreview

import (
	"bytes"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// outside is what list_packages in run.sh leaves out too. Change both
// together.
var outside = regexp.MustCompile(
	`^(examples|bench|hack)(/|$)|(^|/)testdata(/|$)`)

// entry is a line that run.sh accepts: an area and a path, or a skip
// with its reason.
var entry = regexp.MustCompile(`^(?:a[1-7] (\S+)|skip (\S+) \S.*)$`)

// TestEveryPackageHasAnArea fails in the change that adds a package,
// not months later, when run.sh refuses to start the next review.
func TestEveryPackageHasAnArea(t *testing.T) {
	placed := placedPaths(t)
	for _, path := range packages(t) {
		if !outside.MatchString(path) && !placed[path] {
			t.Errorf("areas.txt does not place %s: "+
				"give it an area, or a skip with the reason", path)
		}
	}
}

func placedPaths(t *testing.T) map[string]bool {
	t.Helper()
	placed := map[string]bool{}
	for line := range strings.Lines(readFile(t, "areas.txt")) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		found := entry.FindStringSubmatch(line)
		if found == nil {
			t.Errorf("areas.txt: %q is neither \"a1 path\" to \"a7 "+
				"path\" nor \"skip path reason\"", line)
			continue
		}
		placed[found[1]+found[2]] = true
	}
	return placed
}

// packages lists every package of the module by its directory, with "."
// for the root.
func packages(t *testing.T) []string {
	t.Helper()
	list := exec.Command("go", "list", "-tags", "browser", "-f",
		"{{.Module.Path}} {{.ImportPath}}", "./...")
	list.Dir = "../.."
	var problem bytes.Buffer
	list.Stderr = &problem
	out, err := list.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, problem.String())
	}
	var paths []string
	for line := range strings.Lines(string(out)) {
		module, path, _ := strings.Cut(strings.TrimSpace(line), " ")
		path = strings.TrimPrefix(strings.TrimPrefix(path, module), "/")
		if path == "" {
			path = "."
		}
		paths = append(paths, path)
	}
	return paths
}
