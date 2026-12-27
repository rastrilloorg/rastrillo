package designsystem

import (
	"fmt"
	"html/template"
	"io/fs"
	"regexp"
	"strings"
	"sync"

	"amadan.net/rastrillo/rastrillo/internal/codeview"
	"amadan.net/rastrillo/rastrillo/ui"
)

// call is one sample's template call: the source the Template tab shows,
// and the value . must be when that source runs, which is empty unless
// the sample binds a placeholder.
type call struct {
	Source string
	Dot    map[string]any
}

// callFor is the call that renders one sample, generated from the same
// value the preview was rendered from. Every partial sample has a
// Template tab because the rendered HTML alone taught the hand-rolling
// the framework forbids, and lost the partial's own logic: meter clamps
// Percent 140 to 100, and HTML copied out of it carries the wrong
// number. An error names the partial, the state and the value's type,
// and fails the build.
func callFor(partial string, s sample, locale string) (call, error) {
	if len(s.Below) > 0 {
		return callWithBelow(partial, s, locale)
	}
	if len(s.Calls) > 0 {
		return callsFor(partial, s, locale)
	}
	data := localData(locale, s.Data)
	if s.Build != nil {
		data = s.Build(locale)
	}
	src, dot, err := codeview.Call(partial, data, partialKeys()[partial], s.Bind)
	if err != nil {
		return call{}, fmt.Errorf("%s (%s): %w", partial, s.State, err)
	}
	return call{Source: src, Dot: dot}, nil
}

// partialCall is one more partial a state's page calls, and its data.
type partialCall struct {
	Name string
	Data map[string]any
}

// callWithBelow is a state's call and the ones under it, one a line.
func callWithBelow(
	partial string, state sample, locale string,
) (call, error) {
	below := state.Below
	state.Below = nil
	first, err := callFor(partial, state, locale)
	if err != nil {
		return call{}, err
	}
	sources := []string{first.Source}
	for _, next := range below {
		each, err := callFor(next.Name,
			sample{State: state.State, Data: next.Data}, locale)
		if err != nil {
			return call{}, err
		}
		sources = append(sources, each.Source)
	}
	return call{Source: strings.Join(sources, "\n"), Dot: first.Dot}, nil
}

// renderWithBelow executes a state and the calls under it.
func renderWithBelow(
	tmpl *template.Template, name string, index int, state sample,
	locale string,
) (template.HTML, error) {
	below := state.Below
	state.Below = nil
	html, err := renderSample(tmpl, name, index, state, locale)
	for _, next := range below {
		if err != nil {
			return "", err
		}
		var each template.HTML
		each, err = renderSample(tmpl, next.Name, 0,
			sample{Data: next.Data}, locale)
		html += "\n" + each
	}
	return html, err
}

// callsFor is a composed state's calls, one a line, in the order the
// page writes them.
func callsFor(partial string, state sample, locale string) (call, error) {
	sources := make([]string, 0, len(state.Calls))
	for _, value := range state.Calls {
		one := state
		one.Calls, one.Data = nil, value
		each, err := callFor(partial, one, locale)
		if err != nil {
			return call{}, err
		}
		sources = append(sources, each.Source)
	}
	return call{Source: strings.Join(sources, "\n")}, nil
}

// renderCalls executes a composed state: the partial once per value,
// one a line, as the page writes them.
func renderCalls(
	tmpl *template.Template, name string, state sample, locale string,
) (template.HTML, error) {
	pieces := make([]string, 0, len(state.Calls))
	for _, value := range state.Calls {
		var buf strings.Builder
		err := tmpl.ExecuteTemplate(&buf, name, localData(locale, value))
		if err != nil {
			return "", err
		}
		pieces = append(pieces, buf.String())
	}
	return template.HTML(strings.Join(pieces, "\n")), nil
}

var (
	keysOnce      sync.Once
	keysByPartial map[string][]string
)

// partialKeys is each partial's keys in the order its own Keys: comment
// block lists them, read off ui's templates once. A call written in
// that order reads like the partial's documentation; a key the block
// does not list follows alphabetically, so either way the order is the
// same on every render.
func partialKeys() map[string][]string {
	keysOnce.Do(func() {
		keysByPartial = map[string][]string{}
		files, err := fs.Glob(ui.Templates(), "*.html")
		if err != nil {
			panic("designsystem: listing ui's templates: " + err.Error())
		}
		for _, name := range files {
			src, err := fs.ReadFile(ui.Templates(), name)
			if err != nil {
				panic("designsystem: reading " + name + ": " + err.Error())
			}
			for partial, keys := range parseKeys(string(src)) {
				keysByPartial[partial] = keys
			}
		}
	})
	return keysByPartial
}

var (
	keysDefine = regexp.MustCompile(`\{\{define "([^"]+)"\}\}`)
	// A key line: one or more capitalised names, comma-separated, then
	// at least two spaces and the type. Continuation lines and prose in
	// the block do not match: they start lower-case, or have one space
	// after their first word.
	keysLine = regexp.MustCompile(`^(\s+)([A-Z][A-Za-z]*(?:, [A-Z][A-Za-z]*)*)\s{2,}\S`)
)

// parseKeys reads one template file's Keys: blocks and gives each to
// the {{define}} that follows it. Only lines at the block's own indent
// count, so row-menu's nested item keys (Label, Href, …) are not taken
// for the partial's.
func parseKeys(src string) map[string][]string {
	out := map[string][]string{}
	var pending []string
	in, indent := false, ""
	for _, line := range strings.Split(src, "\n") {
		if m := keysDefine.FindStringSubmatch(line); m != nil {
			out[m[1]] = pending
			pending, in = nil, false
			continue
		}
		if strings.TrimSpace(line) == "Keys:" {
			pending, in, indent = nil, true, ""
			continue
		}
		if !in {
			continue
		}
		m := keysLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if indent == "" {
			indent = m[1]
		}
		if m[1] != indent {
			continue
		}
		pending = append(pending, strings.Split(m[2], ", ")...)
	}
	return out
}
