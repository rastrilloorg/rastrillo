package securityreview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAreasNameOnlyPathsInTheTree holds areas.txt to the checkout it
// sits in, as run.sh does before any review starts: a line naming a
// path this tree lacks stops the run. The v0.52.1 backport carried two
// such lines over from main (outbox, internal/joinedcss).
func TestAreasNameOnlyPathsInTheTree(t *testing.T) {
	for _, line := range strings.Split(readFile(t, "areas.txt"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		path := filepath.Join("..", "..", fields[1])
		if _, err := os.Stat(path); err != nil {
			t.Errorf("areas.txt names %s, which this tree does not have",
				fields[1])
		}
	}
}
