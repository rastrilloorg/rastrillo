//go:build browser

package ui

import (
	"context"
	"html/template"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"amadan.net/rastrillo/rastrillo/addresses"
	"amadan.net/rastrillo/rastrillo/harness"
)

// oneAddress is a provider that knows one address, and keeps what it was
// asked.
type oneAddress struct{ asked chan string }

func (oneAddress) Credit() string { return "google" }

func (book oneAddress) Suggest(
	_ context.Context, query addresses.Query,
) ([]addresses.Suggestion, error) {
	book.asked <- query.Text + " " + query.Language + " " + query.Session
	return []addresses.Suggestion{{ID: "one", Text: "1 Sample Street"}}, nil
}

func (book oneAddress) Details(
	_ context.Context, choice addresses.Choice,
) (addresses.Address, error) {
	book.asked <- choice.ID + " " + choice.Language + " " + choice.Session
	return addresses.Address{Lines: []string{"1 Sample Street", "Galway"},
		Line1: "1 Sample Street", City: "Galway"}, nil
}

const addressPage = `<!doctype html><html lang="en">
<style>{{css}}</style><body><form rst-form>
{{template "field-address" dict "Name" "whole-search" "For" "whole"
  "Suggest" "/suggest" "Details" "/details"}}
<textarea rst-input id="whole">Sample Ltd</textarea></form><form rst-form>
{{template "field-address" dict "Name" "parts-search"
  "Suggest" "/suggest" "Details" "/details"}}
<input id="line" autocomplete="address-line1">
<input id="city" autocomplete="address-level2"></form>
<script src="/address.js"></script></body></html>`

// Package addresses, the partial and Fiesta's script each hold one end of
// Fiesta's contract. This is the only place all three meet.
func TestAnAddressSearchFillsTheFormFromPackageAddresses(t *testing.T) {
	book := oneAddress{make(chan string, 64)}
	search, err := addresses.New(addresses.Options{Provider: book,
		Allow:    func(*http.Request) bool { return true },
		Language: func(*http.Request) string { return "ga" }})
	if err != nil {
		t.Fatal(err)
	}
	funcs := Funcs()
	funcs["css"] = func() template.CSS {
		return template.CSS(everyFiestaRule())
	}
	page := template.Must(template.New("").Funcs(funcs).
		ParseFS(Templates(), "*.html"))
	template.Must(page.New("page").Parse(addressPage))
	rig := harness.New(t, func(string) http.Handler {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /{$}", func(
			response http.ResponseWriter, _ *http.Request,
		) {
			_ = page.ExecuteTemplate(response, "page", nil)
		})
		mux.HandleFunc("GET /address.js", func(
			response http.ResponseWriter, _ *http.Request,
		) {
			response.Header().Set("Content-Type", "text/javascript")
			_, _ = response.Write(AddressJS())
		})
		mux.HandleFunc("GET /suggest", search.Suggest)
		mux.HandleFunc("GET /details", search.Details)
		return mux
	})
	ctx, cancel := context.WithTimeout(rig.Context(), 60*time.Second)
	defer cancel()
	mustRun(t, ctx, chromedp.Navigate(rig.Origin+"/"))
	for id, want := range map[string]string{
		"whole": `["Sample Ltd\n1 Sample Street\nGalway"]`,
		"parts": `["1 Sample Street","Galway"]`,
	} {
		box := chromedp.CSS("#" + id + "-search-box")
		credit := chromedp.CSS("#" + id +
			"-search [rst-address-pop] [data-credit=google] svg")
		read := map[string]string{
			"whole": `JSON.stringify([whole.value])`,
			"parts": `JSON.stringify([line.value, city.value])`,
		}[id]
		mustRun(t, ctx, chromedp.SendKeys(box, "sam"),
			chromedp.WaitVisible(credit),
			chromedp.SendKeys(box, kb.ArrowDown+kb.Enter),
			chromedp.WaitVisible(chromedp.CSS("#"+id+
				"-search:has([role=status]:not(:empty))")))
		if got := mustRead(t, ctx,
			chromedp.Evaluate[string](read)); got != want {
			t.Errorf("%s: filled %s, want %s", id, got, want)
		}
		requireOneSession(t, book.asked)
	}
}

// requireOneSession reads what the provider was asked: the search as
// typed, then the choice, in one language and under one session, which is
// what makes them one lookup on the bill.
func requireOneSession(t *testing.T, asked chan string) {
	t.Helper()
	var search, choice string
	for len(asked) > 0 {
		search, choice = choice, <-asked
	}
	typed, session, _ := strings.Cut(search, " ga ")
	if typed != "sam" || session == "" || choice != "one ga "+session {
		t.Errorf("asked for %q, then %q", search, choice)
	}
}
