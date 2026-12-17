package mark

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"regexp"

	xdraw "golang.org/x/image/draw"

	"amadan.net/rastrillo/rastrillo/internal/themecolour"
)

var (
	ErrLogoTooSmall = errors.New("the logo is under 512 px on its " +
		"short side")
	ErrLogoHasText = errors.New("the logo SVG has text or a filter, " +
		"which cannot be drawn")
	ErrLogoUnsafe = errors.New("the logo SVG can run a script or " +
		"load something from elsewhere")
	ErrLogoFormat = errors.New("the logo is not an SVG, PNG or JPEG " +
		"that can be drawn")
)

// minLogoSide keeps a raster logo sharp in the 512 px manifest icon.
const minLogoSide = 512

// FromLogo makes every file from an app's own logo, an SVG, PNG or
// JPEG told apart by content. Each icon is the logo fitted with 10%
// clear all round on the theme background; the card centres it in a
// box of up to 480×360.
func FromLogo(logo []byte, name string,
	theme themecolour.Theme) (Files, error) {
	if err := checkTheme(theme); err != nil {
		return nil, err
	}
	favicon, picture, err := readLogo(logo)
	if err != nil {
		return nil, err
	}
	return render(name, theme, layout{
		favicon: favicon,
		mark:    picture, pad: 0.1,
		card: picture, cardW: 480, cardH: 360,
	})
}

// readLogo is the logo as a favicon.svg and as a picture to draw.
func readLogo(logo []byte) ([]byte, art, error) {
	if img, ok := embeddedPNG(logo); ok {
		return logo, rasterArt{img}, nil
	}
	if isSVG(logo) {
		if err := checkSVG(logo); err != nil {
			return nil, nil, err
		}
		picture, err := newSVGArt(logo)
		return logo, picture, err
	}
	img, err := decodeRaster(logo)
	if err != nil {
		return nil, nil, err
	}
	size := img.Bounds().Size()
	if min(size.X, size.Y) < minLogoSide {
		return nil, nil, fmt.Errorf("%w (it is %dx%d)", ErrLogoTooSmall,
			size.X, size.Y)
	}
	return embedSVG(img), rasterArt{img}, nil
}

// decodeRaster sniffs the signature rather than trusting
// image.Decode, which takes whatever formats the binary registered.
func decodeRaster(data []byte) (image.Image, error) {
	var img image.Image
	var err error
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		img, err = png.Decode(bytes.NewReader(data))
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		img, err = jpeg.Decode(bytes.NewReader(data))
	default:
		return nil, ErrLogoFormat
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrLogoFormat, err)
	}
	return img, nil
}

// maxEmbedSide keeps favicon.svg small: a browser shows it at 16 to
// 64 px, and an embedded 4000 px logo would make it megabytes.
const maxEmbedSide = 512

// embedSVG wraps a raster logo in an SVG favicon, as a base64 PNG.
func embedSVG(img image.Image) []byte {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if long := max(width, height); long > maxEmbedSide {
		width = max(1, width*maxEmbedSide/long)
		height = max(1, height*maxEmbedSide/long)
		small := image.NewNRGBA(image.Rect(0, 0, width, height))
		xdraw.CatmullRom.Scale(small, small.Bounds(), img, bounds,
			xdraw.Src, nil)
		img = small
	}
	return []byte(wrapPNG(width, height,
		base64.StdEncoding.EncodeToString(encodePNG(img))) + "\n")
}

func wrapPNG(width, height int, data string) string {
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" `+
		`viewBox="0 0 %d %d"><image width="%d" height="%d" `+
		`href="data:image/png;base64,%s"/></svg>`,
		width, height, width, height, data)
}

var embedded = regexp.MustCompile(
	`href="data:image/png;base64,([A-Za-z0-9+/=]+)"/></svg>\s*$`)

// embeddedPNG is the picture inside an embedSVG favicon, so a project
// can pass its own favicon.svg back in. The rasteriser skips <image>,
// and would draw it blank. Only the exact wrapper embedSVG writes for
// that picture counts: with any other size a browser would show the
// favicon differently from the icons drawn here. There is no minimum,
// because embedSVG has already shrunk it.
func embeddedPNG(svg []byte) (image.Image, bool) {
	match := embedded.FindSubmatch(svg)
	if match == nil {
		return nil, false
	}
	encoded := string(match[1])
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, false
	}
	// The header gives the size: a huge picture is not worth decoding.
	size, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || max(size.Width, size.Height) > maxEmbedSide ||
		string(bytes.TrimSpace(svg)) !=
			wrapPNG(size.Width, size.Height, encoded) {
		return nil, false
	}
	img, err := png.Decode(bytes.NewReader(data))
	return img, err == nil
}
