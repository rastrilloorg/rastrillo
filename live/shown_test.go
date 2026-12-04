package live

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// checkedPage shows region:audit only to an admin, and region:notice
// to everyone.
var checkedPage = template.Must(template.New("layout").Parse(
	`{{define "layout"}}<main>{{template "region:notice" .}}` +
		`{{if .Admin}}{{template "region:audit" .}}{{end}}</main>{{end}}` +
		`{{define "region:notice"}}<div id="notice"></div>{{end}}` +
		`{{define "region:audit"}}<ul id="audit">{{.Secret}}</ul>{{end}}`))

type checkedData struct {
	Admin  bool
	Secret string
}

func renderChecked(t *testing.T, admin bool, regions string) (
	body, rendered string,
) {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/reports", nil)
	if regions != "" {
		request.Header.Set("Rastrillo-Fragment", regions)
	}
	data := func(bool) (any, error) {
		return checkedData{Admin: admin, Secret: "salary-table"}, nil
	}
	if err := Render(recorder, request, 0, checkedPage, "layout",
		data); err != nil {
		t.Fatal(err)
	}
	return recorder.Body.String(), recorder.Header().Get(headerRegions)
}

func TestAFragmentKeepsTheChecksAroundItsRegion(t *testing.T) {
	whole, _ := renderChecked(t, false, "")
	if strings.Contains(whole, "salary-table") {
		t.Fatal("setup: the whole page already shows the secret")
	}
	body, rendered := renderChecked(t, false, "audit notice")
	if strings.Contains(body, "salary-table") {
		t.Fatalf("a non-admin's fragment request rendered the region "+
			"the page hides from them: %q (Rastrillo-Regions: %q)",
			body, rendered)
	}
	if rendered != "notice" {
		t.Fatalf("Rastrillo-Regions %q, want only the notice", rendered)
	}
}

func TestAFragmentStillSendsARegionThePageShows(t *testing.T) {
	body, rendered := renderChecked(t, true, "audit")
	if rendered != "audit" || !strings.Contains(body, "salary-table") {
		t.Fatalf("an admin's fragment: %q (Rastrillo-Regions: %q), "+
			"want the audit region", body, rendered)
	}
}

func TestAGetForOnlyHiddenRegionsNavigates(t *testing.T) {
	recorder := renderCheckedAs(t, "GET", 0, "audit")
	if recorder.Code != http.StatusNoContent ||
		recorder.Header().Get(headerLocation) != "/reports" ||
		recorder.Body.Len() != 0 {
		t.Fatalf("a GET of a hidden region: %d, Rastrillo-Location %q, "+
			"body %q; want 204 to /reports with no body", recorder.Code,
			recorder.Header().Get(headerLocation), recorder.Body.String())
	}
}

// A form whose regions the page all hides keeps its status and gets the
// whole page, as when the page lacks the regions: an empty 200 would
// say the write went through.
func TestAFormForOnlyHiddenRegionsGetsTheWholePageWithItsStatus(
	t *testing.T,
) {
	recorder := renderCheckedAs(t, "POST", http.StatusUnprocessableEntity,
		"audit")
	_, named := recorder.Header()[headerRegions]
	body := recorder.Body.String()
	if recorder.Code != http.StatusUnprocessableEntity || named ||
		!strings.Contains(body, "<main>") ||
		strings.Contains(body, "salary-table") {
		t.Fatalf("a 422 form of a hidden region: %d, Rastrillo-Regions "+
			"set %v, body %q; want 422, no header and the page",
			recorder.Code, named, body)
	}
}

func renderCheckedAs(
	t *testing.T, method string, status int, regions string,
) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, "/reports", nil)
	request.Header.Set("Rastrillo-Fragment", regions)
	data := func(bool) (any, error) {
		return checkedData{Admin: false, Secret: "salary-table"}, nil
	}
	if err := Render(recorder, request, status, checkedPage, "layout",
		data); err != nil {
		t.Fatal(err)
	}
	return recorder
}

// A region the page skips must not run at all: its helpers may load or
// fail, and output it happened to share with the page would read as
// shown.
func TestARegionThePageSkipsNeverRuns(t *testing.T) {
	calls := 0
	page := template.Must(template.New("layout").Funcs(template.FuncMap{
		"secret": func() string { calls++; return "<main>" },
	}).Parse(`{{define "layout"}}<main>{{if .Admin}}` +
		`{{template "region:audit" .}}{{end}}</main>{{end}}` +
		`{{define "region:audit"}}<ul id="audit">{{secret}}</ul>{{end}}`))
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/reports", nil)
	request.Header.Set("Rastrillo-Fragment", "audit")
	data := func(bool) (any, error) { return checkedData{}, nil }
	if err := Render(recorder, request, 0, page, "layout",
		data); err != nil {
		t.Fatal(err)
	}
	if calls != 0 || recorder.Code != http.StatusNoContent {
		t.Fatalf("the skipped region ran %d times; answer %d, want 204",
			calls, recorder.Code)
	}
}

// x/net/html refuses a page nested deeper than 512 elements; a browser
// shows it, so a fragment request still gets an answer live.js acts on:
// a GET navigates (a stream refetch reloads the page), and a form gets
// the whole page with its status.
func TestAFragmentOfADeepPageNavigatesOrGetsTheWholePage(t *testing.T) {
	deep := strings.Repeat("<div>", 600) + strings.Repeat("</div>", 600)
	page := template.Must(template.New("layout").Parse(
		`{{define "layout"}}<main>{{template "region:list" .}}` + deep +
			`</main>{{end}}{{define "region:list"}}<ul id="list">` +
			`<li>one</li></ul>{{end}}`))
	data := func(bool) (any, error) { return nil, nil }
	for _, method := range []string{"GET", "POST"} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(method, "/reports", nil)
		request.Header.Set("Rastrillo-Fragment", "list")
		err := Render(recorder, request, http.StatusUnprocessableEntity,
			page, "layout", data)
		if err != nil {
			t.Fatalf("%s: a fragment of a deep page: %v", method, err)
		}
		_, named := recorder.Header()[headerRegions]
		location := recorder.Header().Get(headerLocation)
		body := recorder.Body.String()
		if method == "GET" && (recorder.Code != http.StatusNoContent ||
			location != "/reports" || body != "") {
			t.Errorf("GET: %d, Rastrillo-Location %q, body %d bytes; "+
				"want 204 to /reports with no body",
				recorder.Code, location, len(body))
		}
		if method == "POST" && (recorder.Code !=
			http.StatusUnprocessableEntity || named ||
			!strings.Contains(body, "<li>one</li>")) {
			t.Errorf("POST: %d, Rastrillo-Regions set %v; want 422, the "+
				"whole page and no header", recorder.Code, named)
		}
	}
}
