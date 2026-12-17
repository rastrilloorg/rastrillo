package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// doctorNoDesignMsg is the line doctor prints for an app with no
// design system, such as a bare app scaffolded without it.
const doctorNoDesignMsg = "No design system here (no static files or " +
	"templates), so there is nothing to compare."

// withoutDesignSystem reports whether the app at dir, which has no
// static files, has no layout either. That is an app without a design
// system (bare's --design-system=false), not a broken one, and failing
// on it stopped even --probe's locale check. A layout with nothing
// vendored is still the error: its pages link files that are gone.
// The root templates/ is looked in too, as findStaticDir looks in the
// root static/ that older apps keep beside it.
func withoutDesignSystem(dir string) bool {
	layouts, _ := filepath.Glob(filepath.Join(dir, "internal", "*",
		"templates", "layout.html"))
	_, err := os.Stat(filepath.Join(dir, "templates", "layout.html"))
	return layouts == nil && err != nil
}

func (findings *report) printNoDesign(output io.Writer) {
	fmt.Fprintf(output, "rastrillo doctor: %s\n  %s\n", findings.module,
		doctorNoDesignMsg)
	findings.printPlainHead(output)
}
