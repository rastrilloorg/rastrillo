package perftest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/ui"
)

// assetsSite serves the day theme's vendored files, with core.css's
// bytes replaced by core when it is not nil, through rastrillo.Assets,
// and on GET /orders markup linking the core.css URL Assets gives a
// sidebar page whose templates name hooks.
func assetsSite(core []byte, markup string, hooks ...string) *httptest.Server {
	files, _ := ui.VendoredAssets("day")
	static := fstest.MapFS{}
	for name, body := range files {
		static["static/"+name] = &fstest.MapFile{Data: body}
	}
	if core != nil {
		static["static/core.css"] = &fstest.MapFile{Data: core}
	}
	assets := rastrillo.NewAssets(static)
	href := assets.StylesheetWith("static/core.css",
		[]string{"static/shell-sidebar.css"}, hooks)
	mux := http.NewServeMux()
	mux.Handle("GET /static/", assets.Handler())
	mux.HandleFunc("GET /orders", func(
		writer http.ResponseWriter, request *http.Request,
	) {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		writer.Write([]byte(pageShowing(markup, href)))
	})
	return httptest.NewServer(mux)
}

// A slice is held to every rule its URL stands for: a menu row's,
// which extras.css holds, and the sidebar nav's, which its shell
// file holds, are named when the page shows them and its slice lacks
// them.
func TestAHookTheJoinedFilesStyleIsCheckedAgainstTheSlice(t *testing.T) {
	server := assetsSite(nil, `<div rst-shell-sidebar>`+
		`<nav rst-shell-nav>Orders</nav>`+
		`<div rst-menu-row>Edit</div></div>`, "rst-shell-sidebar")
	defer server.Close()
	joined := strings.Join(checkOne(server, frameworkBudget).errs, "\n")
	for _, hook := range []string{"rst-menu-row", "rst-shell-nav"} {
		if !strings.Contains(joined, `{{needs "`+hook+`"}}`) {
			t.Errorf("got %q, want %s named as unstyled", joined, hook)
		}
	}
}

// The joined files served whole, as Assets serves a core.css it
// cannot slice, are the whole stylesheet: the page is unsliced, held
// to 40,000 bytes and told why.
func TestTheJoinedFilesServedWholeAreUnsliced(t *testing.T) {
	lines := reported(t)
	unsliceable := append(ui.CoreCSS(),
		"\n[rst-card]{color:red;@media (width>1px){color:blue}}\n"...)
	server := assetsSite(unsliceable, `<div rst-shell-sidebar></div>`,
		"rst-shell-sidebar")
	defer server.Close()
	if recorder := checkOne(server, frameworkBudget); recorder.failed {
		t.Fatalf("got %q, want the page held to 40000", recorder.errs)
	}
	said := strings.Join(*lines, "\n")
	if !strings.Contains(said, "static/core.css cannot be sliced") {
		t.Errorf("the report %q does not say core.css is unreadable", said)
	}
}
