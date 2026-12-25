package form_test

import (
	"net/http"
	"testing"

	"amadan.net/rastrillo/rastrillo/form"
	"amadan.net/rastrillo/rastrillo/internal/latebody"
)

// With no required field, nothing but the read says that a form is not all
// there, and a handler that goes by OK would store blanks.
func TestParseIsNotOKWhenTheFormDidNotArrive(t *testing.T) {
	for contentType, start := range map[string]string{
		latebody.Form:      "Note=hel",
		latebody.Multipart: latebody.Parts("Note", "hello"),
	} {
		latebody.Stall(t, http.HandlerFunc(func(
			_ http.ResponseWriter, request *http.Request,
		) {
			parsed := form.Parse(request, form.Field{Name: "Note"})
			if parsed.OK() {
				t.Errorf("%s: OK, with the note %q", contentType,
					parsed.String("Note"))
			}
		}), contentType, start)
	}
}
