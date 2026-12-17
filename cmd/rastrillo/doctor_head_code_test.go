package main

import (
	"fmt"
	"go/format"
	"path/filepath"
	"strings"
	"testing"
)

// The lines alone prove nothing: each must be in the code the scaffold
// had it in, or the edit could be to some other type's value.
func TestUpgradeCodeChecksWhatOwnsTheLine(t *testing.T) {
	render := head058(t, "render-0.58.go.txt")
	bare := head058(t, "bare-render-0.58.go.txt")
	signin := head058(t, "auth-0.58.go.txt")
	routes := head058(t, "routes-0.58.go.txt")
	main := head058(t, "bare-main-0.58.go.txt")
	const config = "ui.NewPages(ui.PagesConfig{"
	const values = "values := map[string]any{}"
	const localized = "localized := ui.ForRequest(request)"
	const guarded = "routes.Group(func(guarded *action.Routes) {"
	const run = "rastrillo.Run(rastrillo.Options{"
	ui, own := `"`+rastrilloModule+`/ui"`, `"club/internal/ui"`
	asRender := func(src string) (string, bool) {
		return upgradeRender(src, "club")
	}
	asSignin := func(src string) (string, bool) {
		return upgradeSignin(src, "club")
	}
	asMain := func(src string) (string, bool) {
		return upgradeMain(src, "CLUB_ORIGIN")
	}
	for _, test := range []struct {
		name, src, old, with string
		upgrade              func(string) (string, bool)
		lost                 string
	}{
		{"a config of its own", render, config,
			"newPagesFrom(pageSettings{", asRender, "Site:"},
		{"another constructor", render, config,
			"newPagesFrom(ui.PagesConfig{", asRender, "Site:"},
		{"another map", render, values, "values := pageData{}", asRender,
			`"Origin"`},
		{"another localized", render, localized,
			"localized := ourRequest(request)", asRender, `"Origin"`},
		{"another ui", render, ui, own, asRender, "Origin"},
		{"another function", render, "func withRequest(", "func withQuery(",
			asRender, `"Origin"`},
		{"a ui of the function's own", render,
			"func withRequest(request", "func withRequest(ui helpers, request",
			asRender, `"Origin"`},
		{"a config with its own ui", render, "func newPages() (",
			"func newPages(ui helpers) (", asRender, "Site:"},
		{"another sign-in function", signin, ") renderSignin(",
			") renderOther(", asSignin, "localized"},
		{"another bare function", bare, "func render(", "func renderOther(",
			asRender, `"Origin"`},
		{"a sign-in config of its own", signin, config,
			"newPagesFrom(pageSettings{", asSignin, "Site:"},
		{"another group", routes, guarded,
			"routes.Group(func(guarded *ours.Routes) {", upgradeRoutes,
			"WithOrigin"},
		{"another runner", main, run, "ours.Run(ours.Options{", asMain,
			"WithOrigin"},
	} {
		src := strings.Replace(test.src, test.old, test.with, 1)
		if src == test.src {
			t.Fatalf("%s: no %q", test.name, test.old)
		}
		edited, _ := test.upgrade(src)
		if strings.Contains(edited, test.lost) {
			t.Errorf("%s: the edit added %s", test.name, test.lost)
		}
	}
}

// The stock files become the ones rastrillo new writes today.
func TestUpgradeRenderAndRoutesStockOnly(t *testing.T) {
	accounts := freshScaffold(t, "--scaffold", "accounts")
	bare := freshScaffold(t, "--scaffold", "bare")
	render, _ := upgradeRender(head058(t, "render-0.58.go.txt"), "club")
	bareRender, _ := upgradeRender(head058(t, "bare-render-0.58.go.txt"),
		"club")
	routes, _ := upgradeRoutes(head058(t, "routes-0.58.go.txt"))
	main, _ := upgradeMain(head058(t, "bare-main-0.58.go.txt"),
		"CLUB_ORIGIN")
	auth, _ := upgradeSignin(head058(t, "auth-0.58.go.txt"), "club")
	// The scaffold sets Origin after SignedIn, doctor after Base.
	const origin = "\tvalues[\"Origin\"] = localized.Origin\n"
	if strings.Count(render, origin) != 1 {
		t.Errorf("render.go does not set Origin once:\n%s", render)
	}
	for _, test := range []struct{ name, got, want string }{
		{"render.go", strings.Replace(render, origin, "", 1),
			strings.Replace(readScaffold(t, accounts, "internal", "club",
				"render.go"), origin, "", 1)},
		{"bare's render.go", bareRender, readScaffold(t, bare, "internal",
			"club", "render.go")},
		{"routes.go", routes, readScaffold(t, accounts, "internal", "club",
			"routes.go")},
		{"bare's main.go", main, readScaffold(t, bare, "cmd", "club",
			"main.go")},
	} {
		if test.got != test.want {
			t.Errorf("%s is\n%s\nwant\n%s", test.name, test.got, test.want)
		}
	}
	for name, src := range map[string]string{"render.go": render,
		"auth.go": auth} {
		if clean, err := format.Source([]byte(src)); err != nil ||
			string(clean) != src {
			t.Errorf("%s is not gofmt-clean (%v):\n%s", name, err, src)
		}
	}
	for _, want := range []string{"Assets: assets, Site: site,",
		"brand(localized.Base)", "\nfunc brand(", "localized.Origin"} {
		if strings.Count(auth, want) != 1 {
			t.Errorf("auth.go does not hold %q once:\n%s", want, auth)
		}
	}
}

// Every upgraded file run through the same step again is unchanged.
func TestUpgradeAppCodeTwice(t *testing.T) {
	for fixture, upgrade := range map[string]func(string) (string, bool){
		"render-0.58.go.txt": func(src string) (string, bool) {
			return upgradeRender(src, "club")
		},
		"routes-0.58.go.txt": upgradeRoutes,
		"bare-main-0.58.go.txt": func(src string) (string, bool) {
			return upgradeMain(src, "CLUB_ORIGIN")
		},
		"auth-0.58.go.txt": func(src string) (string, bool) {
			return upgradeSignin(src, "club")
		},
	} {
		edited, changed := upgrade(head058(t, fixture))
		again, twice := upgrade(edited)
		if !changed || twice || again != edited {
			t.Errorf("%s: first run changed it: %v, second: %v", fixture,
				changed, twice)
		}
	}
}

func TestCustomisedCodeGetsAdvice(t *testing.T) {
	dir, code := headApp(t, accounts058)
	render := filepath.Join(code, "render.go")
	edit058(t, render,
		`values["Scheme"], values["Base"] = localized.Scheme, localized.Base`,
		`values["Scheme"] = localized.Scheme`+"\n\t"+
			`values["Base"] = localized.Base`)
	auth := filepath.Join(code, "auth.go")
	edit058(t, auth, `{"Name": "club"}`, `{"Name": "The Club"}`)
	routes := filepath.Join(code, "routes.go")
	edit058(t, routes, `guarded.Guard("csrf", csrf.Protect(app.origin))`,
		`guarded.Guard("csrf", csrf.Protect(app.origin, trusted...))`)
	before := readScaffold(t, routes)
	output := doctored(t, dir)
	says(t, output,
		fmt.Sprintf("internal/club/render.go:%d: %s", lineNumber(t,
			readScaffold(t, render), `values["Base"]`), doctorBaseLeft),
		fmt.Sprintf("internal/club/auth.go:%d: %s", lineNumber(t,
			readScaffold(t, auth), `"Brand":`), doctorBrandLeft),
		fmt.Sprintf("internal/club/routes.go:%d: ", lineNumber(t, before,
			"csrf.Protect(")))
	fixed(t, dir, false)
	if readScaffold(t, routes) != before {
		t.Error("-fix edited a guard it does not recognise")
	}
	if got := readScaffold(t, auth); !strings.Contains(got, "The Club") {
		t.Errorf("-fix renamed the sign-in screen:\n%s", got)
	}
	if got := readScaffold(t, render); !strings.Contains(got,
		"Site: site") || strings.Contains(got, "Origin") {
		t.Errorf("-fix left the stock half, or edited the other:\n%s", got)
	}
}

// A package that already has something called site would not compile with
// the scaffold's variable, so nothing names it. Nor is a site that is
// another type, or is there only in some builds, one to pass to ui.
func TestFixLeavesAnAppWithItsOwnSite(t *testing.T) {
	const head = "package club\n\nimport \"" + rastrilloModule + "/ui\"\n\n"
	const site = "ui.Site{Name: \"The Club\"}\n"
	for name, file := range map[string][2]string{
		"another site": {"venue.go",
			"package club\n\ntype site struct{ Address string }\n"},
		"an interface": {"venue.go", head + "var site any = " + site},
		"a build tag": {"venue.go", "//go:build !demo\n\n" + head +
			"var site = " + site},
		"a platform's file": {"venue_linux.go", head + "var site = " + site},
	} {
		t.Run(name, func(t *testing.T) { leavesItsSite(t, file[0], file[1]) })
	}
}

func leavesItsSite(t *testing.T, name, src string) {
	t.Helper()
	dir, code := headApp(t, accounts058)
	mustWrite(t, filepath.Join(code, name), src)
	render := readScaffold(t, code, "render.go")
	auth := readScaffold(t, code, "auth.go")
	says(t, doctored(t, dir), fmt.Sprintf("internal/club/render.go:%d: ",
		lineNumber(t, render, "ui.PagesConfig{")),
		fmt.Sprintf("internal/club/auth.go:%d: ",
			lineNumber(t, auth, "ui.PagesConfig{")))
	fixed(t, dir, false)
	for name, want := range map[string]string{"render.go": render,
		"auth.go": auth} {
		if readScaffold(t, code, name) != want {
			t.Errorf("-fix edited %s", name)
		}
	}
}

// The app's settings moved to a file of their own: another site beside
// them would not compile. The rest of render.go is still the scaffold's.
func TestFixFindsTheSiteInAnotherFile(t *testing.T) {
	dir, code := headApp(t, accounts058)
	mustWrite(t, filepath.Join(code, "settings.go"), "package club\n\n"+
		"import \""+rastrilloModule+"/ui\"\n\n"+
		"var site = ui.Site{Name: \"The Club\"}\n")
	fixed(t, dir, false)
	render := readScaffold(t, code, "render.go")
	if strings.Contains(render, "ui.Site{") ||
		!strings.Contains(render, "localized.Origin") {
		t.Errorf("-fix declared a second site, or left the origin:\n%s",
			render)
	}
	checkIcons(t, filepath.Join(code, "static"), "The Club")
}

// A sign-in page the person changed is named, with the blocks it lacks,
// once the stage writes a preview. Adding them first is no clash.
func TestDoctorNamesASigninPageThatSharesItself(t *testing.T) {
	stock, shares, _ := strings.Cut(scaffoldFile("signin.html"),
		"{{/* A protected page")
	advice := func(blocks string) string {
		return "internal/club/templates/signin.html: " +
			fmt.Sprintf(doctorSigninShares, blocks)
	}
	const title = `{{define "share-title"}}{{(siteHead).Name}}{{end}}`
	const path = `{{define "share-path"}}/{{end}}`
	for name, test := range map[string]struct{ src, told string }{
		"neither block": {"{{/* Ours. */}}\n" + stock,
			advice(title + " and " + path)},
		"title only": {stock + title, advice(path)},
		"path only":  {stock + path, advice(title)},
		"both":       {"{{/* Ours. */}}\n" + stock + "{{/* x" + shares, ""},
	} {
		dir, code := headApp(t, accounts058)
		page := filepath.Join(code, "templates", "signin.html")
		mustWrite(t, page, test.src)
		for _, output := range []string{doctored(t, dir),
			fixed(t, dir, false) + doctored(t, dir)} {
			told := strings.Contains(output, "previews as this page")
			if told != (test.told != "") ||
				!strings.Contains(output, test.told) {
				t.Errorf("%s: want %q in\n%s", name, test.told, output)
			}
		}
		if readScaffold(t, page) != test.src {
			t.Errorf("%s: -fix edited the page", name)
		}
		if !strings.Contains(readScaffold(t, layoutOf(dir)), "site-head") {
			t.Errorf("%s: -fix left site-head out", name)
		}
	}
}

// A second func called brand would not compile.
func TestFixLeavesAnAppWithItsOwnBrand(t *testing.T) {
	dir, code := headApp(t, accounts058)
	mustWrite(t, filepath.Join(code, "brand.go"),
		"package club\n\nfunc brand() string { return \"club\" }\n")
	before := readScaffold(t, code, "auth.go")
	says(t, doctored(t, dir), fmt.Sprintf("internal/club/auth.go:%d: %s",
		lineNumber(t, before, `"Brand":`), doctorBrandLeft))
	fixed(t, dir, false)
	if readScaffold(t, code, "auth.go") != before {
		t.Error("-fix edited auth.go")
	}
}
