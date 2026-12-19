package mark

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"runtime"
	"testing"

	xdraw "golang.org/x/image/draw"
)

var red = color.NRGBA{R: 0xff, A: 0xff}

func encodedPNG(width, height int, colour color.Color) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	xdraw.Draw(img, img.Bounds(), image.NewUniform(colour),
		image.Point{}, xdraw.Src)
	return encodePNG(img)
}

func fromLogo(t *testing.T, logo []byte) Files {
	t.Helper()
	files, err := FromLogo(logo, "Acme", day)
	if err != nil {
		t.Fatalf("FromLogo: %v", err)
	}
	return files
}

// redBox is the bounding box of the clearly red pixels.
func redBox(img image.Image) image.Rectangle {
	var area image.Rectangle
	bounds := img.Bounds()
	for top := bounds.Min.Y; top < bounds.Max.Y; top++ {
		for left := bounds.Min.X; left < bounds.Max.X; left++ {
			if reddish(img.At(left, top)) {
				area = area.Union(image.Rect(left, top, left+1, top+1))
			}
		}
	}
	return area
}

func svgLogo(attrs, body string) []byte {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" ` +
		`xmlns:xlink="http://www.w3.org/1999/xlink" ` + attrs + `>` +
		body + `</svg>`)
}

func TestFromLogoFitsWithoutStretching(t *testing.T) {
	logos := map[string][]byte{
		// The brief's 1000×250 is under the 512 px minimum; this is
		// the same 4:1 at the smallest size FromLogo takes.
		"wide PNG": encodedPNG(2048, 512, red),
		"SVG with only width and height": svgLogo(
			`width="80" height="20"`,
			`<rect width="80" height="20" fill="#ff0000"/>`),
		"SVG drawn far past its viewBox": svgLogo(
			`viewBox="0 0 80 20"`, `<rect x="-500" y="-500" `+
				`width="1000" height="1000" fill="#ff0000"/>`),
	}
	for label, logo := range logos {
		files := fromLogo(t, logo)
		// 10% clear each side of 512 leaves 410 by 102.
		checkRed(t, label, files, Icon512, image.Rect(51, 205, 461, 307))
		checkRed(t, label, files, Card, image.Rect(360, 255, 840, 375))
		if IsDrawn(files[FaviconSVG]) {
			t.Errorf("%s: IsDrawn is true on a logo", label)
		}
		if len(files) != 7 {
			t.Errorf("%s: %d files, want 7", label, len(files))
		}
	}
}

// checkRed allows a pixel each way for anti-aliasing.
func checkRed(t *testing.T, label string, files Files, name string,
	want image.Rectangle) {
	t.Helper()
	got := redBox(decodePNG(t, files, name))
	if !got.In(want.Inset(-1)) || !want.Inset(1).In(got) {
		t.Errorf("%s: %s is red over %v, want %v", label, name, got, want)
	}
}

func TestFromLogoTakesATransparentPNGAndAJPEG(t *testing.T) {
	files := fromLogo(t, encodedPNG(600, 600, color.NRGBA{}))
	corner := decodePNG(t, files, TouchIcon).At(0, 0)
	if _, _, _, alpha := corner.RGBA(); alpha != 0xffff {
		t.Errorf("touch icon from a transparent logo has alpha %d",
			alpha>>8)
	}

	var photo bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 600, 600))
	if err := jpeg.Encode(&photo, img, nil); err != nil {
		t.Fatal(err)
	}
	fromLogo(t, photo.Bytes())
}

// A favicon.svg made from a PNG holds only an <image>, which the
// rasteriser skips: passed back in, it must not give blank icons.
func TestFromLogoTakesItsOwnFavicon(t *testing.T) {
	first := fromLogo(t, encodedPNG(2048, 512, red))
	second := fromLogo(t, first[FaviconSVG])
	checkRed(t, "round trip", second, Icon512,
		image.Rect(51, 205, 461, 307))
	checkRed(t, "round trip", second, Card, image.Rect(360, 255, 840, 375))
	if !bytes.Equal(first[FaviconSVG], second[FaviconSVG]) {
		t.Error("the favicon changed on the way round")
	}
}

// With any size but the picture's own, a browser shows the favicon
// differently from the icons drawn from the picture.
func TestFromLogoRefusesAnAlteredFavicon(t *testing.T) {
	favicon := embedSVG(canvas(512, 512, "#ff0000"))
	for _, change := range [][2]string{
		{`<image width="512"`, `<image width="0"`},
		{`<image width="512"`, `<image width="256"`},
		{`height="512"`, `height="128"`},
		{`viewBox="0 0 512 512"`, `viewBox="0 0 1024 512"`},
		{`viewBox="0 0 512 512"`, `viewBox="0 0 0 512"`},
	} {
		altered := bytes.Replace(favicon, []byte(change[0]),
			[]byte(change[1]), 1)
		if bytes.Equal(altered, favicon) {
			t.Fatalf("%s is not in the favicon", change[0])
		}
		_, err := FromLogo(altered, "Acme", day)
		if !errors.Is(err, ErrLogoFormat) {
			t.Errorf("%s: err = %v, want %v", change[1], err,
				ErrLogoFormat)
		}
	}
	oversized := encodedPNG(600, 600, red)
	wrapped := wrapPNG(600, 600,
		base64.StdEncoding.EncodeToString(oversized))
	if _, err := FromLogo([]byte(wrapped), "Acme", day); !errors.Is(err,
		ErrLogoFormat) {
		t.Errorf("600 px wrapper: err = %v, want %v", err, ErrLogoFormat)
	}
}

func TestFromLogoRefuses(t *testing.T) {
	var movie bytes.Buffer
	pal := image.NewPaletted(image.Rect(0, 0, 600, 600),
		color.Palette{color.Black, color.White})
	if err := gif.Encode(&movie, pal, nil); err != nil {
		t.Fatal(err)
	}
	const rect = `<rect width="10" height="10"/>`
	svg := func(body string) []byte {
		return svgLogo(`viewBox="0 0 10 10"`, rect+body)
	}
	cases := map[string]struct {
		logo []byte
		want error
	}{
		"small PNG": {encodedPNG(300, 300, color.Black), ErrLogoTooSmall},
		"text":      {svg(`<text>Acme</text>`), ErrLogoHasText},
		"filter":    {svg(`<filter id="f"/>`), ErrLogoHasText},
		"GIF":       {movie.Bytes(), ErrLogoFormat},
		"prose":     {[]byte("not a logo"), ErrLogoFormat},
		"no size":   {svgLogo("", rect), ErrLogoFormat},
		"no shapes": {svgLogo(`viewBox="0 0 10 10"`, ""), ErrLogoFormat},
		"picture beside shapes": {
			svg(`<image href="data:image/png;base64,AAAA"/>`),
			ErrLogoFormat},

		"script":        {svg(`<script>alert(1)</script>`), ErrLogoUnsafe},
		"handler":       {svg(`<g onclick="alert(1)"/>`), ErrLogoUnsafe},
		"root handler":  {svgLogo(`onload="a()"`, rect), ErrLogoUnsafe},
		"mixed case":    {svg(`<g OnLoad="alert(1)"/>`), ErrLogoUnsafe},
		"foreignObject": {svg(`<foreignObject/>`), ErrLogoUnsafe},
		"remote href": {svg(`<use href="https://example.com/a#b"/>`),
			ErrLogoUnsafe},
		"script link": {svg(`<a xlink:href="javascript:alert(1)"/>`),
			ErrLogoUnsafe},
		"HTML data": {svg(`<a href="data:text/html,hi"/>`), ErrLogoUnsafe},
		"animated link": {svg(`<set attributeName="xlink:href" ` +
			`to="javascript:alert(1)"/>`), ErrLogoUnsafe},
		"stylesheet": {append([]byte(`<?xml-stylesheet href="a.xsl"?>`),
			svg("")...), ErrLogoUnsafe},
		"DOCTYPE handler": {append([]byte(`<!DOCTYPE svg [<!ATTLIST svg `+
			`onload CDATA "alert(1)">]>`), svg("")...), ErrLogoUnsafe},

		"import": {svg(`<style>@IMPORT "https://example.com/a.css";` +
			`</style>`), ErrLogoUnsafe},
		"import cut by a comment": {svg(`<style>@imp<!-- -->ort ` +
			`"https://example.com/a.css";</style>`), ErrLogoUnsafe},
		"import in CDATA": {svg(`<style><![CDATA[@import "a.css";]]>` +
			`</style>`), ErrLogoUnsafe},
		"url in a style element": {svg(`<style>rect { fill: ` +
			`URL( "https://example.com/a.svg#b" ) }</style>`),
			ErrLogoUnsafe},
		"url in a style attribute": {svg(`<g style="fill: ` +
			`url('//example.com/a.svg#b')"/>`), ErrLogoUnsafe},
		"url in a presentation attribute": {svg(`<g ` +
			`fill="url(https://example.com/a.svg#b)"/>`), ErrLogoUnsafe},
		"second url": {svg(`<g style="fill:url(#b);mask:url(a.svg#b)"/>`),
			ErrLogoUnsafe},
		"url after one in a comment": {svg(`<style>/* url(#*/rect{` +
			`fill:url(https://example.com/a.svg#b) }</style>`),
			ErrLogoUnsafe},
		"image set": {svg(`<style>rect { mask: image-set(` +
			`"https://example.com/a.png" 1x) }</style>`), ErrLogoUnsafe},
		"escape in a style element": {svg(`<style>rect { fill: ` +
			`\75rl(https://example.com/a) }</style>`), ErrLogoUnsafe},
		"escape in a style attribute": {svg(`<g style="fill:` +
			`\75rl(https://example.com/a)"/>`), ErrLogoUnsafe},
		"escape in a presentation attribute": {svg(`<g fill=` +
			`"\75rl(https://example.com/a)"/>`), ErrLogoUnsafe},
	}
	for label, test := range cases {
		_, err := FromLogo(test.logo, "Acme", day)
		if !errors.Is(err, test.want) {
			t.Errorf("%s: err = %v, want %v", label, err, test.want)
		}
	}
}

func TestFromLogoTakesSafeLinks(t *testing.T) {
	const square = `<rect width="10" height="10"/>`
	for _, body := range []string{
		`<defs><rect id="a" width="10" height="10"/></defs>` +
			`<use xlink:href="#a"/>`,
		`<defs><linearGradient id="a"><stop offset="0"/>` +
			`</linearGradient></defs>` +
			`<rect width="10" height="10" fill="url(#a)"/>`,
		`<style>.a{fill:url("#b")}</style>` + square,
		square + `<g style="mask:url(data:image/png;base64,AAAA)"/>`,
		// An editor's own notes are not CSS.
		square + `<g xmlns:ink="https://example.com/ink" ` +
			`ink:file="C:\logo.png" data-name="a\b"/>`,
	} {
		logo := svgLogo(`viewBox="0 0 10 10"`, body)
		if _, err := FromLogo(logo, "Acme", day); err != nil {
			t.Errorf("%s: %v", body, err)
		}
	}
}

// A wrapped picture too big to be one of ours is refused by its header,
// since its pixels can take gigabytes.
func TestAHugeEmbeddedPictureIsNotDecoded(t *testing.T) {
	const side = 4000
	favicon := []byte(wrapPNG(side, side, base64.StdEncoding.EncodeToString(
		encodePNG(image.NewGray(image.Rect(0, 0, side, side))))))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, ok := embeddedPNG(favicon); ok {
		t.Error("a 4000 px picture passes for an embedded favicon")
	}
	runtime.ReadMemStats(&after)
	if took := after.TotalAlloc - before.TotalAlloc; took > side*side/2 {
		t.Errorf("took %d bytes to refuse it", took)
	}
}
