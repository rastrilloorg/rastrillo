package vendored_test

import (
	"slices"
	"testing"

	"amadan.net/rastrillo/fiesta/v2"
	"amadan.net/rastrillo/rastrillo/internal/vendored"
)

func TestTheComponentStylesheetsAreVendored(t *testing.T) {
	want := []string{"data.css", "name.css", "address.css"}
	if sheets := vendored.ComponentStylesheets(); !slices.Equal(
		sheets, want) {
		t.Fatalf("component stylesheets are %q, want %q", sheets, want)
	}
	for _, sheet := range want {
		if !slices.Contains(vendored.Names(), sheet) {
			t.Errorf("%s is not vendored, so no app has it to link",
				sheet)
		}
	}
}

// The field's markup alone asks for name.css, before any script has
// drawn the reading, since the disclosures are there with scripts off.
func TestTheNameFieldAsksForNameCSS(t *testing.T) {
	for _, hook := range []string{"rst-name-parts", "rst-name-more",
		"rst-name-reading"} {
		if got := vendored.NeededStylesheets([]string{hook}); !slices.Equal(
			got, []string{"name.css"}) {
			t.Errorf("%s asks for %q, want name.css", hook, got)
		}
	}
}

// A page asks for data.css by showing any hook only it styles: the
// table's, a chart's or a sparkline's. Fiesta 2.2.0's data.css also
// names the status pill, for one inside a table, and a pill alone must
// not cost its page the file.
func TestEveryHookOnlyDataCSSStylesAsksForIt(t *testing.T) {
	styled, err := vendored.StyledHooks(fiesta.DataCSS())
	if err != nil {
		t.Fatal(err)
	}
	if !styled["rst-status"] {
		t.Error("data.css no longer names rst-status, so the case " +
			"below holds nothing")
	}
	delete(styled, "rst-status")
	for hook := range styled {
		if got := vendored.NeededStylesheets([]string{hook}); !slices.Equal(
			got, []string{"data.css"}) {
			t.Errorf("%s asks for %q, want data.css", hook, got)
		}
	}
	for _, hook := range []string{"rst-card", "rst-stat", "rst-lgrid",
		"rst-status"} {
		if got := vendored.NeededStylesheets([]string{hook}); len(got) != 0 {
			t.Errorf("%s, which core.css styles, asks for %q",
				hook, got)
		}
	}
}

func TestShellStylesheetsAreVendored(t *testing.T) {
	sheets := vendored.ShellStylesheets()
	want := []string{"shell-console.css", "shell-sidebar.css",
		"shell-topbar.css"}
	if !slices.Equal(sheets, want) {
		t.Fatalf("shell stylesheets are %q, want %q", sheets, want)
	}
	for _, sheet := range sheets {
		if !slices.Contains(vendored.Names(), sheet) {
			t.Errorf("%s is not vendored, so no app has it to link",
				sheet)
		}
	}
}

// A page links the file of the shell its root names, and only that
// one, though it shows parts every shell file styles.
func TestShellStylesheetFollowsTheRoot(t *testing.T) {
	for _, kind := range fiesta.ShellNames() {
		hooks := []string{"rst-shell-bar", "rst-shell-" + kind}
		sheet, ok := vendored.ShellStylesheet(hooks)
		if want := "shell-" + kind + ".css"; !ok || sheet != want {
			t.Errorf("%q: got %q, %v; want %s",
				hooks, sheet, ok, want)
		}
	}
}

// Review Focus 3: shell parts on a page whose root names no shell,
// such as the account menu on a column page, are Fiesta's sidebar
// file's to style.
func TestShellPartsWithoutAKindGetSidebar(t *testing.T) {
	for _, kind := range fiesta.ShellNames() {
		bytes, _ := fiesta.ShellCSS(kind)
		styled, err := vendored.StyledHooks(bytes)
		if err != nil {
			t.Fatal(err)
		}
		if !styled["rst-shell-account"] {
			t.Fatalf("shell-%s.css does not style rst-shell-account",
				kind)
		}
	}
	sheet, ok := vendored.ShellStylesheet([]string{"rst-shell-account"})
	if !ok || sheet != "shell-sidebar.css" {
		t.Errorf("got %q, %v; want shell-sidebar.css", sheet, ok)
	}
}

// A page without shell parts links no shell file, though the shell
// files also style hooks every page shows, such as a card's.
func TestNoShellHooksNoShellFile(t *testing.T) {
	for _, hooks := range [][]string{
		{"rst-btn"}, {"rst-card", "rst-sr-only", "rst-dropdown"}, nil,
	} {
		if sheet, ok := vendored.ShellStylesheet(hooks); ok {
			t.Errorf("%q: got %q, want no shell file", hooks, sheet)
		}
	}
}

func TestNeededStylesheetsOrder(t *testing.T) {
	got := vendored.NeededStylesheets(
		[]string{"rst-table", "rst-shell-topbar"})
	want := []string{"shell-topbar.css", "data.css"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The page's one sliced link carries core.css and extras.css.
func TestCoreIsSlicedWithExtras(t *testing.T) {
	for name, want := range map[string][]string{
		"static/core.css": {"static/core.css", "static/extras.css"},
		"static/data.css": {"static/data.css"},
	} {
		if got := vendored.SlicedFrom(name); !slices.Equal(got, want) {
			t.Errorf("SlicedFrom(%q) = %q, want %q",
				name, got, want)
		}
	}
}

// A page's slice of core.css may also carry its shell's file; no other
// stylesheet's slice joins anything beyond SlicedFrom.
func TestCoreMayJoinEveryShellFile(t *testing.T) {
	want := []string{"static/shell-console.css", "static/shell-sidebar.css",
		"static/shell-topbar.css"}
	if got := vendored.JoinableWith("static/core.css"); !slices.Equal(
		got, want) {
		t.Errorf("JoinableWith(core.css) = %q, want %q", got, want)
	}
	if got := vendored.JoinableWith("static/data.css"); len(got) != 0 {
		t.Errorf("JoinableWith(data.css) = %q, want none", got)
	}
}
