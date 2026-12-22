package names

import (
	"encoding/json"
	"net/url"
	"testing"

	"amadan.net/rastrillo/fiesta/v2"
)

// table decodes one of the contract's tables from the Fiesta go.mod
// pins, so a release that changes the reading fails here on the upgrade
// that brings it.
func table[Row any](t *testing.T, file string) []Row {
	t.Helper()
	raw, ok := fiesta.Spec(file)
	if !ok {
		t.Fatalf("Fiesta ships no spec/%s", file)
	}
	var rows []Row
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("spec/%s: %v", file, err)
	}
	if len(rows) == 0 {
		t.Fatalf("spec/%s has no rows, so it checks nothing", file)
	}
	return rows
}

func TestEveryNameReadsAsTheContractSays(t *testing.T) {
	type readingRow struct {
		In        string `json:"in"`
		Locale    string `json:"locale"`
		Parts     Parts  `json:"parts"`
		Ambiguous bool   `json:"ambiguous"`
		Alt       Parts  `json:"alt"`
	}
	for _, row := range table[readingRow](t, "name-reading.json") {
		got := Read(row.In, PolicyFor(row.Locale))
		want := Reading{row.Parts, row.Ambiguous, row.Alt}
		if got != want {
			t.Errorf("Read(%q) on a page in %q\n got %+v\nwant %+v",
				row.In, row.Locale, got, want)
		}
	}
}

func TestEveryEditedNameIsWrittenAsTheContractSays(t *testing.T) {
	type rebuildRow struct {
		Why     string `json:"why"`
		Locale  string `json:"locale"`
		OldName string `json:"prev_name"`
		Old     Parts  `json:"prev"`
		Next    Parts  `json:"next"`
		Want    string `json:"want"`
	}
	for _, row := range table[rebuildRow](t, "name-rebuild.json") {
		got := Rebuild(row.OldName, row.Old, row.Next, PolicyFor(row.Locale))
		if got != row.Want {
			t.Errorf("%s:\n got %q\nwant %q", row.Why, got, row.Want)
		}
	}
}

func TestEveryPostedFormReadsAsTheContractSays(t *testing.T) {
	type formRow struct {
		Why   string            `json:"why"`
		Base  string            `json:"base"`
		Form  map[string]string `json:"form"`
		Name  string            `json:"name"`
		Parts Parts             `json:"parts"`
	}
	for _, row := range table[formRow](t, "name-form.json") {
		values := url.Values{}
		for field, value := range row.Form {
			values.Set(field, value)
		}
		base := row.Base
		if base == "" {
			base = "name"
		}
		name, parts := FromValues(values, base)
		if name != row.Name || parts != row.Parts {
			t.Errorf("%s:\n got %q %+v\nwant %q %+v",
				row.Why, name, parts, row.Name, row.Parts)
		}
	}
}
