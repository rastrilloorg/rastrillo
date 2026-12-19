package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"maps"
	"net/url"
	"reflect"
	"strings"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/basepath"
	"amadan.net/rastrillo/rastrillo/form"
	"amadan.net/rastrillo/rastrillo/rte"
)

// Option configures Funcs. No options is the framework's own behaviour,
// so Funcs() and Funcs(nothing) are the same thing.
type Option func(*config)

type config struct {
	locale string
	icon   func(string) template.HTML
	assets func() template.HTML
	t      func(key string, args ...any) string
	tf     func(key string, args ...any) string
}

// WithIcons points the icon and iconAssets seams at an app's own icon
// package — the one rastrillo new scaffolds:
//
//	tmpl := template.Must(template.New("").
//	        Funcs(ui.Funcs(ui.WithIcons(icons.Icon, icons.Assets))).
//	        ParseFS(ui.Templates(), "*.html"))
//
// Both functions are taken because neither can be derived from the
// other: assets is the <head> markup cdn and js delivery need, and an app
// that supplied only icon would leave those two modes silently broken. A
// nil, or a slug icon draws as "", gets the framework's (iconfallback.go).
func WithIcons(icon func(string) template.HTML, assets func() template.HTML) Option {
	return func(c *config) {
		if icon != nil {
			c.icon = iconOrFramework(icon)
		}
		if assets != nil {
			c.assets = assets
		}
	}
}

// WithT replaces T and Tf for a locale call without $L: how an app with
// its own rendering gets ui's partial defaults in the request's language.
// It remains until the app moves to ui.Pages, where the localizer in each
// page's data does this. See FuncsWith.
//
// It replaces Tf as well, with the same function: a translator already
// takes args (rastrillo.Tf's own shape), so binding only T would give an
// app its own wording for every plain default and the framework's English
// for the one sentence that interpolates a value.
func WithT(t func(key string, args ...any) string) Option {
	return func(c *config) {
		if t != nil {
			c.t = t
			c.tf = t
		}
	}
}

// Funcs returns the helpers ui's partials call, for an app to register on
// its own template tree:
//
//	tmpl := template.Must(template.New("").Funcs(ui.Funcs()).
//	        ParseFS(ui.Templates(), "*.html"))
//
// dict and list are the map/slice builders that let a caller compose a
// partial's one data value inline, with no Go view-model type per
// combination. icon resolves an icon by its rastrillo slug, defaulting to
// the framework's own vendored set, so {{icon "search"}} resolves
// identically inside a vendored partial and inside an app's own
// templates. iconAssets is whatever markup the app's icon delivery needs
// in <head> — empty for the vendored-inline default, so a layout can call
// it unconditionally and switching delivery needs no template edit. T
// resolves the framework's default strings — English, the framework base
// catalog, unless rebound. Partials call it only for their own defaults
// (a caller-supplied Label/CancelLabel/etc. always wins over T); it never
// reaches into an app's own catalog on this path. Tf is T with {name}
// placeholders filled from alternating name/value arguments — the
// wording that has a value inside the sentence rather than beside it
// ({{Tf "rastrillo.ui.error_ref" "ref" .Ref}}), which is a translation
// unit in a way string concatenation never is.
//
// dateWords is the date fields' vocabulary, JSON in one attribute — see
// its own doc comment below. menuGroup resolves the optional MenuGroup
// key every menu partial takes, defaulting to MenuGroupDefault; it reads
// the key reflectively so it stays optional whether the caller passed a
// dict or a Go struct. searchClear computes where a search's clear link
// goes: the app's own ClearHref if it passed one, otherwise the same
// screen with q dropped and every other carried pair kept.
//
// opt reads an optional key off a partial's data — a dict or a Go
// struct — and gives nil when it is absent: the one way a shipped
// partial reads a key added after struct callers existed, because a
// template reading .Key off a struct without that field is an Execute
// error. Tbdi is Tf for a sentence that carries text a visitor typed:
// the catalog string is HTML-escaped and each {name} becomes its value,
// escaped and isolated in <bdi> so an address in a right-to-left script
// cannot reorder the sentence around it.
//
// stageArt draws the stage shell's default backdrop from a seed, optTime
// reads an optional date, and siteHead is what the head tags need.
//
// rowMenuItems checks the row-menu partial's Items and hands the partial
// one ready-to-render item each, stopping the render on an item it
// cannot show. rteEditor does the same for rte-field's Editor, which the
// partial cannot do without: a missing one stops the render instead of
// drawing an editor with no format. paginationItems reads the pagination partial's Items and
// marks what a phone shows of them (see its own comment).
//
// displayURL and safeHref are form.DisplayURL and form.SafeHref, the
// read side of field-url: a stored address shown without its scheme,
// and linked only when it is http(s). They are here rather than left
// to each app because a template is where the link gets written, and
// html/template alone would pass a stored mailto: straight into href:
//
//	{{with safeHref .Site}}<a href="{{.}}" rel="noopener noreferrer">{{displayURL .}}</a>{{end}}
//
// T, Tf, Tbdi, Taround, number, displayValue, dateWords, money, actor
// and date (LocaleFuncs) take an optional leading $L, the request's *Localizer:
// {{T $L "key"}} uses that localizer's catalog and formatting locale.
// The form is decided by the first argument's type, so the legacy
// {{T "key"}} and a $L that is nil (the data carried no L) both answer
// from these options, exactly as before the localizer existed. money
// alone has no legacy form: {{money $L .Amount .Currency}}. localizer
// finds $L in the data ({{$L := localizer $}}), and withL adds it to a
// map passed to a partial. actor is rastrillo.ActorPhrase in the
// page's language, naming people through ActorName:
// {{actor $L .Actor}} is "Claude for Paul"; {{date $L .At "time"}} 9:09 PM.
//
// ui.Pages binds pageStylesheet, pageComponentStylesheets, pageScripts
// and neededScripts per page. Outside it, the first two are core.css,
// and extras.css then data.css, whole and unhashed, with no shell file:
// a render in a shell layout binds its own pageComponentStylesheets,
// after the theme: extras.css, static/shell-<kind>.css, data.css.
// pageScripts is fiesta.js and every optional script, neededScripts the
// component scripts. Bind your own pageStylesheet to link the hashed
// file or a slice (Assets.Stylesheet), as designsystem's shellAssets does.
//
// path puts the page's base path in front of a root-absolute URL:
// {{path $ (asset "static/theme.css")}}, {{path $ "/"}}. The base comes
// from the data's Base (ui.Localized carries it), not from a func bound
// per request, because this map is built once and shared by every
// request (see Localizer). With no Base, path returns its argument.
//
// An app is free to add its own entries on top; it must not drop these
// thirty-eight. The shipped partials and shells stop parsing without
// most of them, and the docs promise the rest.
func Funcs(opts ...Option) template.FuncMap {
	c := config{
		icon:   rastrillo.Icon,
		assets: func() template.HTML { return "" },
		t:      defaultT,
		tf:     defaultTf,
	}
	for _, opt := range opts {
		opt(&c)
	}
	m := template.FuncMap{
		"dict": dict, "list": list, "menuGroup": menuGroup, "searchClear": searchClear,
		"icon": c.icon, "iconAssets": c.assets,
		"opt": opt, "stageArt": stageArt,
		"displayURL": form.DisplayURL, "safeHref": form.SafeHref,
		"rowMenuItems": rowMenuItems, "paginationItems": paginationItems,
		"rteEditor": rteEditor,
		"localizer": localizer, "withL": withL,
		"strong": strong, "path": pathFunc, "optTime": optTime,
	}
	maps.Copy(m, localeFuncs(c))
	maps.Copy(m, scriptFuncs())
	maps.Copy(m, dataFuncs())
	maps.Copy(m, siteFuncs())
	return m
}

// FuncsWith is Funcs(WithT(t)): the T entry replaced, everything else the
// framework default.
//
// It remains for an app that keeps its own rendering until it moves to
// ui.Pages. Binding T on a per-request Clone of the templates is no
// longer the recommendation: build the pages once with ui.Pages, and let
// the localizer in each page's data choose the language. ui.Pages does
// not take these options.
//
// It also binds icon and iconAssets back to the framework's own set. An
// app with its own icons passes both seams every time,
// ui.Funcs(ui.WithT(t), ui.WithIcons(icons.Icon, icons.Assets)), or its
// icons revert to Lucide on every request with no error.
func FuncsWith(t func(key string, args ...any) string) template.FuncMap {
	return Funcs(WithT(t))
}

// ActorName turns a subject into the name the actor function shows, so
// a page says "Claude for Paul" rather than "Claude for 7". The
// framework cannot know how an app names its users, so the app sets
// this once at boot, before serving; nil, or an empty answer, shows the
// subject.
//
// A template has no request, so the actor function calls it with
// context.Background(): a lookup that needs the request's context (its
// transaction, its deadline) belongs in Go instead, through
// rastrillo.ActorPhrase with a name function that closes over it.
var ActorName func(ctx context.Context, subject string) string

// actorName reads ActorName at render time, not when Funcs is built,
// so an app that sets it after building its templates is still heard.
func actorName(subject string) string {
	if ActorName == nil {
		return ""
	}
	return ActorName(context.Background(), subject)
}

func defaultT(key string, _ ...any) string {
	if v, ok := rastrillo.BaseCatalog()[key]; ok {
		return v
	}
	return key
}

// defaultTf is defaultT plus {name} substitution: alternating
// name/value arguments, each {name} replaced wherever it appears, and a
// placeholder with no matching argument left verbatim so a translator's
// typo shows in the page instead of silently eating a sentence. The
// substitution happens before html/template escapes the result, so a
// value carrying markup is escaped like any other interpolated string.
//
// It covers the partials' own use and is deliberately not the same code
// as rastrillo.Locales.Tf. Two differences, neither reachable from a
// shipped partial: that one also accepts a single map argument, which
// this one ignores; and it walks the string once, while this one is a
// sequence of ReplaceAll calls, so a value that itself contains
// {another-name} would be substituted into by a later pass.
func defaultTf(key string, args ...any) string {
	s := defaultT(key)
	for i := 0; i+1 < len(args); i += 2 {
		name, ok := args[i].(string)
		if !ok {
			continue
		}
		s = strings.ReplaceAll(s, "{"+name+"}", fmt.Sprint(args[i+1]))
	}
	return s
}

// dateWordNames are the seventeen words datetime.js parses with, short
// name first because the short name is what the browser reads: the
// catalog key is rastrillo.ui.date_ + the name. They are the vocabulary
// half of the date_* keys — the ones whose values are |-separated lists
// of accepted spellings — and deliberately not the display half
// (date_set, date_hint, the quick picks), which the partials emit as
// their own attributes because each is a sentence in its own right.
var dateWordNames = []string{
	"today", "tomorrow", "yesterday", "next", "last", "in", "ago", "at",
	"day", "week", "month", "hour", "minute", "noon", "midnight", "am", "pm",
}

// dateWords returns the {{dateWords}} helper bound to one translator: it
// resolves all seventeen vocabulary keys through t and encodes them as a
// single JSON object, so a date field carries its whole parser
// vocabulary in one data-rst-date-words attribute instead of seventeen.
//
// It is bound rather than free-standing for the same reason T is: an app
// that rebinds T per request (see FuncsWith) gets the request's language
// in the words attribute too, and a field enhanced in Japanese parses
// Japanese. A free function reading the base catalog would have pinned
// every page's parser to English while every visible string localised —
// the most confusing possible half-failure.
//
// The result is a plain string, not template.HTMLAttr or template.JS:
// html/template escapes it as an ordinary attribute value, turning the
// JSON's quotes into &#34;, and getAttribute reverses that before
// JSON.parse ever sees it. Marking it "safe" would only disable the
// escaping that makes the attribute well-formed.
//
// json.Marshal sorts map keys, so the same catalog renders the same
// bytes every time.
func dateWords(t func(key string, args ...any) string) func() string {
	return func() string {
		words := make(map[string]string, len(dateWordNames))
		for _, name := range dateWordNames {
			words[name] = t("rastrillo.ui.date_" + name)
		}
		// A map[string]string of catalog values cannot fail to encode;
		// the empty object keeps a broken build rendering a page rather
		// than a template error, and the field still works unenhanced.
		encoded, err := json.Marshal(words)
		if err != nil {
			return "{}"
		}
		return string(encoded)
	}
}

// dict builds a map from alternating key/value arguments:
//
//	{{template "status-pill" dict "Tone" "positive" "Label" "Published"}}
//
// An odd argument count or a non-string key is an error, which
// html/template surfaces from Execute. Failing loudly beats silently
// dropping the trailing key — a partial rendering one field short is a
// bug that looks like a design decision.
func dict(pairs ...any) (map[string]any, error) {
	if len(pairs)%2 != 0 {
		return nil, fmt.Errorf("ui: dict wants an even number of arguments (key, value, …), got %d", len(pairs))
	}
	m := make(map[string]any, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		key, ok := pairs[i].(string)
		if !ok {
			return nil, fmt.Errorf("ui: dict key %d is %T, want string", i/2, pairs[i])
		}
		m[key] = pairs[i+1]
	}
	return m, nil
}

// MenuGroupDefault is the <details name> exclusivity group every menu
// the library emits joins unless its caller names another: the dropdown,
// locale-menu and bulk-bar partials, the row menus in the list grid, and
// the topbar shell's account menu. Sharing one group is what makes
// opening a row's kebab close the header menu — native, no script.
//
// A nested rst-menu-group must NOT use this value. <details name>
// exclusivity is document-wide rather than sibling-scoped, so a submenu
// sharing its parent's group closes that parent the instant it opens.
const MenuGroupDefault = "rst-menus"

// menuGroup resolves a partial's optional MenuGroup key to the group
// name its <details> should carry, defaulting to MenuGroupDefault.
//
// It exists rather than a plain {{if .MenuGroup}} in the template
// because ui's partials accept two data shapes — a dict-built
// map[string]any, and a Go struct, which the package doc offers exactly
// so a caller gets missing-field detection. A template action reading
// .MenuGroup off a struct that has no such field is an Execute error, so
// adding the key inline would have turned every existing struct caller's
// list screen into a 500 (examples/blog's blog.Filter is precisely such
// a caller, and did). Reading it reflectively keeps an optional key
// optional for both shapes, which is what "optional" has always meant
// for every other key in this library.
//
// Anything that is not a non-empty string — key absent, field absent,
// nil, empty, a number — is the default. A menu in no group at all is
// not a state worth being able to reach by accident: it would sit open
// beside the one the user just opened, which is the bug the group exists
// to prevent. A caller who genuinely wants that writes the <details>
// themselves; the markup idioms are hand-written anyway.
func menuGroup(data any) string {
	if name := optString(data, "MenuGroup"); name != "" {
		return name
	}
	return MenuGroupDefault
}

// deref walks pointers and interfaces down to the value inside, and
// reports whether it found one. A nil anywhere on the way is "no
// value" rather than a panic, because every caller here is reading a
// key that was allowed to be absent.
func deref(v reflect.Value) (reflect.Value, bool) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return reflect.Value{}, false
		}
		v = v.Elem()
	}
	return v, v.IsValid()
}

// optKey reads one optional key off a partial's data value, whichever
// of the two shapes it is: a dict-built map[string]any, or a Go struct
// (the shape the package doc offers so a caller gets missing-field
// detection instead of a silent empty). An absent key, an absent field,
// a nil, or a data value that is neither shape all come back invalid.
//
// It is reflective for the reason menuGroup's doc gives at length: a
// template action reading .Key off a struct that has no such field is
// an Execute error, so writing a new optional key inline would turn
// every existing struct caller's screen into a 500.
func optKey(data any, key string) reflect.Value {
	v, ok := deref(reflect.ValueOf(data))
	if !ok {
		return reflect.Value{}
	}
	var got reflect.Value
	switch v.Kind() {
	case reflect.Map:
		if v.Type().Key().Kind() == reflect.String {
			got = v.MapIndex(reflect.ValueOf(key).Convert(v.Type().Key()))
		}
	case reflect.Struct:
		// FieldByName panics on a field promoted through a nil embedded
		// pointer; that data merely lacks the key, as in localizer.
		if field, ok := v.Type().FieldByName(key); ok {
			got, _ = v.FieldByIndexErr(field.Index)
		}
	}
	if !got.IsValid() {
		return reflect.Value{}
	}
	got, _ = deref(got)
	return got
}

// optString is optKey narrowed to a string: anything that is not a
// string — key absent, nil, a number — reads as "".
func optString(data any, key string) string {
	got := optKey(data, key)
	if !got.IsValid() || got.Kind() != reflect.String {
		return ""
	}
	return got.String()
}

// optPairs reads a Hidden-shaped value — [][2]string as every caller in
// the library writes it, and anything else indexable two-deep, so a
// []any of []string from a dict works too. A pair that is not two
// strings is skipped rather than failing the render: a search box that
// drops one carried parameter is a bug you can see and fix; a 500 on a
// list screen is not.
func optPairs(data any, key string) [][2]string {
	v := optKey(data, key)
	if !v.IsValid() || (v.Kind() != reflect.Slice && v.Kind() != reflect.Array) {
		return nil
	}
	pairs := make([][2]string, 0, v.Len())
	for i := 0; i < v.Len(); i++ {
		p, ok := deref(v.Index(i))
		if !ok || (p.Kind() != reflect.Slice && p.Kind() != reflect.Array) || p.Len() < 2 {
			continue
		}
		name, okName := deref(p.Index(0))
		value, okValue := deref(p.Index(1))
		if !okName || !okValue || name.Kind() != reflect.String || value.Kind() != reflect.String {
			continue
		}
		pairs = append(pairs, [2]string{name.String(), value.String()})
	}
	return pairs
}

// pathFunc is the path template func: basepath.Join with the Base the
// data carries, read the way opt reads a key (a struct field, embedded
// included, or a map key). It calls Join rather than restating the rule,
// because a second copy would drift, and one that prefixed //host/x
// would turn a link to another site into a path on the hub.
func pathFunc(data any, p string) string {
	return basepath.Join(optString(data, "Base"), p)
}

// opt is optKey for templates: the value, or nil for an absent key, an
// absent or unexported field, or a nil.
func opt(data any, key string) any {
	v := optKey(data, key)
	if !v.IsValid() || !v.CanInterface() {
		return nil
	}
	return v.Interface()
}

// rowMenuItem is one row-menu entry as the partial renders it. Rule is
// set on the first destructive item that follows a plain one: the
// partial draws its <hr> there and nowhere else.
type rowMenuItem struct {
	Label, Href, Action string
	Hidden              [][2]string
	Danger, Rule        bool
}

// rowMenuItems validates row-menu's Items, a dict-built list or a slice
// of structs, and fails loudly (at Execute, the way dict does for an
// odd argument count) on a menu or an item it cannot render:
//
//   - no Name: the trigger would be announced as "Actions for" and
//     nothing else, on every row;
//   - no Label;
//   - both or neither of Href (a link) and Action (a POST);
//   - Danger without Href. A destructive item is a link to its confirm
//     page (skill/screens.md: confirm-form on its own URL, never fired from the
//     row), so Action alone has nowhere to confirm;
//   - Danger that is not a bool. "true" as a string would render the
//     destructive item as a plain one;
//   - Hidden without Action. Hidden fields ride a POST;
//   - Hidden that is not a list of pairs of strings, exactly two each.
//
// Silently dropping an item or a field, or rendering a destructive
// POST, are the failures this exists to rule out.
func rowMenuItems(data any) ([]rowMenuItem, error) {
	v := optKey(data, "Items")
	if !v.IsValid() || (v.Kind() != reflect.Slice && v.Kind() != reflect.Array) || v.Len() == 0 {
		return nil, fmt.Errorf("ui: row-menu wants Items, a non-empty list of items")
	}
	if optString(data, "Name") == "" {
		return nil, fmt.Errorf("ui: row-menu wants Name, the row's name, which the trigger's accessible name carries")
	}
	out := make([]rowMenuItem, 0, v.Len())
	plain, ruled := false, false
	for i := 0; i < v.Len(); i++ {
		item, ok := deref(v.Index(i))
		if !ok {
			return nil, fmt.Errorf("ui: row-menu item %d is nil", i)
		}
		it := item.Interface()
		m := rowMenuItem{Label: optString(it, "Label"), Href: optString(it, "Href"), Action: optString(it, "Action")}
		d := optKey(it, "Danger")
		dangerOK := !d.IsValid() || d.Kind() == reflect.Bool
		if d.IsValid() && dangerOK {
			m.Danger = d.Bool()
		}
		hidden, listOK, pairsOK := rowMenuHidden(it)
		m.Hidden = hidden
		switch {
		case m.Label == "":
			return nil, fmt.Errorf("ui: row-menu item %d has no Label", i)
		case (m.Href == "") == (m.Action == ""):
			return nil, fmt.Errorf("ui: row-menu item %d (%q) wants exactly one of Href (a link) and Action (a POST)", i, m.Label)
		case !dangerOK:
			return nil, fmt.Errorf("ui: row-menu item %d (%q) has a Danger that is not a bool", i, m.Label)
		case m.Danger && m.Href == "":
			return nil, fmt.Errorf("ui: row-menu item %d (%q) is Danger, so it needs Href: a destructive item links to its confirm page", i, m.Label)
		case !listOK:
			return nil, fmt.Errorf("ui: row-menu item %d (%q) has Hidden that is not a list of pairs", i, m.Label)
		case len(hidden) > 0 && m.Action == "":
			return nil, fmt.Errorf("ui: row-menu item %d (%q) carries Hidden, which only a POST (Action) item sends", i, m.Label)
		case !pairsOK:
			return nil, fmt.Errorf("ui: row-menu item %d (%q) has a Hidden entry that is not a pair of strings", i, m.Label)
		}
		if m.Danger && plain && !ruled {
			m.Rule, ruled = true, true
		}
		if !m.Danger {
			plain = true
		}
		out = append(out, m)
	}
	return out, nil
}

// rowMenuHidden reads an item's Hidden strictly, where optPairs is
// lenient. optPairs skips what it cannot read, which suits a search box
// carrying parameters along; here every skip is a field missing from
// the POST (a map read as a list was nothing at all, so an archive went
// out without its version). listOK is false when Hidden is there but
// is not a list; pairsOK is false when an entry is not exactly two
// strings. Absent, nil and empty are a list with nothing to send: a
// struct caller has the field, nil or empty, on every item, and a link
// item with nothing to send has broken no rule.
func rowMenuHidden(item any) (pairs [][2]string, listOK, pairsOK bool) {
	h := optKey(item, "Hidden")
	if !h.IsValid() {
		return nil, true, true
	}
	if h.Kind() != reflect.Slice && h.Kind() != reflect.Array {
		return nil, false, false
	}
	pairs = make([][2]string, 0, h.Len())
	for i := 0; i < h.Len(); i++ {
		p, ok := deref(h.Index(i))
		if !ok || (p.Kind() != reflect.Slice && p.Kind() != reflect.Array) || p.Len() != 2 {
			return pairs, true, false
		}
		name, okName := deref(p.Index(0))
		value, okValue := deref(p.Index(1))
		if !okName || !okValue || name.Kind() != reflect.String || value.Kind() != reflect.String {
			return pairs, true, false
		}
		pairs = append(pairs, [2]string{name.String(), value.String()})
	}
	return pairs, true, true
}

// strongArg is what {{strong x}} returns: a Tbdi value that renders as
// <bdi><strong>…</strong></bdi>. The emphasis travels with the
// placeholder, so a translation that puts the job's name after its
// progress still bolds the name; a CSS rule on the first <bdi> bolded
// whichever value a language led with. It is a string type and not a
// marker struct so that outside Tbdi, in a plain pipeline, it prints as
// its text and html/template escapes it like any other string: a stray
// {{strong}} cannot emit markup.
type strongArg string

func strong(v any) strongArg { return strongArg(fmt.Sprint(v)) }

// tbdi returns the {{Tbdi}} helper bound to one translator, like T and
// dateWords. It walks the catalog string once, left to right, so a
// value that itself contains {name} — an address a visitor typed — is
// printed rather than substituted into, which sequential ReplaceAll
// calls would do. The result is template.HTML because it carries <bdi>;
// every piece of text in it has been escaped here.
func tbdi(t func(key string, args ...any) string) func(key string, args ...any) template.HTML {
	return func(key string, args ...any) template.HTML {
		vals := map[string]string{}
		strongs := map[string]bool{}
		for i := 0; i+1 < len(args); i += 2 {
			if name, ok := args[i].(string); ok {
				vals[name] = fmt.Sprint(args[i+1])
				_, strongs[name] = args[i+1].(strongArg)
			}
		}
		src := t(key)
		var b strings.Builder
		for {
			open := strings.IndexByte(src, '{')
			if open < 0 {
				b.WriteString(template.HTMLEscapeString(src))
				break
			}
			end := strings.IndexByte(src[open:], '}')
			if end < 0 {
				b.WriteString(template.HTMLEscapeString(src))
				break
			}
			b.WriteString(template.HTMLEscapeString(src[:open]))
			if v, ok := vals[src[open+1:open+end]]; ok {
				if strongs[src[open+1:open+end]] {
					b.WriteString("<bdi><strong>" + template.HTMLEscapeString(v) + "</strong></bdi>")
				} else {
					b.WriteString("<bdi>" + template.HTMLEscapeString(v) + "</bdi>")
				}
			} else {
				b.WriteString(template.HTMLEscapeString(src[open : open+end+1]))
			}
			src = src[open+end+1:]
		}
		return template.HTML(b.String())
	}
}

// searchQueryName is the name list-bar-search gives its input, and
// therefore the one parameter "clear the search" is defined to drop.
// It is a constant rather than a literal because searchClear and the
// partial have to agree about it, and nothing else would notice if they
// stopped.
const searchQueryName = "q"

// searchClear is where list-bar-search's clear link goes.
//
// The ✕ a browser draws inside <input type="search"> is
// ::-webkit-search-cancel-button, and it does exactly what it is
// specified to do: it clears the input's VALUE. A GET form submits on
// submit, so nothing else happens — the results stand and the address
// bar still carries ?q=. The affordance looks like it worked and did
// not. extras.css suppresses that button and the partial renders this
// link in its place: a real navigation, so it works with JavaScript
// off, it is bookmarkable, and Back behaves.
//
// The default is the same screen with q dropped and everything else
// kept. Filters and sort ride in Hidden, and "clear the search" is not
// "reset the screen", so they survive.
//
// PAGINATION IS THE CASE THIS FUNCTION CANNOT DECIDE, and an app will
// meet it. Hidden is opaque name/value pairs; nothing in it says which
// one is the page. A page number from a searched result set is usually
// meaningless once the search is gone, but the partial cannot know
// which pair to drop, so it carries everything — and ClearHref is how
// an app says "and go back to page 1".
//
// An explicit ClearHref always wins. Action is read under both its
// names so list-bar can hand the computed default down to
// list-bar-search (it calls the search form's Action SearchAction), and
// so calling this twice on the way is the same answer, not a different
// one.
func searchClear(data any) string {
	if href := optString(data, "ClearHref"); href != "" {
		return href
	}
	action := optString(data, "Action")
	if action == "" {
		action = optString(data, "SearchAction")
	}
	var query []string
	for _, pair := range optPairs(data, "Hidden") {
		// A Hidden pair named q is the search itself, and an app that
		// carries its whole query string across the GET wholesale will
		// have one. Carrying it here would reinstate the exact bug this
		// link exists to fix: a ✕ that puts the query back.
		// list-bar-search's input is name="q", so that is the one name
		// this can be sure about.
		if pair[0] == searchQueryName {
			continue
		}
		query = append(query, url.QueryEscape(pair[0])+"="+url.QueryEscape(pair[1]))
	}
	if len(query) == 0 {
		// "?" and not "" on purpose: an empty href resolves to the
		// current URL, ?q= and all, so the link would do nothing at
		// all. A bare "?" is the current path with no query, which is
		// what clearing a search with nothing else to carry means.
		if action == "" {
			return "?"
		}
		return action
	}
	sep := "?"
	switch {
	case strings.HasSuffix(action, "?"), strings.HasSuffix(action, "&"):
		sep = ""
	case strings.Contains(action, "?"):
		sep = "&"
	}
	return action + sep + strings.Join(query, "&")
}

// list builds a slice from its arguments — pagination's Items, mostly:
//
//	{{template "pagination" dict "Items" (list
//	    (dict "Label" "1" "Current" true)
//	    (dict "Label" "2" "Href" "/posts?page=2"))}}
//
// It returns an empty, non-nil slice for no arguments so a template can
// range over the result unconditionally.
func list(items ...any) []any {
	out := make([]any, 0, len(items))
	return append(out, items...)
}

// paginationItem is one pagination control as the partial renders it.
// Label is whatever the app passed (the partial formats it with
// number). Step is the item's Rel, "prev" or "next": a phone draws it
// as a chevron. Wide marks an item only a wide strip shows; Narrow
// marks an ellipsis only a phone shows.
type paginationItem struct {
	Label                  any
	Href, Step             string
	Current, Disabled, Gap bool
	Wide, Narrow           bool
}

// rteEditor is rte-field's Editor, checked: an rte.Field, or a non-nil
// pointer to one. A missing key, a nil, or any other type is an Execute
// error. Without this a template calling .Editor.Allows on a missing
// value gets no error at all, only a partial that draws an empty toolbar
// and an empty data-rst-rte-format, so the script would mount over a
// field whose stored format nobody chose. The zero rte.Field is the full
// editor storing HTML, so naming it costs the caller nothing.
//
// An Editor whose atom declarations Check refuses is an error too: the field
// would treat those atoms as words on both sides, and an app finds that out
// from its first render rather than from a save that quietly stored words.
func rteEditor(value any) (rte.Field, error) {
	switch editor := value.(type) {
	case rte.Field:
		return editor, editor.Check()
	case *rte.Field:
		if editor != nil {
			return *editor, editor.Check()
		}
	}
	if value == nil {
		return rte.Field{}, fmt.Errorf("ui: rte-field wants Editor, an rte.Field (the zero rte.Field is the full editor storing HTML)")
	}
	return rte.Field{}, fmt.Errorf("ui: rte-field wants Editor to be an rte.Field, got %T", value)
}

// paginationItems reads the pagination partial's Items, a dict-built
// list or a slice of an app's own structs, and marks what a phone
// shows. A wide strip shows every item, as the app passed it. A phone
// has room for about seven 44px targets, and "Previous 1 … 3 4 5 … 9
// Next" wrapped onto two rows at 390, so there the items whose Rel is
// "prev" or "next" become chevrons, and of the pages only the first,
// the current and the last stay. Each run of items the phone skips
// shows exactly one ellipsis: the app's own Gap where the run has one,
// else one marked Narrow, which only a phone shows. The generated list
// actions list every page with no gaps, and a run hidden without an
// ellipsis would read as consecutive pages.
//
// Rel is what says an item is a step rather than a page. A label
// cannot: "Previous" is a word in one app's language, "First" is a
// control that is not a step, and both are text. So a strip with no
// Rel at all renders on a phone as it always has, every item shown, and
// an app opts in by marking its two steps. With no Current page there
// is nothing to keep between the ends, and every page shows. Reading
// never fails: the partial rendered any Items before this existed, and
// a strip that shows too much is better than a list screen that will
// not render.
func paginationItems(data any) []paginationItem {
	v := optKey(data, "Items")
	if !v.IsValid() || (v.Kind() != reflect.Slice && v.Kind() != reflect.Array) {
		return nil
	}
	items := make([]paginationItem, 0, v.Len())
	steps := false
	for i := 0; i < v.Len(); i++ {
		it := v.Index(i).Interface()
		item := paginationItem{
			Label: opt(it, "Label"), Href: optString(it, "Href"),
			Current: optBool(it, "Current"), Disabled: optBool(it, "Disabled"), Gap: optBool(it, "Gap"),
		}
		if rel := optString(it, "Rel"); !item.Gap && (rel == "prev" || rel == "next") {
			item.Step, steps = rel, true
		}
		items = append(items, item)
	}
	if !steps {
		return items
	}

	// What a phone always shows: the steps, and the first, current and
	// last pages.
	shown := map[int]bool{}
	first, last, current := -1, -1, -1
	for i, it := range items {
		switch {
		case it.Step != "":
			shown[i] = true
		case it.Gap:
		default:
			if first < 0 {
				first = i
			}
			last = i
			if it.Current && current < 0 {
				current = i
			}
		}
	}
	if current < 0 {
		return items
	}
	shown[first], shown[current], shown[last] = true, true, true

	out := make([]paginationItem, 0, len(items)+2)
	var run []paginationItem
	flush := func() {
		if len(run) == 0 {
			return
		}
		gap := -1
		for j := range run {
			if run[j].Gap && gap < 0 {
				gap = j
				continue
			}
			run[j].Wide = true
		}
		if gap < 0 {
			out = append(out, paginationItem{Gap: true, Narrow: true})
		}
		out = append(out, run...)
		run = nil
	}
	for i, it := range items {
		if !shown[i] {
			run = append(run, it)
			continue
		}
		flush()
		out = append(out, it)
	}
	flush()
	return out
}

// optBool is optKey narrowed to a bool: absent, nil or not a bool reads
// as false.
func optBool(data any, key string) bool {
	got := optKey(data, key)
	return got.IsValid() && got.Kind() == reflect.Bool && got.Bool()
}
