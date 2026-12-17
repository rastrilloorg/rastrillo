package mark

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"amadan.net/rastrillo/rastrillo/internal/seed"
	"amadan.net/rastrillo/rastrillo/internal/themecolour"
)

// A mark is written with {A} for the accent and {B} for the
// background, and painted twice: with the light colours for the PNGs,
// and in favicon.svg, whose classes let a media query swap in the dark
// ones. The rasteriser reads no <style>, so the PNGs come from the
// painted copy without one.
const (
	svgOpen = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">`
	tile    = `<rect class="b" width="64" height="64" rx="14" ry="14" ` +
		`fill="{B}"/>`
	fillA = `class="a" fill="{A}"`
	fillB = `class="b" fill="{B}"`
)

func squareSVG(body string) string {
	return svgOpen + tile + body + "</svg>"
}

func faviconSVG(body string, theme themecolour.Theme) string {
	style := fmt.Sprintf(`<style>@media (prefers-color-scheme: dark)`+
		`{.a{fill:%s}.b{fill:%s}}</style>`,
		theme.Accent.Dark, theme.Background.Dark)
	return paint(svgOpen+"\n"+marker+"\n"+style+"\n"+tile+body+"</svg>\n",
		theme.Accent.Light, theme.Background.Light)
}

func paint(svg, accent, background string) string {
	return strings.NewReplacer("{A}", accent, "{B}", background).Replace(svg)
}

// shapes are the mark's families. Each fills one to three shapes in a
// 64-unit square, chunky enough to read at 16 px, always covering the
// centre and keeping at least 8 units clear of the edge. The family
// and its proportions and direction come from the name's seed. None
// is stroked: the rasteriser thickens strokes at 16 px.
var shapes = []func(*seed.Rand) string{
	moon, orbit, leaf, quarter, triangle, bars, ring, pair,
}

// moon is a disc with a bite taken from its rim.
func moon(rng *seed.Rand) string {
	disc, bite := between(rng, 17, 20), between(rng, 9, 12)
	reach := disc - between(rng, 0, 3)
	dx, dy := compass(rng.Between(0, 7))
	return circle(32, 32, disc, fillA) +
		circle(32+reach*dx, 32+reach*dy, bite, fillB)
}

// orbit is a disc with a satellite, the pair centred as one.
func orbit(rng *seed.Rand) string {
	core, sat := between(rng, 11, 14), between(rng, 5, 6)
	gap := between(rng, 3, 4)
	dx, dy := compass(rng.Between(0, 7))
	back := gap/2 + sat
	out := core + gap + sat - back
	return circle(32-back*dx, 32-back*dy, core, fillA) +
		circle(32+out*dx, 32+out*dy, sat, fillA)
}

// leaf is a pointed oval, sometimes with a seed beside it.
func leaf(rng *seed.Rand) string {
	half, width := between(rng, 19, 22), between(rng, 10, 13)
	radius := (half*half + width*width) / (2 * width)
	dx, dy := compass(rng.Between(0, 3))
	x0, y0, x1, y1 := 32-half*dx, 32-half*dy, 32+half*dx, 32+half*dy
	arc := " A" + num(radius) + " " + num(radius) + " 0 0 1 "
	svg := `<path ` + fillA + ` d="M` + pt(x0, y0) + arc + pt(x1, y1) +
		arc + pt(x0, y0) + `Z"/>`
	if rng.Between(0, 1) == 1 {
		side := 2*between(rng, 0, 1) - 1
		off := width + 7
		svg += circle(32-dy*off*side, 32+dx*off*side, 4, fillA)
	}
	return svg
}

// quarter is a quarter disc, sometimes with a dot in its empty corner.
func quarter(rng *seed.Rand) string {
	side := between(rng, 32, 36)
	near, far := 32-side/2, 32+side/2
	svg := `<path ` + fillA + ` d="M` + pt(near, far) + " L" +
		pt(near, near) + " A" + num(side) + " " + num(side) +
		" 0 0 1 " + pt(far, far) + `Z"/>`
	if rng.Between(0, 1) == 1 {
		in := (side*math.Sqrt2 - side - 8) / math.Sqrt2
		svg += circle(far-in, near+in, 4.5, fillA)
	}
	return rotate(svg, rng.Between(0, 3)*90)
}

// triangle points one of four ways, its corners rounded by curves.
func triangle(rng *seed.Rand) string {
	half, height := between(rng, 16, 19), between(rng, 29, 33)
	// Lifted a little, because a triangle centred on its box looks low.
	top := 32 - height/2 - height/12
	corners := [3][2]float64{{32, top}, {32 + half, top + height},
		{32 - half, top + height}}
	toward := func(from, to [2]float64) string {
		const cut = 4
		dx, dy := to[0]-from[0], to[1]-from[1]
		length := math.Hypot(dx, dy)
		return pt(from[0]+dx*cut/length, from[1]+dy*cut/length)
	}
	path := "M" + toward(corners[0], corners[1])
	for step := 1; step <= 3; step++ {
		prev, cur, next := corners[step-1], corners[step%3],
			corners[(step+1)%3]
		path += " L" + toward(cur, prev) + " Q" + pt(cur[0], cur[1]) +
			" " + toward(cur, next)
	}
	return rotate(`<path `+fillA+` d="`+path+`Z"/>`,
		rng.Between(0, 3)*90)
}

// bars is three rounded bars of different lengths on one baseline.
func bars(rng *seed.Rand) string {
	var svg string
	for index, height := range []int{rng.Between(12, 34),
		rng.Between(22, 34), rng.Between(12, 34)} {
		svg += fmt.Sprintf(`<rect %s x="%d" y="%d" width="8" `+
			`height="%d" rx="4" ry="4"/>`,
			fillA, 14+14*index, 50-height, height)
	}
	return rotate(svg, rng.Between(0, 3)*90)
}

// ring is an open ring around a dot, its band outlined with round
// ends.
func ring(rng *seed.Rand) string {
	radius, width := between(rng, 17, 19), between(rng, 5, 7)
	start := between(rng, 0, 7) * 45
	end := start + between(rng, 5, 6)*45
	out, in, tip := radius+width/2, radius-width/2, width/2
	at := func(distance, degrees float64) string {
		dx, dy := unit(degrees)
		return pt(32+distance*dx, 32+distance*dy)
	}
	arc := func(radius float64, large, sweep int) string {
		return fmt.Sprintf(" A%s %s 0 %d %d ", num(radius), num(radius),
			large, sweep)
	}
	path := "M" + at(out, start) + arc(out, 1, 1) + at(out, end) +
		arc(tip, 0, 1) + at(in, end) + arc(in, 1, 0) + at(in, start) +
		arc(tip, 0, 1) + at(out, start)
	return `<path ` + fillA + ` d="` + path + `Z"/>` +
		circle(32, 32, between(rng, 6, 8), fillA)
}

// pair is two overlapping discs, the second cut from the first by a
// seam of background.
func pair(rng *seed.Rand) string {
	radius, off := between(rng, 13, 15), between(rng, 6, 8)
	dx, dy := compass(rng.Between(0, 7))
	return circle(32-off*dx, 32-off*dy, radius, fillA) +
		circle(32+off*dx, 32+off*dy, radius+2, fillB) +
		circle(32+off*dx, 32+off*dy, radius-2, fillA)
}

func between(rng *seed.Rand, lo, hi int) float64 {
	return float64(rng.Between(lo, hi))
}

func circle(cx, cy, radius float64, attrs string) string {
	return `<circle ` + attrs + ` cx="` + num(cx) + `" cy="` + num(cy) +
		`" r="` + num(radius) + `"/>`
}

func rotate(svg string, degrees int) string {
	if degrees == 0 {
		return svg
	}
	return fmt.Sprintf(`<g transform="rotate(%d 32 32)">%s</g>`,
		degrees, svg)
}

// compass is the unit vector for one of eight directions, clockwise
// from east.
func compass(point int) (float64, float64) {
	return unit(float64(point) * 45)
}

func unit(degrees float64) (float64, float64) {
	rad := degrees * math.Pi / 180
	return math.Cos(rad), math.Sin(rad)
}

func pt(left, top float64) string { return num(left) + " " + num(top) }

// num rounds to two places, enough at 512 px, and keeps -0 out.
func num(value float64) string {
	value = math.Round(value*100) / 100
	if value == 0 {
		value = 0
	}
	return strconv.FormatFloat(value, 'f', -1, 64)
}
