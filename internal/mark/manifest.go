package mark

import (
	"encoding/json"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/themecolour"
)

type manifestIcon struct {
	Src   string `json:"src"`
	Sizes string `json:"sizes"`
	Type  string `json:"type"`
}

// manifestJSON is site.webmanifest. The icon paths are relative, so
// they resolve beside the manifest under any base path. Both colours
// are the page background, so a browser's own chrome and splash match
// the page rather than shouting the accent.
func manifestJSON(name string, theme themecolour.Theme) ([]byte, error) {
	manifest := struct {
		Name             string         `json:"name"`
		ShortName        string         `json:"short_name"`
		Icons            []manifestIcon `json:"icons"`
		ThemeColour      string         `json:"theme_color"`
		BackgroundColour string         `json:"background_color"`
		Display          string         `json:"display"`
	}{
		Name:      name,
		ShortName: shortName(name),
		Icons: []manifestIcon{
			{Icon192, "192x192", "image/png"},
			{Icon512, "512x512", "image/png"},
		},
		ThemeColour:      theme.Background.Light,
		BackgroundColour: theme.Background.Light,
		Display:          "browser",
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

// shortName fits the name under an icon on a home screen, which shows
// about twelve characters.
func shortName(name string) string {
	runes := []rune(strings.TrimSpace(name))
	if len(runes) > 12 {
		runes = runes[:12]
	}
	return strings.TrimSpace(string(runes))
}
