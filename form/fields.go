package form

import (
	"net/http"
	"strings"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/formbody"
	"amadan.net/rastrillo/rastrillo/number"
)

// Kind is how a Field's submitted text is read. The zero value is
// Text, so a plain Field{Name: "Title"} does the common thing.
type Kind string

const (
	// Text is trimmed on the way in — the stored value AND the
	// re-render echo are both the trimmed text.
	Text Kind = ""
	// Textarea is preserved exactly as typed: the value and the echo
	// keep the raw submission (leading/trailing whitespace included),
	// and only the required check trims.
	Textarea Kind = "textarea"
	// Money parses through ParseCents (integer cents; see its doc for
	// what it refuses). The echo keeps the raw text so a rejected
	// "12.345" re-renders as typed, and an empty optional Money is 0.
	// With Field.Currency set it reads that currency's amount instead,
	// read back with Parsed.Minor (moneyfield.go).
	Money Kind = "money"
	// Date parses the wire format "2006-01-02" (time.DateOnly) via
	// time.ParseInLocation in Field.Location (nil = time.UTC). The
	// echo keeps the raw text; an empty optional Date is the zero
	// time.Time, never an error.
	Date Kind = "date"
	// Time parses the wire format "15:04" — a bare clock reading, no
	// location involved. The echo keeps the raw text; an empty
	// optional Time reports ok=false from Parsed.Time, never an error.
	Time Kind = "time"
	// DateTime parses the wire format "2006-01-02T15:04" via
	// time.ParseInLocation in Field.Location (nil = time.UTC), same as
	// Date. The echo keeps the raw text; an empty optional DateTime is
	// the zero time.Time, never an error.
	DateTime Kind = "datetime"
	// URL reads a web address through NormaliseURL: the scheme is
	// optional and the stored value is an http(s) URL, read back with
	// String. The echo keeps the raw text; an empty optional URL is "",
	// never an error. A refused value reads back as "", so nothing that
	// failed validation can reach storage by a handler forgetting OK.
	URL Kind = "url"
	// Number reads a plain number in a locale, exactly, as a money
	// field reads an amount (numberfield.go), read back with
	// Parsed.Number as a number.Decimal. Field.Locale or LocaleEcho
	// names the locale; Strict, Negative and StoredNumber work as
	// they do for money. Its errors are rastrillo.ui.number_* keys.
	Number Kind = "number"
)

// Field declares one form field for Parse.
type Field struct {
	Name     string
	Kind     Kind
	Required bool
	// Location is the zone Date and DateTime parse their wire value
	// in; nil means time.UTC. Time is clock-only and ignores it.
	Location *time.Location

	// Currency turns a Money field into one that knows its currency:
	// the ISO 4217 code the amount is stored in, always the server's
	// own (the record's on edit, the resource default on create). It
	// accepts that currency's decimals and is read with Parsed.Minor.
	// Empty keeps the cents path, ParseCents, unchanged for callers
	// written before currencies existed.
	Currency string
	// Negative allows an amount below zero. The parser reads signs
	// either way, so a field that refuses negatives says
	// money_negative for "(5)" instead of storing 5. It governs what
	// the person types: an unchanged edit-form seed keeps the record's
	// own amount, negative or not.
	Negative bool
	// Locale is the locale the text is read in when LocaleEcho is off:
	// a hand-written handler or an API client, which owns consistency
	// itself.
	Locale string
	// LocaleEcho reads the locale from the form instead. The text was
	// typed into a page rendered in some locale; parsing it in any
	// other can read 1.500 as fifteen hundred. The echo names that
	// locale and the displayed currency, and Parse checks both.
	LocaleEcho bool
	// Strict reads the text in exactly the locale's own format, with
	// today's errors, for a field that must take nothing else, such as
	// an import column. The default reads any text with one plausible
	// reading and refuses text with two (spec decision 22).
	Strict bool
	// Stored is the record's current amount on an edit form, re-read by
	// the handler before Parse; nil on create and for an empty field.
	// The unchanged-seed check compares the posted seed with this
	// record's fresh rendering, so the seed is never trusted as a value:
	// it can only keep what the record still holds.
	Stored *int64

	// Normalize rewrites a Text or Textarea submission into the form it is
	// stored in, before it is stored, echoed or checked against Required
	// (Text after its trim). It is a plain func so that form needs no
	// import of what supplies it: a rich-text field passes its rte.Field's
	// NormalizeFor(r, name), which reads the request for the editor's mark
	// (text typed without the editor is plain text, and keeps every
	// character) and is what makes a scriptless or hand-made POST store
	// what the editor would have. Required is checked against what
	// Normalize returns, so Required means "has words" only if Normalize
	// returns "" for a value with none: rte's does (empty lines, empty
	// headings, marks around nothing and lines of Unicode spaces or
	// invisible format characters all store as ""), and keeps a body
	// holding only an atom.
	// Other kinds ignore it.
	Normalize func(string) string
	// StoredNumber is a Number field's value as the form was drawn
	// with it; nil on create and for an empty field. Text that is
	// exactly its seed (SeedNumber's Value) keeps it unread, so an
	// unchanged ambiguous seed, German "1,234", saves as it was.
	StoredNumber *number.Decimal
}

// Parsed is Parse's result: the per-field values, the echo map for a
// validation re-render, and the errors. Zero allocations of ceremony —
// the 422/400 re-render convention (seed the raw input back, name each
// field's problem) falls out of Echo and Errors directly.
type Parsed struct {
	strings map[string]string
	cents   map[string]int64
	// dates holds both Date and DateTime results, keyed by field
	// name — a field is only ever one Kind, so the two accessors
	// (Date, DateTime) never collide reading the same map.
	dates map[string]time.Time
	times map[string][2]int // Time results: [hour, minute]
	echo  map[string]string
	errs  Errors

	// The currency-aware Money fields' state (moneyfield.go).
	minor         map[string]int64
	present       map[string]bool
	echoLocale    map[string]string
	reseed        map[string]bool
	moneyCurrency map[string]string
	args          map[string]map[string]any
	verifiedSeed  map[string]string
	numbers       map[string]number.Decimal // Number fields
}

// Parse reads and validates r's submitted fields in one pass — the
// same rules for hand-written handlers and generated actions alike:
//
//   - Text is trimmed; a Required Text that trims to "" gets
//     "<Humanized name> is required".
//   - Textarea keeps the raw submission; Required is checked against
//     the trimmed text but never alters the value.
//   - Text and Textarea with a Normalize store and echo its result, and
//     Required is checked against that.
//   - Money goes through ParseCents. Required is checked against the
//     RAW text — "" is required-blank, while "0" is a present, valid
//     zero — and a present-but-unparseable value reports the parse
//     error, never the required message.
//   - Money with a Currency follows spec §5 instead: the locale and
//     currency echoes, Required on the cleaned text, the unchanged-seed
//     check, the reading Strict selects, then the Negative policy on
//     that reading (a verified seed is the record's own amount). Its
//     errors are rastrillo.ui.money_* catalog keys, some with
//     arguments in ErrorArgs.
//   - Date, Time and DateTime each parse their exact wire format via
//     time.ParseInLocation (Date/DateTime honour Field.Location, nil
//     = UTC; Time is a bare clock reading with no location). Required
//     is checked against the RAW text, same as Money. A present but
//     unparseable value reports "rastrillo.ui.date_invalid" — a
//     catalog key, not English, resolved by the renderer via T — and
//     never the required message. An empty optional value parses to
//     the zero time.Time (or ok=false for Time), never an error.
//   - The Required message for Date, Time and DateTime is the catalog
//     key "rastrillo.ui.field_required", unlike Text/Textarea/Money's
//     humanized English above — a deliberate, scoped-to-these-three
//     behaviour change (see form/datetime.go).
//   - URL goes through NormaliseURL. Required is checked against the
//     trimmed text and reports "rastrillo.ui.field_required", like the
//     date kinds; a refused value reports its *Error's Key
//     ("rastrillo.ui.url_invalid" or "rastrillo.ui.url_credentials"),
//     also a catalog key for the renderer's T.
//
// Parse reads via r.PostFormValue (which parses the form on first
// use); callers that want a body-size cap or a 400 on a malformed
// body wrap r.Body and call r.ParseForm first, as view.ReadForm and
// the generated actions do. When the person's session ended while the
// body arrived, Errors has "signed out" under "", the whole form's key;
// when that could not be looked up, it has a request to try again.
func Parse(r *http.Request, fields ...Field) *Parsed {
	p := parsedOf(r)
	for _, f := range fields {
		raw := r.PostFormValue(f.Name)
		switch f.Kind {
		case Money:
			if f.Currency != "" {
				p.parseMoney(r, f)
				continue
			}
			p.echo[f.Name] = raw
			cents, err := ParseCents(raw)
			p.cents[f.Name] = cents
			if f.Required && raw == "" {
				p.errs[f.Name] = Humanize(f.Name) + " is required"
			} else if err != nil {
				p.errs[f.Name] = err.Error()
			}
		case Number:
			p.parseNumber(r, f)
		case Date:
			p.echo[f.Name] = raw
			if raw == "" {
				if f.Required {
					p.errs[f.Name] = fieldRequiredKey
				}
				continue
			}
			if t, err := time.ParseInLocation(dateLayout, raw, location(f)); err != nil {
				p.errs[f.Name] = dateInvalidKey
			} else {
				p.dates[f.Name] = t
			}
		case Time:
			p.echo[f.Name] = raw
			if raw == "" {
				if f.Required {
					p.errs[f.Name] = fieldRequiredKey
				}
				continue
			}
			if t, err := time.Parse(timeLayout, raw); err != nil {
				p.errs[f.Name] = dateInvalidKey
			} else {
				p.times[f.Name] = [2]int{t.Hour(), t.Minute()}
			}
		case DateTime:
			p.echo[f.Name] = raw
			if raw == "" {
				if f.Required {
					p.errs[f.Name] = fieldRequiredKey
				}
				continue
			}
			if t, err := time.ParseInLocation(dateTimeLayout, raw, location(f)); err != nil {
				p.errs[f.Name] = dateInvalidKey
			} else {
				p.dates[f.Name] = t
			}
		case URL:
			p.echo[f.Name] = raw
			if strings.TrimSpace(raw) == "" {
				if f.Required {
					p.errs[f.Name] = fieldRequiredKey
				}
				continue
			}
			v, err := NormaliseURL(raw)
			if err != nil {
				// Every refusal is an *Error today; the fallback keeps
				// a future one from reading as success.
				p.errs[f.Name] = urlInvalidKey
				if fe, ok := err.(*Error); ok {
					p.errs[f.Name] = fe.Key
				}
				continue
			}
			p.strings[f.Name] = v
		default:
			p.parseText(f, raw)
		}
	}
	return p
}

// Normalise once so Required, the echo after a refusal and a successful
// write all see the same value. Textareas preserve significant spaces.
func (parsed *Parsed) parseText(field Field, value string) {
	if field.Kind != Textarea {
		value = strings.TrimSpace(value)
	}
	if field.Normalize != nil {
		value = field.Normalize(value)
	}
	parsed.strings[field.Name] = value
	parsed.echo[field.Name] = value
	if !field.Required {
		return
	}
	if field.Kind == Textarea {
		value = strings.TrimSpace(value)
	}
	if value == "" {
		parsed.errs[field.Name] = Humanize(field.Name) + " is required"
	}
}

// formMemory is what net/http's own PostFormValue holds of a form's files.
const formMemory = 32 << 20

// parsedOf reads the body, and refuses the whole form when it did not
// arrive whole or the person's session was not found good again: with every
// value gone, a handler that goes by OK would otherwise write blanks.
func parsedOf(request *http.Request) *Parsed {
	parsed := newParsed()
	if err := formbody.Parse(request, formMemory); err != nil {
		_, parsed.errs[""] = formbody.Answer(err)
	}
	return parsed
}

// newParsed is a Parsed with every map made, so a field's result is
// written without a nil check.
func newParsed() *Parsed {
	return &Parsed{
		strings: map[string]string{},
		cents:   map[string]int64{},
		dates:   map[string]time.Time{},
		times:   map[string][2]int{},
		echo:    map[string]string{},
		errs:    Errors{},

		minor:         map[string]int64{},
		present:       map[string]bool{},
		echoLocale:    map[string]string{},
		reseed:        map[string]bool{},
		moneyCurrency: map[string]string{},
		args:          map[string]map[string]any{},
		verifiedSeed:  map[string]string{},
		numbers:       map[string]number.Decimal{},
	}
}

// OK reports whether every field validated.
func (p *Parsed) OK() bool { return len(p.errs) == 0 }

// Errors is the per-field problem map — empty (never nil) when OK.
func (p *Parsed) Errors() Errors { return p.errs }

// String returns a Text, Textarea or URL field's value (trimmed for
// Text, raw for Textarea, normalised for URL). Unknown names, and a URL
// that was refused, return "".
func (p *Parsed) String(name string) string { return p.strings[name] }

// Cents returns a Money field's parsed value — 0 for an empty
// optional field, and 0 alongside an error for an unparseable one
// (check OK before storing). Unknown names return 0.
func (p *Parsed) Cents(name string) int64 { return p.cents[name] }

// Echo is the map a validation re-render seeds the form with: what
// was typed, per field — trimmed for Text, raw for Textarea, Money
// and URL — so nobody retypes a whole form over one bad field.
func (p *Parsed) Echo() map[string]string { return p.echo }

// Humanize turns a Go-ish field name into the label its default
// messages use: split on underscores and interior capitals, lowercase
// the tail, capitalize the front. "MaxPerOrder" -> "Max per order";
// "ticket_types" -> "Ticket types"; "Title" -> "Title".
func Humanize(name string) string {
	var words []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == '_' {
			flush()
			continue
		}
		isUpper := c >= 'A' && c <= 'Z'
		prevUpper := i > 0 && name[i-1] >= 'A' && name[i-1] <= 'Z'
		if isUpper && i > 0 && !prevUpper {
			flush()
		}
		cur.WriteByte(c)
	}
	flush()
	if len(words) == 0 {
		return name
	}
	out := strings.ToLower(strings.Join(words, " "))
	return strings.ToUpper(out[:1]) + out[1:]
}
