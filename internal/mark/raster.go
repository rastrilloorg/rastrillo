package mark

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	xdraw "golang.org/x/image/draw"

	"amadan.net/rastrillo/rastrillo/internal/themecolour"
)

// box is a rectangle in an image, in pixels that need not be whole.
type box struct{ left, top, width, height float64 }

// pixels is the box on the pixel grid.
func (area box) pixels() image.Rectangle {
	return image.Rect(int(math.Round(area.left)),
		int(math.Round(area.top)),
		int(math.Round(area.left+area.width)),
		int(math.Round(area.top+area.height)))
}

// art is a picture that can be fitted into a box of any size, and
// paints nothing outside it.
type art interface {
	size() (width, height float64)
	draw(dst *image.RGBA, area box)
}

type svgArt struct{ icon *oksvg.SvgIcon }

func newSVGArt(svg []byte) (svgArt, error) {
	icon, err := oksvg.ReadIconStream(bytes.NewReader(svg))
	if err != nil {
		return svgArt{}, fmt.Errorf("%w: %v", ErrLogoFormat, err)
	}
	if icon.ViewBox.W <= 0 || icon.ViewBox.H <= 0 {
		return svgArt{}, fmt.Errorf("%w: the SVG has no size; give it a "+
			"viewBox", ErrLogoFormat)
	}
	// The parser skips what it does not know, so an SVG it understood
	// nothing of would otherwise come out as blank icons.
	if len(icon.SVGPaths) == 0 {
		return svgArt{}, fmt.Errorf("%w: the SVG has no shapes",
			ErrLogoFormat)
	}
	return svgArt{icon}, nil
}

func (svg svgArt) size() (float64, float64) {
	return svg.icon.ViewBox.W, svg.icon.ViewBox.H
}

func (svg svgArt) draw(dst *image.RGBA, area box) {
	svg.icon.SetTarget(area.left, area.top, area.width, area.height)
	// A path may run past its viewBox, where a browser hides it. The
	// scanner takes a clip rectangle and ignores it, but never paints
	// outside its destination's own bounds.
	viewport := dst.SubImage(area.pixels()).(*image.RGBA)
	width, height := dst.Bounds().Dx(), dst.Bounds().Dy()
	scanner := rasterx.NewScannerGV(width, height, viewport,
		viewport.Bounds())
	svg.icon.Draw(rasterx.NewDasher(width, height, scanner), 1)
}

type rasterArt struct{ img image.Image }

func (raster rasterArt) size() (float64, float64) {
	bounds := raster.img.Bounds()
	return float64(bounds.Dx()), float64(bounds.Dy())
}

func (raster rasterArt) draw(dst *image.RGBA, area box) {
	xdraw.CatmullRom.Scale(dst, area.pixels(), raster.img,
		raster.img.Bounds(), xdraw.Over, nil)
}

// layout is how one source becomes every file: the mark fitted into
// each icon with pad of its side clear all round, and the card art
// fitted into a cardW×cardH box at the card's centre.
type layout struct {
	favicon      []byte
	mark         art
	pad          float64
	card         art
	cardW, cardH float64
}

const cardWidth, cardHeight = 1200, 630

func render(name string, theme themecolour.Theme,
	plan layout) (Files, error) {
	bg := theme.Background.Light
	files := Files{FaviconSVG: plan.favicon}
	for file, side := range map[string]int{TouchIcon: 180, Icon192: 192,
		Icon512: 512} {
		files[file] = encodePNG(icon(plan, side, bg))
	}
	files[FaviconICO] = encodeICO(icon(plan, 32, bg))

	card := canvas(cardWidth, cardHeight, bg)
	fit(card, plan.card, box{(cardWidth - plan.cardW) / 2,
		(cardHeight - plan.cardH) / 2, plan.cardW, plan.cardH})
	files[Card] = encodePNG(card)

	manifest, err := manifestJSON(name, theme)
	if err != nil {
		return nil, err
	}
	files[Manifest] = manifest
	return files, nil
}

// icon is opaque at every size: iOS fills a transparent touch icon
// with black, and a tab strip can be any colour.
func icon(plan layout, side int, bg string) *image.RGBA {
	img := canvas(side, side, bg)
	inset := plan.pad * float64(side)
	inner := float64(side) - 2*inset
	fit(img, plan.mark, box{inset, inset, inner, inner})
	return img
}

// fit draws picture into the box at its own aspect ratio, centred, so
// a logo is never stretched or cropped.
func fit(dst *image.RGBA, picture art, area box) {
	width, height := picture.size()
	scale := math.Min(area.width/width, area.height/height)
	width, height = width*scale, height*scale
	picture.draw(dst, box{area.left + (area.width-width)/2,
		area.top + (area.height-height)/2, width, height})
}

func canvas(width, height int, bg string) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	rgb, _ := parseHex(bg) // checked by checkTheme
	fill := image.NewUniform(color.RGBA{rgb[0], rgb[1], rgb[2], 0xff})
	xdraw.Draw(img, img.Bounds(), fill, image.Point{}, xdraw.Src)
	return img
}

func encodePNG(img image.Image) []byte {
	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	// Encoding an in-memory RGBA image into a buffer cannot fail.
	_ = enc.Encode(&out, img)
	return out.Bytes()
}

// encodeICO wraps one PNG of at most 256 px in an ICO file, which
// every browser that asks for /favicon.ico reads.
func encodeICO(img image.Image) []byte {
	data := encodePNG(img)
	bounds := img.Bounds()
	head := struct {
		Reserved, Type, Count uint16
		Width, Height         uint8 // 0 stands for 256
		Colours, Reserved2    uint8
		Planes, Bits          uint16
		Size, Offset          uint32
	}{
		Type: 1, Count: 1,
		Width: uint8(bounds.Dx()), Height: uint8(bounds.Dy()),
		Planes: 1, Bits: 32,
		Size: uint32(len(data)), Offset: 22,
	}
	var out bytes.Buffer
	// Writing to a buffer cannot fail.
	_ = binary.Write(&out, binary.LittleEndian, head)
	out.Write(data)
	return out.Bytes()
}
