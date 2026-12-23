package main

import (
	"fmt"
	"os"

	"amadan.net/rastrillo/rastrillo/internal/themecolour"
)

// init answers `skilleval accent <theme.css>`, as incard.go's does, for
// look.check.sh: a shell pattern counts an accent in a comment or in a
// rule the icons never read.
func init() {
	if len(os.Args) == 3 && os.Args[1] == "accent" {
		os.Exit(printAccent(os.Args[2]))
	}
}

// printAccent writes the theme's accent, light then dark. It exits 1
// when the theme has none that rastrillo brand could draw icons from.
func printAccent(path string) int {
	css, err := os.ReadFile(path)
	if err != nil {
		os.Stderr.WriteString("accent: " + err.Error() + "\n")
		return 1
	}
	theme, ok := themecolour.Parse(css)
	if !ok {
		os.Stderr.WriteString("accent: " + path + " has no accent and " +
			"background as light-dark(#hex, #hex) in its first :root\n")
		return 1
	}
	fmt.Println(theme.Accent.Light, theme.Accent.Dark)
	return 0
}
