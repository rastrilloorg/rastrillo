package mark

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// isSVG reports whether the first element is <svg>.
func isSVG(data []byte) bool {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		if start, ok := token.(xml.StartElement); ok {
			return start.Name.Local == "svg"
		}
	}
}

// checkSVG refuses a logo that is unsafe to serve or inline, since
// favicon.svg is the logo unchanged, and one whose text or pictures
// the PNGs would lack. It reads to the end before refusing for any
// reason but safety, so an unsafe file is always called unsafe.
func checkSVG(data []byte) error {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var refusal error
	var sheets styleText
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return refusal
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrLogoFormat, err)
		}
		err = errors.Join(checkToken(token), sheets.read(token))
		if errors.Is(err, ErrLogoUnsafe) {
			return err
		}
		if refusal == nil {
			refusal = err
		}
	}
}

// styleText gathers the text of a <style> from an SVG's tokens, since a
// comment may cut a rule in two there.
type styleText struct {
	depth int
	css   strings.Builder
}

func (sheet *styleText) read(token xml.Token) error {
	switch token := token.(type) {
	case xml.StartElement:
		if sheet.depth > 0 || strings.EqualFold(token.Name.Local, "style") {
			sheet.depth++
		}
	case xml.CharData:
		if sheet.depth > 0 {
			sheet.css.Write(token)
		}
	case xml.EndElement:
		if sheet.depth == 0 {
			return nil
		}
		sheet.depth--
		if sheet.depth > 0 {
			return nil
		}
		if !safeCSS(sheet.css.String()) {
			return fmt.Errorf("%w: a link or a backslash in <style>",
				ErrLogoUnsafe)
		}
		sheet.css.Reset()
	}
	return nil
}

// cssLink finds what CSS can load a file by. Its group is a url's
// address, and empty for the rest, which have no use in a logo.
var cssLink = regexp.MustCompile(
	`(?i)@import|image-set\(|\bsrc\(|url\(\s*["']?\s*([^"')\s]*)`)

// safeCSS allows a url only of a part of the same file or an image inside
// it. An escape can spell any of the words looked for here, so a
// backslash is refused rather than decoded.
func safeCSS(css string) bool {
	if strings.Contains(css, `\`) {
		return false
	}
	for _, found := range cssLink.FindAllStringSubmatch(css, -1) {
		if !withinFile(found[1]) {
			return false
		}
	}
	return true
}

// withinFile reports whether address is a part of the same file, or an
// image written into it. One that ends a CSS comment began inside it,
// and may have a live url after it.
func withinFile(address string) bool {
	address = strings.ToLower(strings.TrimSpace(address))
	return !strings.Contains(address, "*/") &&
		(strings.HasPrefix(address, "#") ||
			strings.HasPrefix(address, "data:image/"))
}

func checkToken(token xml.Token) error {
	switch token := token.(type) {
	case xml.ProcInst:
		if token.Target == "xml-stylesheet" {
			return fmt.Errorf("%w: <?xml-stylesheet?>", ErrLogoUnsafe)
		}
	case xml.Directive:
		// A DOCTYPE's own declarations can give an element an onload
		// that a browser honours and this decoder never shows.
		if bytes.ContainsRune(token, '[') {
			return fmt.Errorf("%w: declarations in its DOCTYPE",
				ErrLogoUnsafe)
		}
	case xml.StartElement:
		return checkElement(token)
	}
	return nil
}

func checkElement(element xml.StartElement) error {
	name := element.Name.Local
	switch strings.ToLower(name) {
	case "script", "foreignobject":
		return fmt.Errorf("%w: <%s>", ErrLogoUnsafe, name)
	}
	for _, attr := range element.Attr {
		if !safeAttr(attr) {
			return fmt.Errorf("%w: %s on <%s>", ErrLogoUnsafe,
				attr.Name.Local, name)
		}
	}
	switch name {
	case "text", "textArea", "textPath", "tspan", "filter":
		return fmt.Errorf("%w: <%s>", ErrLogoHasText, name)
	case "image":
		return fmt.Errorf("%w: it holds a picture in an <image>; "+
			"use that picture itself, as a PNG or JPEG", ErrLogoFormat)
	}
	return nil
}

// safeAttr allows no event handler, and no link but to a part of the
// same file or an image inside it. An attribute with no namespace may be
// read as CSS, as fill and style are, unless it only names things.
func safeAttr(attr xml.Attr) bool {
	name := strings.ToLower(attr.Name.Local)
	value := strings.ToLower(strings.TrimSpace(attr.Value))
	switch {
	case attr.Name.Space == "xmlns":
		return true
	case strings.HasPrefix(name, "on"):
		return false
	case name == "href":
		return withinFile(value)
	case name == "attributename":
		// <set> and <animate> can write the attributes refused above.
		return !strings.HasPrefix(value, "on") &&
			!strings.HasSuffix(value, "href")
	case attr.Name.Space != "" || name == "id" || name == "class",
		strings.HasPrefix(name, "data-"), strings.HasPrefix(name, "aria-"):
		return true
	}
	return safeCSS(value)
}

const svgSpace = "http://www.w3.org/2000/svg"

// drawnElements are those the rasteriser handles, with the two it
// loses nothing by skipping: <metadata>, and <a>, whose contents it
// still draws.
var drawnElements = map[string]bool{
	"svg": true, "g": true, "defs": true, "use": true, "style": true,
	"title": true, "desc": true, "path": true, "rect": true,
	"circle": true, "ellipse": true, "line": true, "polyline": true,
	"polygon": true, "linearGradient": true, "radialGradient": true,
	"stop": true, "a": true, "metadata": true,
}

// Undrawn names the elements in an SVG logo that the rasteriser skips,
// such as clipPath and mask, sorted and once each: the PNGs may not
// match the SVG where it uses them. It is nil for a PNG, a JPEG or an
// SVG that is drawn in full.
func Undrawn(logo []byte) []string {
	if _, ok := embeddedPNG(logo); ok || !isSVG(logo) {
		return nil
	}
	skipped := map[string]bool{}
	decoder := xml.NewDecoder(bytes.NewReader(logo))
	for {
		token, err := decoder.Token()
		if err != nil {
			return slices.Sorted(maps.Keys(skipped))
		}
		element, ok := token.(xml.StartElement)
		if !ok || drawnElements[element.Name.Local] {
			continue
		}
		// An editor's own elements, such as Inkscape's, draw nothing
		// in a browser either.
		if space := element.Name.Space; space == "" || space == svgSpace {
			skipped[element.Name.Local] = true
		}
	}
}
