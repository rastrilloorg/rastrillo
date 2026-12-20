package ui

import (
	"html/template"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/rte"
)

// The browser draws its controls from this partial. A translated key
// that the partial omits leaves the writer with an unnamed control.
func TestRTEPictureWordsReachThePageInEveryLocale(t *testing.T) {
	editor := rte.Field{Pictures: &rte.Pictures{
		Draft: "new", Upload: "/pictures",
		Resolve: func(string) (rte.Picture, error) {
			return rte.Picture{}, rte.ErrPicture
		},
		Render: func(rte.Picture) template.HTML { return "" },
	}}
	all := rastrillo.BaseCatalogs()
	for _, code := range rastrillo.BaseLocales() {
		t.Run(code, func(t *testing.T) {
			catalog := all[code]
			localizer := NewLocalizer(code, code, func(key string,
				_ ...any) string {
				return catalog[key]
			})
			got := render(t, "rte-field", map[string]any{
				"Name": "body", "Label": "Body",
				"L": localizer, "Editor": editor,
			})
			for _, name := range []string{
				"source", "picture", "description", "description_required",
				"uploading", "upload_failed", "upload_wait", "unavailable",
				"retry", "move_up", "move_down", "remove", "uploaded",
				"removed", "moved", "preview_failed",
			} {
				key := "rastrillo.ui.rte_" + name
				words := catalog[key]
				if words == "" || code != "en" && words == all["en"][key] {
					t.Fatalf("no translation for %s", key)
				}
				if !strings.Contains(got, template.HTMLEscapeString(words)) {
					t.Errorf("missing %s in the rendered field", key)
				}
			}
		})
	}
}
