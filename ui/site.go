package ui

import (
	"bytes"
	"html"
	"html/template"
	"image/png"
	"net/url"
	"path"
	"strings"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/internal/themecolour"
	"amadan.net/rastrillo/rastrillo/tmpl"
)

// Site is what an app calls itself: the name in the browser tab and in
// link previews, and the sentence under it there.
type Site struct{ Name, Description string }

// SiteHead is what the site-head partial writes an app's icon, colour
// and preview tags from, through the siteHead template func. Icon, IconICO,
// TouchIcon, Manifest and Card are fingerprinted, root-absolute paths,
// without the base path. Each field is "" when the app lacks the file
// or the setting, and its tag is then left out.
type SiteHead struct {
	Name, Description                        string
	Icon, IconICO, TouchIcon, Manifest, Card string
	// CardWidth and CardHeight are the Card's size in pixels, both 0 when
	// it is not a PNG that can be read.
	CardWidth, CardHeight int
	// ThemeLight and ThemeDark are the theme's page background in each
	// scheme.
	ThemeLight, ThemeDark string

	page *headPage // nil outside a page's own render
}

// headPage is the page whose blocks fill the tags.
type headPage struct {
	template *tmpl.Template
	assets   *rastrillo.Assets
}

// Site is the app's head values, for Go code that needs one, such as
// the icon's address.
func (pages *Pages) Site() SiteHead { return pages.site }

// newSiteHead reads the app's static files once, at boot. A nil assets
// cannot say which files exist, so it links none.
func newSiteHead(site Site, assets *rastrillo.Assets) SiteHead {
	head := SiteHead{Name: site.Name, Description: site.Description}
	if assets == nil {
		return head
	}
	head.Icon = existing(assets, "static/favicon.svg")
	head.IconICO = existing(assets, "static/favicon.ico")
	head.TouchIcon = existing(assets, "static/apple-touch-icon.png")
	head.Manifest = existing(assets, "static/site.webmanifest")
	head.Card = existing(assets, "static/og.png")
	head.CardWidth, head.CardHeight = pngSize(assets, "static/og.png")
	css, err := assets.ReadFile("static/theme.css")
	if err != nil {
		return head
	}
	if theme, ok := themecolour.Parse(css); ok {
		head.ThemeLight = theme.Background.Light
		head.ThemeDark = theme.Background.Dark
	}
	return head
}

// pngSize is a picture's size from its header, or zeros.
func pngSize(assets *rastrillo.Assets, name string) (width, height int) {
	picture, err := assets.ReadFile(name)
	if err != nil {
		return 0, 0
	}
	config, err := png.DecodeConfig(bytes.NewReader(picture))
	if err != nil {
		return 0, 0
	}
	return config.Width, config.Height
}

// existing is the fingerprinted path of a file the app has, or "".
func existing(assets *rastrillo.Assets, name string) string {
	if !assets.Has(name) {
		return ""
	}
	return assets.Path(name)
}

// onPage is head for one page's template func, where Block can run that
// page's blocks.
func (head SiteHead) onPage(
	page *tmpl.Template, assets *rastrillo.Assets,
) SiteHead {
	head.page = &headPage{template: page, assets: assets}
	return head
}

// Block is the plain text of one of the page's blocks, run with data.
// The tags take text, not {{template}}, because a quote in a title would
// end the content attribute it was written into, and because a template
// cannot tell that a block came out empty. Outside a page, and for a
// block nothing defines, it is "".
func (head SiteHead) Block(name string, data any) (string, error) {
	if head.page == nil || !head.page.template.Defined(name) {
		return "", nil
	}
	var written bytes.Buffer
	err := head.page.template.ExecuteTemplate(&written, name, data)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(html.UnescapeString(written.String())), nil
}

// Image is the absolute address of the page's preview image: its image
// block's https address, query and all, or the fingerprinted one of the
// static file it names. It is "" for anything else, a file the app lacks
// included, and for a file when the data has no Origin.
func (head SiteHead) Image(data any) (string, error) {
	image, err := head.Block("image", data)
	if err != nil || isExternal(image) {
		return image, err
	}
	if image == "" || head.page.assets == nil {
		return "", nil
	}
	return head.ShareURL(data, assetPath(head.page.assets, image)), nil
}

// isExternal reports whether address is an https URL with a host.
func isExternal(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && parsed.Scheme == "https" && parsed.Hostname() != ""
}

// assetPath is the fingerprinted path of the file address names, or ""
// for a file the app lacks. It takes static/a.png, /static/a.png and,
// because a page may write {{asset "static/a.png"}}, that path itself.
func assetPath(assets *rastrillo.Assets, address string) string {
	name := strings.TrimPrefix(address, "/")
	if found := existing(assets, name); found != "" {
		return found
	}
	extension := path.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	plain := strings.TrimSuffix(stem, path.Ext(stem)) + extension
	if found := existing(assets, plain); found == "/"+name {
		return found
	}
	return ""
}

// Locale is the page's locale as og:locale spells it, en_GB for en-GB,
// or "" when its region is not known: og:locale needs one.
// The language is the identity's, as the page's lang is: the number
// format can be another language's, and only lends its region to an
// identity of its own language that has none.
func (head SiteHead) Locale(data any) string {
	localizer := localizer(data)
	if localizer == nil {
		return ""
	}
	identity, format := localizer.Identity(), localizer.Format()
	language, _, _ := strings.Cut(identity, "-")
	region := regionOf(identity)
	if region == "" && strings.HasPrefix(format, language+"-") {
		region = regionOf(format)
	}
	if region == "" {
		return ""
	}
	return language + "_" + region
}

// regionOf is a locale tag's region, such as GB or 419, or "".
func regionOf(locale string) string {
	for index, part := range strings.Split(locale, "-") {
		switch {
		case index > 0 && len(part) == 1:
			return "" // an extension, whose parts can be two letters too
		case index > 0 && (len(part) == 2 || isNumericRegion(part)):
			return part
		}
	}
	return ""
}

// isNumericRegion reports whether part is a UN M.49 code: three digits.
func isNumericRegion(part string) bool {
	return len(part) == 3 && strings.Trim(part, "0123456789") == ""
}

// siteFuncs is the one template function behind site-head: siteHead,
// which ui.Pages binds per page and which is empty outside it. All else
// is a method of its value, so an app has one name to stay clear of.
func siteFuncs() template.FuncMap {
	return template.FuncMap{
		"siteHead": func() SiteHead { return SiteHead{} },
	}
}

// ShareURL is the absolute address of a root-absolute path: the Origin
// and Base the data carries, then path. It is "" without an Origin, and
// for any other path, which could change the host. The query and
// fragment are cut, wherever path came from: they can hold a live token
// or a private return address.
func (head SiteHead) ShareURL(data any, path string) string {
	origin := optString(data, "Origin")
	if origin == "" || !strings.HasPrefix(path, "/") ||
		strings.HasPrefix(path, "//") {
		return ""
	}
	return origin + pathFunc(data, withoutQuery(path))
}

// SharePath is the page's own path, from the data's Return.
func (head SiteHead) SharePath(data any) string {
	return withoutQuery(optString(data, "Return"))
}

// withoutQuery is address up to its query or fragment.
func withoutQuery(address string) string {
	if cut := strings.IndexAny(address, "?#"); cut >= 0 {
		return address[:cut]
	}
	return address
}
