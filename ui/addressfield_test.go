package ui

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// addressSearch is the attributes of the one search in markup.
func addressSearch(t *testing.T, markup string) map[string]string {
	t.Helper()
	root, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		t.Fatal(err)
	}
	for node := range root.Descendants() {
		found := map[string]string{}
		for _, attribute := range node.Attr {
			found[attribute.Key] = attribute.Val
		}
		if _, ok := found["data-rst-address"]; ok {
			return found
		}
	}
	t.Fatalf("no search in %s", markup)
	return nil
}

func TestAnAddressSearchGivesTheScriptWhatItReads(t *testing.T) {
	data := map[string]any{"Name": "home-search", "For": "home",
		"Suggest": "/address/suggest?a=1&b=2", "Details": "/address/details",
		"Label": `Find "home"`}
	got := addressSearch(t, render(t, "field-address", data))
	for name, want := range map[string]string{
		"id":                         "home-search",
		"data-rst-address-for":       "home",
		"data-rst-address-suggest":   "/address/suggest?a=1&b=2",
		"data-rst-address-details":   "/address/details",
		"data-rst-address-search":    `Find "home"`,
		"data-rst-address-none":      "No address found. Type it in below.",
		"data-rst-address-filled":    "Address filled in below.",
		"data-rst-select-results":    "{n} results",
		"data-rst-select-result-one": "1 result",
	} {
		if got[name] != want {
			t.Errorf("%s is %q, want %q", name, got[name], want)
		}
	}
	// Without its script the search is a gap above the boxes.
	if _, hidden := got["hidden"]; !hidden {
		t.Error("the search shows before its script has drawn it")
	}
}

// An address can be in another script than the page, where its house
// number would be drawn at the wrong end, and a country select is found
// by its autocomplete.
func TestTheBoxesAnAddressFills(t *testing.T) {
	data := map[string]any{"ID": "a", "Name": "a", "Label": "A",
		"Dir": "auto", "Autocomplete": "country",
		"Options": []map[string]any{}, "Short": false, "Plain": false}
	for partial, wants := range map[string][]string{
		"field": {` dir="auto"`}, "field-textarea": {` dir="auto"`},
		"field-select": {` autocomplete="country"`}} {
		for _, want := range wants {
			if !strings.Contains(render(t, partial, data), want) {
				t.Errorf("%s does not write%s", partial, want)
			}
		}
		if got := render(t, partial, map[string]any{"ID": "a",
			"Name": "a", "Label": "A"}); strings.Contains(got, "dir=") ||
			strings.Contains(got, "autocomplete=") {
			t.Errorf("%s writes what it was not given: %s", partial, got)
		}
	}
}

// With no For the script looks for a box for each part, and an empty one
// would send it looking for a box with no id.
func TestAnAddressSearchForPartsNamesNoBox(t *testing.T) {
	got := addressSearch(t, render(t, "field-address", map[string]any{
		"Name": "s", "Suggest": "/s", "Details": "/d"}))
	if value, ok := got["data-rst-address-for"]; ok {
		t.Errorf("data-rst-address-for is %q, want none", value)
	}
	if got["data-rst-address-search"] != "Search for an address" {
		t.Errorf("the label is %q", got["data-rst-address-search"])
	}
}
