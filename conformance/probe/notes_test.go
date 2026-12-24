package main

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// encodings sends the same fields in each of the two ways.
var encodings = map[string]func(url.Values) (body, contentType string){
	"urlencoded": func(fields url.Values) (string, string) {
		return fields.Encode(), urlencoded
	},
	"multipart": func(fields url.Values) (string, string) {
		var body bytes.Buffer
		parts := multipart.NewWriter(&body)
		for name, values := range fields {
			for _, value := range values {
				parts.WriteField(name, value)
			}
		}
		parts.Close()
		return body.String(), parts.FormDataContentType()
	},
}

func note(title, body string) url.Values {
	return url.Values{"title": {title}, "body": {body}}
}

func TestANoteIsMadeReadChangedAndDeleted(t *testing.T) {
	for name, encode := range encodings {
		t.Run(name, func(t *testing.T) {
			ann := start(t).signedIn("ann")
			body, contentType := encode(note("  Milk ", " two\r\npints "))
			ann.send(http.MethodPost, "/notes", body,
				"Content-Type", contentType).
				wants(http.StatusSeeOther).wantsHeader("Location", "/notes/1")
			wantNote(t, ann, "Milk", " two\npints ")
			body, contentType = encode(note("Tea & <b>", "é"))
			ann.send(http.MethodPost, "/notes/1", body,
				"Content-Type", contentType).
				wants(http.StatusSeeOther).wantsHeader("Location", "/notes/1")
			wantNote(t, ann, "Tea & <b>", "é")
			ann.post("/notes/1/delete", nil).
				wants(http.StatusSeeOther).wantsHeader("Location", "/notes")
			ann.get("/notes/1").wants(http.StatusNotFound)
		})
	}
}

// wantNote checks note 1 on its own page and in the list.
func wantNote(t *testing.T, reader *browser, title, body string) {
	t.Helper()
	page := reader.get("/notes/1").wants(http.StatusOK)
	if page.field("title") != title || page.field("body") != body {
		t.Errorf("the note is %q and %q, want %q and %q",
			page.field("title"), page.field("body"), title, body)
	}
	list := reader.get("/notes").wants(http.StatusOK)
	if got := list.texts("data-title"); !slices.Equal(got, []string{title}) {
		t.Errorf("the list has the titles %q, want %q", got, title)
	}
	if got := list.texts("data-body"); !slices.Equal(got, []string{body}) {
		t.Errorf("the list has the bodies %q, want %q", got, body)
	}
}

func TestABlankTitleShowsTheFormAgain(t *testing.T) {
	probe := start(t)
	ann := probe.signedIn("ann")
	ann.post("/notes", note("Milk", "")).wants(http.StatusSeeOther)
	for _, address := range []string{"/notes", "/notes/1"} {
		page := ann.post(address, note("  ", "<kept>\n")).
			wants(http.StatusUnprocessableEntity)
		if got := page.field("body"); got != "<kept>\n" {
			t.Errorf("%s: the body came back as %q", address, got)
		}
		faults := page.elements("data-error")
		if len(faults) != 1 {
			t.Fatalf("%s: %d errors, want 1", address, len(faults))
		}
		if name, _ := attributeOf(faults[0], "data-error"); name != "title" {
			t.Errorf("%s: the error is for %q", address, name)
		}
		message := textOf(faults[0])
		if shown := strings.Count(page.body, message); shown != 1 {
			t.Errorf("%s: %q is there %d times", address, message, shown)
		}
	}
	if got := probe.count("SELECT count(*) FROM notes " +
		"WHERE title = 'Milk' AND body = ''"); got != 1 {
		t.Error("a refused form changed the note")
	}
}

// FORM-4: a browser drops one line break after <textarea>.
func TestABodyKeepsTheLineBreaksItStartsWith(t *testing.T) {
	probe := start(t)
	ann := probe.signedIn("ann")
	ann.post("/notes", note("Milk", "\r\n\r\ntwo")).wants(http.StatusSeeOther)
	if probe.count("SELECT count(*) FROM notes WHERE body = ?",
		"\r\n\r\ntwo") != 1 {
		t.Error("the stored body is not what was sent")
	}
	if got := ann.get("/notes/1").field("body"); got != "\n\ntwo" {
		t.Errorf("the page holds %q, want both line breaks", got)
	}
}

func TestSomeoneElsesNoteLooksLikeNoNote(t *testing.T) {
	probe := start(t)
	probe.signedIn("ann").post("/notes", note("Milk", "")).
		wants(http.StatusSeeOther)
	bob := probe.signedIn("bob")
	for _, asked := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodGet, "/notes/%v", "", http.StatusNotFound},
		{http.MethodPost, "/notes/%v", "title=Mine", http.StatusNotFound},
		{http.MethodPost, "/notes/%v/delete", "", http.StatusNotFound},
		// The form is read before the row is looked up, so OWN-1 asks
		// only that a blank title says the same of both.
		{http.MethodPost, "/notes/%v", "title=",
			http.StatusUnprocessableEntity},
	} {
		theirs := bob.send(asked.method, fmt.Sprintf(asked.path, 1),
			asked.body).wants(asked.status)
		for _, id := range []any{99, "abc"} {
			none := bob.send(asked.method, fmt.Sprintf(asked.path, id),
				asked.body).wants(asked.status)
			if theirs.body != none.body {
				t.Errorf("%s %s: the page tells note 1 from %v",
					asked.method, asked.path, id)
			}
		}
	}
	if probe.count("SELECT count(*) FROM notes WHERE title = 'Milk'") != 1 {
		t.Error("ann's note changed")
	}
}

func TestAnIDThatNamesNoRowIsNotFound(t *testing.T) {
	ann := start(t).signedIn("ann")
	for _, id := range []string{
		"abc", "0", "-1", "1.5", "99999999999999999999",
		"9223372036854775807", "%2e%2e",
	} {
		ann.get("/notes/" + id).wants(http.StatusNotFound)
		ann.post("/notes/"+id, note("Milk", "")).wants(http.StatusNotFound)
		ann.post("/notes/"+id+"/delete", nil).wants(http.StatusNotFound)
	}
}

func TestAListHoldsOnlyTheViewersNotes(t *testing.T) {
	probe := start(t)
	subjects := []string{"ann", "ANN", "ann ", "a%", "_nn", `a'b"`, "🦀"}
	for _, subject := range subjects {
		probe.signedIn(subject).post("/notes", note("of "+subject, "")).
			wants(http.StatusSeeOther)
	}
	for _, subject := range subjects {
		got := probe.signedIn(subject).get("/notes").texts("data-title")
		want := []string{strings.TrimSpace("of " + subject)}
		if !slices.Equal(got, want) {
			t.Errorf("%q sees %q, want %q", subject, got, want)
		}
	}
}

func TestAFormCannotNameTheOwner(t *testing.T) {
	probe := start(t)
	ann := probe.signedIn("ann")
	fields := note("Milk", "")
	fields.Set("owner", "bob")
	fields.Set("Owner", "bob")
	fields.Set("id", "7")
	for _, address := range []string{"/notes", "/notes/1"} {
		ann.post(address, fields).wants(http.StatusSeeOther)
	}
	if probe.count("SELECT count(*) FROM notes "+
		"WHERE id = 1 AND owner = 'ann'") != 1 {
		t.Error("the form changed the note's id or owner")
	}
}

func TestABodyThatCannotBeReadChangesNothing(t *testing.T) {
	probe := start(t)
	ann := probe.signedIn("ann")
	ann.post("/notes", note("Kept", "")).wants(http.StatusSeeOther)
	for name, sent := range map[string]struct{ contentType, body string }{
		"longer than 1 MiB": {urlencoded,
			"title=Milk&body=" + strings.Repeat("a", 1<<20)},
		"half an escape": {urlencoded, "title=Milk&body=%2"},
		"no boundary":    {"multipart/form-data", "--x--\r\n"},
		"cut off": {"multipart/form-data; boundary=x", "--x\r\n" +
			"Content-Disposition: form-data; name=title\r\n\r\nMilk"},
	} {
		for _, path := range []string{
			"/notes", "/notes/1", "/notes/1/delete", "/signout",
		} {
			got := ann.send(http.MethodPost, path, sent.body,
				"Content-Type", sent.contentType).StatusCode
			if got != http.StatusBadRequest {
				t.Errorf("%s to %s: status %d, want 400", name, path, got)
			}
		}
	}
	if got := ann.get("/notes").wants(http.StatusOK).
		texts("data-title"); !slices.Equal(got, []string{"Kept"}) {
		t.Errorf("after the refused bodies the notes are %q", got)
	}
}

func TestANoteSaysWhenItWasMade(t *testing.T) {
	probe := start(t)
	probe.signedIn("ann").post("/notes", note("Milk", "")).
		wants(http.StatusSeeOther)
	// CAST, because the driver would turn a DATETIME column into a time.
	var made string
	err := probe.database.Writer().QueryRow(
		"SELECT CAST(created_at AS TEXT) FROM notes").Scan(&made)
	if err != nil {
		t.Fatal(err)
	}
	layout := regexp.MustCompile(
		`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d(\.\d{0,8}[1-9])?\+00:00$`)
	if !layout.MatchString(made) {
		t.Errorf("created_at is %q, which is not the DATA-6 layout", made)
	}
}
