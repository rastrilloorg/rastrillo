package ui

import (
	"strings"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/dates"
)

// A row's date is the convention's relative <time>: the app's words
// ("in 6 days"), the day a machine reads, and the full date in the
// page's language as its title, ahead of the rest of the meta line.
func TestListRowActionDrawsItsDateAsATime(t *testing.T) {
	german := NewLocalizer("de", "de", func(key string, _ ...any) string {
		return key
	})
	due := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	title := dates.For("de").Format("dateYear", due)
	got := render(t, "list-row-action", map[string]any{
		"L": german, "Href": "/actions/7", "Main": "Call the bank",
		"Date": due, "DateLabel": "in 6 Tagen", "Sub": "Paul",
	})
	want := `<small rst-row-sub><time datetime="2026-12-19" title="` +
		title + `">in 6 Tagen</time> · <bdi>Paul</bdi></small>`
	if !strings.Contains(got, want) {
		t.Errorf("the meta line is not the date then Sub\n got %s\nwant %s",
			got, want)
	}
}

// Without DateLabel the <time> says the date itself, and a pointer is
// read as a time.Time is, so a row needs no words of the app's to
// carry a date.
func TestListRowActionDateWithoutWordsShowsTheDate(t *testing.T) {
	german := NewLocalizer("de", "de", func(key string, _ ...any) string {
		return key
	})
	done := time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)
	short := dates.For("de").Format("date", done)
	title := dates.For("de").Format("dateYear", done)
	got := render(t, "list-row-action", map[string]any{
		"L": german, "Href": "/a", "Main": "M", "Date": &done,
	})
	want := `<small rst-row-sub><time datetime="2026-03-04" title="` +
		title + `">` + short + `</time></small>`
	if !strings.Contains(got, want) {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

// A nil pointer, a zero time or one before year 1, which no HTML
// datetime can say, is no date: the row has no <time>, and no meta line
// unless Sub gives it one.
func TestListRowActionAbsentDateDrawsNothing(t *testing.T) {
	var none *time.Time
	for name, date := range map[string]any{
		"nil pointer": none, "zero time": time.Time{},
		"year zero": time.Date(0, 12, 31, 0, 0, 0, 0, time.UTC),
	} {
		bare := render(t, "list-row-action", map[string]any{
			"Href": "/a", "Main": "M", "Date": date,
		})
		if strings.Contains(bare, "rst-row-sub") {
			t.Errorf("%s: a meta line with nothing in it: %s", name, bare)
		}
		withSub := render(t, "list-row-action", map[string]any{
			"Href": "/a", "Main": "M", "Date": date, "Sub": "Paul",
		})
		if !strings.Contains(withSub, `<small rst-row-sub>Paul</small>`) {
			t.Errorf("%s: Sub alone is not the meta line: %s", name, withSub)
		}
	}
}

// rowFields are the keys list-row-action reads without opt, which a
// struct caller has always had to carry.
type rowFields struct {
	Href, Main, Sub, Lead, LeadInitial  string
	StatusTone, StatusLabel             string
	ActionHref, ActionLabel, ActionAria string
}

// rowWithStringDate is a row struct written before Date was a key,
// with a field of that name holding text: it must render as it did,
// not fail the page.
type rowWithStringDate struct {
	rowFields
	Date string
}

func TestListRowActionIgnoresADateThatIsNotATime(t *testing.T) {
	got := render(t, "list-row-action", rowWithStringDate{
		rowFields: rowFields{Href: "/a", Main: "M", Sub: "Paul"},
		Date:      "2026-12-19",
	})
	if !strings.Contains(got, `<small rst-row-sub>Paul</small>`) ||
		strings.Contains(got, "<time") {
		t.Errorf("a string Date changed the row: %s", got)
	}
}

// rowParts is embedded by pointer, so its Date and Menu are promoted
// fields that a nil pointer leaves unreachable.
type rowParts struct {
	Date time.Time
	Menu []any
}

type rowWithParts struct {
	*rowParts
	rowFields
}

// A key promoted through a nil embedded pointer is absent, as the
// localizer already treats L: reading it must not panic the render.
func TestListRowActionNilEmbeddedPartsAreAbsent(t *testing.T) {
	got := render(t, "list-row-action", rowWithParts{
		rowFields: rowFields{Href: "/a", Main: "M", Sub: "Paul"},
	})
	if !strings.Contains(got, `<small rst-row-sub>Paul</small>`) {
		t.Errorf("got %s", got)
	}
}
