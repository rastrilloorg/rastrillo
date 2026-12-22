package ui

import (
	"maps"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/names"
	"golang.org/x/net/html"
)

// postedBy is what a browser would post for the markup with nothing
// touched: every named input and its value.
func postedBy(t *testing.T, markup string) url.Values {
	t.Helper()
	root, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		t.Fatal(err)
	}
	values := url.Values{}
	for node := range root.Descendants() {
		if node.Type != html.ElementNode || node.Data != "input" {
			continue
		}
		attributes := map[string]string{}
		for _, attribute := range node.Attr {
			attributes[attribute.Key] = attribute.Val
		}
		value := attributes["value"]
		if attributes["type"] != "hidden" {
			// What a text box does to a line break.
			value = strings.NewReplacer("\r", "", "\n", "").Replace(value)
		}
		values.Add(attributes["name"], value)
	}
	return values
}

// The field's whole promise to a server: drawn and posted untouched, it
// comes back as the name and parts it was drawn from. A part that went
// missing, or a reading drawn under another language, would store every
// name that passes through a form as corrected by a person.
func TestANameFieldPostedUntouchedChangesNothing(t *testing.T) {
	corrected := names.Parts{
		Prefix: "Dr", Given: "Antonia", Family: "Alzamora Silmon",
		Suffix: "Jr", Preferred: "Toni", Edited: true,
	}
	cases := map[string]map[string]any{
		"a new name":    {"Value": ""},
		"one word":      {"Value": "Sting"},
		"a guess":       {"Value": "Antonia Alzamora Silmon"},
		"another order": {"Value": "Nguyễn Văn An", "Locale": "vi"},
		"a comma":       {"Value": "Watson, Mary Jane"},
		"a nickname":    {"Value": `Dr David "Doc" Parsons, PhD`},
		"markup":        {"Value": `<b> "&amp;" Smith`},
		"no words":      {"Value": ","},
		"a correction": {"Value": "Antonia Alzamora Silmon",
			"Parts": corrected},
		"a correction on two lines": {"Value": "Mary Jane Watson",
			"Parts": names.Parts{Given: "Mary\nJane", Family: "Watson",
				Edited: true}},
		"a stored correction": {"Value": "Antonia Alzamora Silmon",
			"Parts": corrected.JSON()},
	}
	for why, data := range cases {
		for _, plain := range []bool{false, true} {
			data := maps.Clone(data)
			data["Name"], data["Label"] = "holder", "Your name"
			data["Plain"] = plain
			drawn, err := readNameField(data, nil)
			if err != nil {
				t.Fatal(err)
			}
			posted := postedBy(t, render(t, "field-name", data))
			name, parts := names.FromValues(posted, "holder")
			if name != data["Value"] || parts != drawn.Parts {
				t.Errorf("%s, plain %v:\n got %q %+v\nwant %q %+v",
					why, plain, name, parts, data["Value"], drawn.Parts)
			}
		}
	}
}

// A reading stored in another language is nobody's correction, and
// name.js will read the name afresh, so the one box does too. The plain
// form carries what is stored: no script reads it again there.
func TestANameFieldReadsAnUncorrectedNameInItsOwnLanguage(t *testing.T) {
	spanish := names.Read("Antonia Alzamora Silmon",
		names.PolicyFor("es")).Parts
	data := map[string]any{"Value": "Antonia Alzamora Silmon",
		"Parts": spanish, "Locale": "en"}
	if field, _ := readNameField(data, nil); field.Family != "Silmon" {
		t.Errorf("the one box draws last name %q, want Silmon", field.Family)
	}
	data["Plain"] = true
	if field, _ := readNameField(data, nil); field.Family !=
		"Alzamora Silmon" {
		t.Errorf("the plain form draws last name %q, want Alzamora Silmon",
			field.Family)
	}
}

var openDetails = regexp.MustCompile(`<details (rst-name-\w+) open>`)

func TestANameFieldOpensWhatAPersonWouldMiss(t *testing.T) {
	edited := names.Parts{Given: "Mary Jane", Family: "Watson", Edited: true}
	cases := []struct {
		why  string
		data map[string]any
		want string
	}{
		{"a guess stays shut", map[string]any{
			"Value": "Mary Jane Watson"}, ""},
		{"a correction is what name.js reads open as", map[string]any{
			"Value": "Mary Jane Watson", "Parts": edited},
			"rst-name-parts"},
		{"a plain form with nothing folded away", map[string]any{
			"Value": "Mary Watson", "Plain": true}, ""},
		{"a plain form with a middle name", map[string]any{
			"Value": "Mary Jane Watson", "Plain": true}, "rst-name-more"},
	}
	for _, test := range cases {
		test.data["Name"] = "holder"
		got := ""
		markup := render(t, "field-name", test.data)
		for _, match := range openDetails.FindAllStringSubmatch(markup, -1) {
			got += match[1]
		}
		if got != test.want {
			t.Errorf("%s: open is %q, want %q", test.why, got, test.want)
		}
	}
}

func TestTheNameFieldTakesThePagesLanguage(t *testing.T) {
	data := map[string]any{"Name": "holder", "Value": "Wang Xiao Ming",
		"L": NewLocalizer("zh-Hans", "zh-Hans", defaultTf)}
	posted := postedBy(t, render(t, "field-name", data))
	if got := posted.Get("holder_policy"); got != "zh-Hans" {
		t.Errorf("the form says it was read in %q, want zh-Hans", got)
	}
	if got := posted.Get("holder_last"); got != "Wang" {
		t.Errorf("the last name is %q, want Wang", got)
	}
}

func TestANameFieldRefusesPartsItCannotRead(t *testing.T) {
	var out strings.Builder
	err := parseAll(t).ExecuteTemplate(&out, "field-name",
		map[string]any{"Name": "holder", "Parts": 7})
	if err == nil || !strings.Contains(err.Error(), "names.Parts") {
		t.Errorf("Parts of 7 gave %v, want an error naming names.Parts", err)
	}
}

func TestANameFieldKeepsWordsOnTwoLinesApart(t *testing.T) {
	data := map[string]any{"Name": "holder", "Value": "Mary\r\nJane Watson"}
	posted := postedBy(t, render(t, "field-name", data))
	for _, field := range []string{"holder", "holder_prev"} {
		if got := posted.Get(field); got != "Mary Jane Watson" {
			t.Errorf("%s is drawn as %q, want one line", field, got)
		}
	}

	data["Plain"] = true
	posted = postedBy(t, render(t, "field-name", data))
	if name, _ := names.FromValues(posted, "holder"); name !=
		"Mary\nJane Watson" {
		t.Errorf("the plain form turned the name into %q", name)
	}
}

// Somebody with only a last name has a name, and a browser can't ask for
// one box or the other. So neither is required, and the app checks the
// name it gets back.
func TestAPlainNameFieldLetsALastNameStandAlone(t *testing.T) {
	markup := render(t, "field-name", map[string]any{
		"Name": "holder", "Plain": true, "Required": true})
	if strings.Contains(markup, " required>") ||
		strings.Contains(markup, " required ") {
		t.Error("the browser refuses the form while one box is empty")
	}
	if !strings.Contains(markup, "rst-field-required") {
		t.Error("nothing says that the name is required")
	}
}
