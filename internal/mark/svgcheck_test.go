package mark

import (
	"errors"
	"slices"
	"testing"
)

func TestUndrawnNamesWhatThePNGsLack(t *testing.T) {
	const rect = `<rect width="10" height="10"/>`
	const square = `viewBox="0 0 10 10"`
	clipped := svgLogo(square, `<defs><pattern id="c"/>`+
		`<mask id="b">`+rect+`</mask><clipPath id="a">`+rect+
		`</clipPath><clipPath id="d"/></defs>`+
		`<g clip-path="url(#a)">`+rect+`</g>`)
	plain := svgLogo(square+` xmlns:edit="https://example.com/editor"`,
		`<metadata/><edit:guide/><a href="#x"><g>`+rect+`</g></a>`)
	cases := map[string]struct {
		logo []byte
		want []string
	}{
		"clip, mask and pattern": {clipped,
			[]string{"clipPath", "mask", "pattern"}},
		"plain SVG":   {plain, nil},
		"PNG":         {encodedPNG(600, 600, red), nil},
		"own favicon": {embedSVG(canvas(600, 600, "#ff0000")), nil},
	}
	for label, test := range cases {
		got := Undrawn(test.logo)
		if !slices.Equal(got, test.want) || (got == nil) !=
			(test.want == nil) {
			t.Errorf("%s: Undrawn = %#v, want %#v", label, got, test.want)
		}
		// Advice, not a refusal.
		fromLogo(t, test.logo)
	}
}

func TestUnsafeWinsOverEveryOtherRefusal(t *testing.T) {
	for _, first := range []string{`<text>Acme</text>`, `<filter/>`,
		`<image href="data:image/png;base64,AAAA"/>`} {
		logo := svgLogo(`viewBox="0 0 10 10"`,
			first+`<script>alert(1)</script>`)
		_, err := FromLogo(logo, "Acme", day)
		if !errors.Is(err, ErrLogoUnsafe) {
			t.Errorf("%s then <script>: err = %v", first, err)
		}
	}
}
