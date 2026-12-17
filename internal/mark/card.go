package mark

import (
	"fmt"
	"math"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/seed"
	"amadan.net/rastrillo/rastrillo/internal/themecolour"
)

// cardSVG draws the 1200×630 link preview: a backdrop of the seed's
// waves over a soft glow, as ui's stage art draws its own, with the
// mark centred at 280 px.
func cardSVG(rng *seed.Rand, body string, theme themecolour.Theme) string {
	accent, bg := theme.Accent.Light, theme.Background.Light
	return `<svg xmlns="http://www.w3.org/2000/svg" ` +
		`viewBox="0 0 1200 630">` +
		`<rect width="1200" height="630" fill="` + bg + `"/>` +
		backdrop(rng, accent, bg) + shadow(accent, bg) +
		`<g transform="translate(460 175) scale(4.375)">` +
		paint(tile+body, accent, bg) + `</g></svg>`
}

func backdrop(rng *seed.Rand, accent, bg string) string {
	lines := rng.Between(9, 13)
	half := rng.Between(90, 180)
	amp := rng.Between(14, 40)
	angle := rng.Between(-12, 12)
	cx, cy := rng.Between(240, 960), rng.Between(120, 510)

	var svg strings.Builder
	// Stacked solid circles, not opacity or a gradient, so every
	// renderer paints the same steps.
	for ring := 6; ring >= 1; ring-- {
		fmt.Fprintf(&svg, `<circle cx="%d" cy="%d" r="%d" fill="%s"/>`,
			cx, cy, ring*90, mix(bg, accent, 0.09-0.01*float64(ring)))
	}
	fmt.Fprintf(&svg, `<g fill="none" stroke="%s" stroke-width="2" `+
		`transform="rotate(%d 600 315)">`, mix(bg, accent, 0.3), angle)
	gap := 630 / (lines + 1)
	for line := 1; line <= lines; line++ {
		fmt.Fprintf(&svg, `<path d="M%d %dq%d %d %d 0`,
			-2*half, line*gap, half/2, -amp, half)
		for reach := -half; reach < 1400; reach += half {
			fmt.Fprintf(&svg, "t%d 0", half)
		}
		svg.WriteString(`"/>`)
	}
	svg.WriteString(`</g>`)
	return svg.String()
}

// shadow lifts the tile, which shares the card's colour, off the waves.
func shadow(accent, bg string) string {
	var svg string
	for index, share := range []float64{0.06, 0.1} {
		grow := 10 - 5*index
		side, round := 280+2*grow, 61+grow
		svg += fmt.Sprintf(`<rect x="%d" y="%d" width="%d" height="%d" `+
			`rx="%d" ry="%d" fill="%s"/>`, 460-grow, 175-grow+6,
			side, side, round, round, mix(bg, accent, share))
	}
	return svg
}

// mix is share of the way from one colour to another. Both were
// checked by checkTheme.
func mix(from, to string, share float64) string {
	start, _ := parseHex(from)
	end, _ := parseHex(to)
	var out [3]uint8
	for index := range out {
		low, high := float64(start[index]), float64(end[index])
		out[index] = uint8(math.Round(low + (high-low)*share))
	}
	return fmt.Sprintf("#%02x%02x%02x", out[0], out[1], out[2])
}
