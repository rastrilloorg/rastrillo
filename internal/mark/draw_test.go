package mark

import (
	"fmt"
	"image"
	"image/color"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/seed"
	"amadan.net/rastrillo/rastrillo/internal/themecolour"
)

func reddish(colour color.Color) bool {
	red, green, blue, _ := colour.RGBA()
	return red>>8 > 200 && green>>8 < 60 && blue>>8 < 60
}

func TestDrawnUsesTheThemeAccent(t *testing.T) {
	red := themecolour.Theme{
		Accent:     themecolour.Pair{Light: "#ff0000", Dark: "#ff8080"},
		Background: themecolour.Pair{Light: "#ffffff", Dark: "#000000"},
	}
	for _, name := range []string{"notes", "plaza", "patrix", "tickets"} {
		img := decodePNG(t, drawn(t, name, red), Icon512)
		if centre := img.At(256, 256); !reddish(centre) {
			t.Errorf("%s: centre pixel %v, want the accent", name, centre)
		}
	}
}

// Every shape family, over many seeds, must cover the centre (so the
// mark always shows the accent there) and keep clear of the tile's
// edge (so it reads as a mark, not a crop, at 16 px).
func TestEveryShapeKeepsItsCentreAndMargin(t *testing.T) {
	const side = 64
	for family, shape := range shapes {
		for number := range 40 {
			body := shape(seed.New(fmt.Sprint(number)))
			picture, err := newSVGArt([]byte(paint(squareSVG(body),
				"#ff0000", "#ffffff")))
			if err != nil {
				t.Fatalf("shape %d seed %d: %v", family, number, err)
			}
			img := canvas(side, side, "#ffffff")
			picture.draw(img, box{0, 0, side, side})
			if centre := img.At(side/2, side/2); !reddish(centre) {
				t.Errorf("shape %d seed %d: centre %v\n%s", family,
					number, centre, body)
			}
			// One pixel in from the promised 8 units, for
			// anti-aliasing.
			clear := image.Rect(7, 7, side-7, side-7)
			if at, found := paintOutside(img, clear); found {
				t.Errorf("shape %d seed %d: paint at %v\n%s", family,
					number, at, body)
			}
		}
	}
}

// paintOutside finds a pixel beyond area that is not white.
func paintOutside(img image.Image, area image.Rectangle) (image.Point,
	bool) {
	bounds := img.Bounds()
	for top := bounds.Min.Y; top < bounds.Max.Y; top++ {
		for left := bounds.Min.X; left < bounds.Max.X; left++ {
			at := image.Pt(left, top)
			_, green, _, _ := img.At(left, top).RGBA()
			if !at.In(area) && green>>8 < 0xf0 {
				return at, true
			}
		}
	}
	return image.Point{}, false
}
