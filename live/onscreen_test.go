package live

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// photoPage is a page whose list region holds twelve lazy photos, and
// which defines a hidden region it never shows.
func photoPage(t *testing.T) *template.Template {
	t.Helper()
	photo := `<img src="/p.jpg" loading="lazy">`
	return template.Must(template.New("layout").Parse(
		`{{define "layout"}}<!doctype html><main>` +
			`{{template "region:notice" .}}` +
			`{{template "region:list" .}}</main>{{end}}` +
			`{{define "region:notice"}}<div id="notice"></div>{{end}}` +
			`{{define "region:list"}}<ul id="list">` +
			strings.Repeat(photo, 12) + `</ul>{{end}}` +
			`{{define "region:hidden"}}<p id="hidden"></p>{{end}}`))
}

func noData(bool) (any, error) { return nil, nil }

func TestAWholePageLoadsItsFirstEightImagesEagerly(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/", nil)
	err := Render(recorder, request, 0, photoPage(t), "layout", noData)
	if err != nil {
		t.Fatal(err)
	}
	body := recorder.Body.String()
	eager, lazy := strings.Count(body, "eager"), strings.Count(body, "lazy")
	if eager != 8 || lazy != 4 {
		t.Errorf("%d eager and %d lazy images, want 8 and 4: %s",
			eager, lazy, body)
	}
}

// A form whose region the page does not show gets the whole page
// (writeWhole), and its first eight images load eagerly too.
func TestAFormsWholePageAnswerLoadsItsFirstImagesEagerly(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/", nil)
	request.Header.Set("Rastrillo-Fragment", "hidden")
	err := Render(recorder, request, 422, photoPage(t), "layout", noData)
	if err != nil {
		t.Fatal(err)
	}
	if eager := strings.Count(recorder.Body.String(), "eager"); eager != 8 {
		t.Errorf("%d eager images, want 8: %s", eager, recorder.Body)
	}
}

// A region refresh is sent as rendered: its images may be far below
// the fold, and making them eager would fetch every one.
func TestAFragmentKeepsItsLazyImages(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Set("Rastrillo-Fragment", "list")
	err := Render(recorder, request, 0, photoPage(t), "layout", noData)
	if err != nil {
		t.Fatal(err)
	}
	if lazy := strings.Count(recorder.Body.String(), "lazy"); lazy != 12 {
		t.Errorf("%d lazy images, want all 12: %s", lazy, recorder.Body)
	}
}

// An empty page still carries the form's status. Main has this; the
// test keeps it, since a whole page with nothing in it once skipped
// the Write that sends the held status.
func TestAnEmptyWholePageAnswerKeepsItsStatus(t *testing.T) {
	empty := template.Must(template.New("layout").Parse(
		`{{define "layout"}}{{end}}` +
			`{{define "region:hidden"}}<p id="hidden"></p>{{end}}`))
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/", nil)
	request.Header.Set("Rastrillo-Fragment", "hidden")
	err := Render(recorder, request, 422, empty, "layout", noData)
	if err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Errorf("status %d, want 422", recorder.Code)
	}
}

// A response the caller marked as not HTML, or whose length it fixed,
// is sent as rendered.
func TestAPageThatIsNotPlainHTMLIsSentAsRendered(t *testing.T) {
	for header, value := range map[string]string{
		"Content-Type":   "text/plain; charset=utf-8",
		"Content-Length": "684",
	} {
		recorder := httptest.NewRecorder()
		recorder.Header().Set(header, value)
		request := httptest.NewRequest("GET", "/", nil)
		err := Render(recorder, request, 0, photoPage(t), "layout", noData)
		if err != nil {
			t.Fatal(err)
		}
		body := recorder.Body.String()
		if strings.Contains(body, "eager") {
			t.Errorf("with %s %s, the page changed: %s", header, value, body)
		}
	}
}

// An empty page is not written, as on main, so a handler can still
// send its own status after an ordinary render.
func TestAnEmptyPageIsNotWritten(t *testing.T) {
	empty := template.Must(template.New("layout").Parse(
		`{{define "layout"}}{{end}}`))
	response := &tracked{ResponseRecorder: httptest.NewRecorder()}
	request := httptest.NewRequest("GET", "/", nil)
	err := Render(response, request, 0, empty, "layout", noData)
	if err != nil {
		t.Fatal(err)
	}
	if response.wrote {
		t.Error("an empty page was written, which commits a 200")
	}
}
