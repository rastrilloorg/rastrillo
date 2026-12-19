// Package mark draws an app's icons, link-preview card and web app
// manifest, from the app's name or from its own logo, in the theme's
// colours. Only the CLI imports it: the rasteriser it links is a
// build-time tool and has no place in a running app.
package mark

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode"

	"amadan.net/rastrillo/rastrillo/internal/seed"
	"amadan.net/rastrillo/rastrillo/internal/themecolour"
)

// The files under an app's static/ directory.
const (
	FaviconSVG = "favicon.svg"
	FaviconICO = "favicon.ico"
	TouchIcon  = "apple-touch-icon.png"
	Icon192    = "icon-192.png"
	Icon512    = "icon-512.png"
	Card       = "og.png"
	Manifest   = "site.webmanifest"
)

// Files maps a file name under static/ to its content.
type Files map[string][]byte

// marker tells a drawn favicon from an app's own logo, so doctor can
// suggest asking for the real one.
const marker = "<!-- drawn mark -->"

// Drawn draws every file from a mark generated from the app's name.
// The same name and theme always give the same bytes.
func Drawn(name string, theme themecolour.Theme) (Files, error) {
	if err := checkTheme(theme); err != nil {
		return nil, err
	}
	rng := seed.New(fold(name))
	body := shapes[rng.Between(0, len(shapes)-1)](rng)
	mark, err := newSVGArt([]byte(paint(squareSVG(body),
		theme.Accent.Light, theme.Background.Light)))
	if err != nil {
		return nil, err
	}
	card, err := newSVGArt([]byte(cardSVG(rng, body, theme)))
	if err != nil {
		return nil, err
	}
	return render(name, theme, layout{
		favicon: []byte(faviconSVG(body, theme)),
		mark:    mark,
		card:    card, cardW: cardWidth, cardH: cardHeight,
	})
}

// fold reduces the name to lower-case letters and digits, so "My App"
// in render.go and "my-app" in go.mod draw the same mark.
func fold(name string) string {
	folded := strings.Map(func(char rune) rune {
		if unicode.IsLetter(char) || unicode.IsDigit(char) {
			return unicode.ToLower(char)
		}
		return -1
	}, name)
	if folded == "" {
		return name
	}
	return folded
}

// IsDrawn reports whether a favicon.svg is a drawn mark rather than
// an app's own logo.
func IsDrawn(faviconSVG []byte) bool {
	return bytes.Contains(faviconSVG, []byte(marker))
}

// DataURI makes an SVG into a URI for an inline favicon. Percent-
// encoding only what a URI or an HTML attribute cannot carry keeps it
// far shorter than base64.
func DataURI(svg []byte) string {
	const digits = "0123456789ABCDEF"
	const unsafe = "\"%<>#&\\^`{|}"
	var uri strings.Builder
	uri.WriteString("data:image/svg+xml,")
	for _, char := range svg {
		if char > ' ' && char < 0x7f &&
			strings.IndexByte(unsafe, char) < 0 {
			uri.WriteByte(char)
			continue
		}
		uri.WriteByte('%')
		uri.WriteByte(digits[char>>4])
		uri.WriteByte(digits[char&15])
	}
	return uri.String()
}

func checkTheme(theme themecolour.Theme) error {
	for _, colour := range []string{theme.Accent.Light, theme.Accent.Dark,
		theme.Background.Light, theme.Background.Dark} {
		if _, err := parseHex(colour); err != nil {
			return err
		}
	}
	return nil
}

func parseHex(colour string) ([3]uint8, error) {
	var rgb [3]uint8
	bad := fmt.Errorf("mark: colour %q is not #rrggbb", colour)
	if len(colour) != 7 || colour[0] != '#' {
		return rgb, bad
	}
	if _, err := hex.Decode(rgb[:], []byte(colour[1:])); err != nil {
		return rgb, bad
	}
	return rgb, nil
}
