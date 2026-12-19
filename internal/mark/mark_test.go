package mark

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/internal/themecolour"
)

// day is the shipped day theme's colours, as themecolour reads them.
var day = themecolour.Theme{
	Accent:     themecolour.Pair{Light: "#1f56d6", Dark: "#7aa2ff"},
	Background: themecolour.Pair{Light: "#fbfbfc", Dark: "#0c0d0f"},
}

func drawn(t *testing.T, name string, theme themecolour.Theme) Files {
	t.Helper()
	files, err := Drawn(name, theme)
	if err != nil {
		t.Fatalf("Drawn(%q): %v", name, err)
	}
	return files
}

func decodePNG(t *testing.T, files Files, name string) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(files[name]))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return img
}

func TestDrawnIsDeterministic(t *testing.T) {
	first, second := drawn(t, "notes", day), drawn(t, "notes", day)
	if !reflect.DeepEqual(first, second) {
		t.Error("two draws of the same name and theme differ")
	}
}

func TestDrawnDiffersByName(t *testing.T) {
	for _, pair := range [][2]string{{"notes", "plaza"}, {"patrix", "plaza"}} {
		first := drawn(t, pair[0], day)[FaviconSVG]
		second := drawn(t, pair[1], day)[FaviconSVG]
		if bytes.Equal(first, second) {
			t.Errorf("%s and %s draw the same favicon", pair[0], pair[1])
		}
	}
}

func TestDrawnFiles(t *testing.T) {
	files := drawn(t, "notes", day)
	for _, name := range []string{FaviconSVG, FaviconICO, TouchIcon,
		Icon192, Icon512, Card, Manifest} {
		if len(files[name]) == 0 {
			t.Errorf("no %s", name)
		}
	}
	if len(files) != 7 {
		t.Errorf("%d files, want 7", len(files))
	}

	sizes := map[string][2]int{
		TouchIcon: {180, 180}, Icon192: {192, 192},
		Icon512: {512, 512}, Card: {1200, 630},
	}
	for name, want := range sizes {
		size := decodePNG(t, files, name).Bounds().Size()
		if size != image.Pt(want[0], want[1]) {
			t.Errorf("%s is %v, want %v", name, size, want)
		}
	}
	corner := decodePNG(t, files, TouchIcon).At(0, 0)
	if _, _, _, alpha := corner.RGBA(); alpha != 0xffff {
		t.Errorf("touch icon corner alpha %d, want opaque", alpha>>8)
	}

	ico := files[FaviconICO]
	if !bytes.HasPrefix(ico, []byte{0, 0, 1, 0, 1, 0}) {
		t.Fatalf("favicon.ico header % x", ico[:min(6, len(ico))])
	}
	if ico[6] != 32 || ico[7] != 32 {
		t.Errorf("ICO entry is %dx%d, want 32x32", ico[6], ico[7])
	}
	offset := binary.LittleEndian.Uint32(ico[18:22])
	entry, err := png.Decode(bytes.NewReader(ico[offset:]))
	if err != nil {
		t.Fatalf("ICO entry is not a PNG: %v", err)
	}
	if size := entry.Bounds().Size(); size != image.Pt(32, 32) {
		t.Errorf("ICO PNG is %v, want 32x32", size)
	}

	svg := string(files[FaviconSVG])
	for _, want := range []string{"<!-- drawn mark -->",
		"@media (prefers-color-scheme: dark)", day.Accent.Dark} {
		if !strings.Contains(svg, want) {
			t.Errorf("favicon.svg lacks %q:\n%s", want, svg)
		}
	}
	if strings.Contains(svg, "<text") {
		t.Errorf("favicon.svg has lettering:\n%s", svg)
	}
	if !IsDrawn(files[FaviconSVG]) {
		t.Error("IsDrawn is false on a drawn favicon")
	}
}

func TestDataURI(t *testing.T) {
	svg := drawn(t, "notes", day)[FaviconSVG]
	uri := DataURI(svg)
	const prefix = "data:image/svg+xml,"
	if !strings.HasPrefix(uri, prefix) {
		t.Fatalf("DataURI = %.40q…", uri)
	}
	rest := uri[len(prefix):]
	if at := strings.IndexAny(rest, "\"<>#& \n"); at >= 0 {
		t.Errorf("DataURI leaves %q unescaped", rest[at])
	}
	back, err := url.PathUnescape(rest)
	if err != nil || back != string(svg) {
		t.Errorf("DataURI does not round-trip (%v)", err)
	}
}

func TestDrawnRefusesAMalformedColour(t *testing.T) {
	for _, colour := range []string{"", "#12345", "#12345z", "#1234567",
		"123456#", "#+12345", "#12 456"} {
		theme := day
		theme.Accent.Light = colour
		if _, err := Drawn("notes", theme); err == nil {
			t.Errorf("Drawn took the colour %q", colour)
		}
	}
}
