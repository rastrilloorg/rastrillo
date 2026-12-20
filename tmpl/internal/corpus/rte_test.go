package corpus

import (
	"html/template"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/rte"
	"amadan.net/rastrillo/rastrillo/tmpl"
	"amadan.net/rastrillo/rastrillo/tmpl/internal/tmplhook"
)

// The picture block calls a method on the field from inside a template
// with its own dot. A generated app must keep the original page prefix,
// draft and escaped source on that path too.
func TestRTEPictureFieldInCompiledPages(t *testing.T) {
	t.Setenv(tmpl.ShadowEnv, "1")
	compiled := false
	defer tmplhook.Listen(func(entry string, used bool) {
		if !used {
			t.Errorf("%s fell back to html/template", entry)
		}
		compiled = compiled || used
	})()
	pages, err := fixturePages(false).Build()
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "es"} {
		var output strings.Builder
		err := pages.Execute(&output, "rte", map[string]any{
			"L": pages.Localizer(lang), "Base": "/team", "Source": true,
			"Editor": rte.Field{Pictures: corpusPictures()},
			"Body": `<div data-rst-atom="picture" data-ref="one">` +
				`Sea &amp; sky</div>`,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			`data-upload="/team/upload"`, `/private/one`,
			`name="body.draft" value="new &amp; private"`,
			`Sea &amp;amp; sky&lt;/div&gt;</textarea>`,
		} {
			if !strings.Contains(output.String(), want) {
				t.Errorf("%s missing %s", lang, want)
			}
		}
	}
	if !compiled {
		t.Error("did not execute the compiled page")
	}
}

func corpusPictures() *rte.Pictures {
	return &rte.Pictures{
		Upload: "/upload", Draft: "new & private",
		Resolve: func(ref string) (rte.Picture, error) {
			return rte.Picture{Ref: ref, Preview: "/private/one",
				Width: 120, Height: 80}, nil
		},
		Render: func(rte.Picture) template.HTML { return "" },
	}
}
