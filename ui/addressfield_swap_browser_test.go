//go:build browser

package ui

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"amadan.net/rastrillo/rastrillo/harness"
)

// searchDrawn is true once address.js has drawn the one search there is.
const searchDrawn = `!!document.querySelector(
  "#s:not([hidden]) [role=combobox]")`

func addressBox(t *testing.T, value string) string {
	t.Helper()
	return render(t, "field-address", map[string]any{"Name": "s",
		"For": "whole", "Suggest": "/suggest", "Details": "/details"}) +
		`<textarea id="whole">` + value + `</textarea>`
}

// A form that comes back from the server has a search nothing has drawn,
// and one address.js has not drawn is hidden.
func TestALiveSwapKeepsTheAddressSearch(t *testing.T) {
	app := newLiveApp(t, true, "list", addressBox(t, "one"))
	app.head = `<script defer src="/address.js"></script>`
	rig := liveRig(t, app)
	app.open(t, rig)
	liveUntil(t, rig, "the search is drawn", searchDrawn, 10*time.Second)
	app.change("list", addressBox(t, "two"))
	liveUntil(t, rig, "the region swapped",
		`whole.value === "two"`, 10*time.Second)
	liveUntil(t, rig, "the new search is drawn", searchDrawn, 5*time.Second)
}

func TestAPolledFragmentKeepsTheAddressSearch(t *testing.T) {
	first, next := addressBox(t, "one"), addressBox(t, "two")
	rig := harness.New(t, func(string) http.Handler {
		mux := sizingMux(t, nil)
		mux.HandleFunc("GET /{$}", func(
			response http.ResponseWriter, _ *http.Request,
		) {
			response.Header().Set("Content-Type", "text/html")
			fmt.Fprint(response, `<!doctype html><title>poll</title>
<script defer src="/rastrillo.js"></script>
<script defer src="/address.js"></script>
<form data-poll="/form" data-poll-every="0.2">`+first+`</form>`)
		})
		mux.HandleFunc("GET /form", func(
			response http.ResponseWriter, _ *http.Request,
		) {
			fmt.Fprint(response, `<form>`+next+`</form>`)
		})
		return mux
	})
	mustRun(t, rig.Context(), chromedp.Navigate(rig.Origin+"/"))
	liveUntil(t, rig, "the fragment came",
		`whole.value === "two"`, 10*time.Second)
	liveUntil(t, rig, "the new search is drawn", searchDrawn, 5*time.Second)
}
