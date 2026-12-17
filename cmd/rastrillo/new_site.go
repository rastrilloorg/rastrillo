package main

import (
	"fmt"
	"html"
	"maps"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/mark"
	"amadan.net/rastrillo/rastrillo/internal/themecolour"
)

// placeholderDescription is the description a new app starts with, for
// its author to replace. It is user-facing copy, so a change to it goes
// through the copy review.
func placeholderDescription(title string) string {
	return fmt.Sprintf("Welcome to %s.", title)
}

// addMark adds to static, a new app's vendored files, the icons, preview
// card and web manifest drawn from the app's name in its theme's
// colours. They differ in every app, so they are not in
// ui.VendoredAssets, whose files the app's tests and doctor compare.
func addMark(static map[string][]byte, title string) error {
	theme, ok := themecolour.Parse(static["theme.css"])
	if !ok {
		return fmt.Errorf("cannot draw %s's icons: no colours in its "+
			"theme.css", title)
	}
	drawn, err := mark.Drawn(title, theme)
	maps.Copy(static, drawn)
	return err
}

// faviconWidth keeps each line faviconConst writes within 80 columns,
// "const favicon = " and the " +" at the end of it included.
const faviconWidth = 60

// faviconConst is the plain bare app's favicon constant: its drawn mark
// as the data after "data:image/svg+xml,", a string over several lines.
func faviconConst(faviconSVG []byte) string {
	_, data, _ := strings.Cut(mark.DataURI(faviconSVG), ",")
	var lines []string
	for len(data) > faviconWidth {
		lines = append(lines, `"`+data[:faviconWidth]+`"`)
		data = data[faviconWidth:]
	}
	lines = append(lines, `"`+data+`"`)
	return "const favicon = " + strings.Join(lines, " +\n\t")
}

// rawHTML escapes text for HTML inside a Go raw string, which a backtick
// would end.
func rawHTML(text string) string {
	return strings.ReplaceAll(html.EscapeString(text), "`", "&#96;")
}
