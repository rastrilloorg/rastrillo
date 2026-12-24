package notestest

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
)

// newMember is a fresh app and a person signed up to it.
func newMember(t *testing.T) (member *client, writer *sql.DB) {
	t.Helper()
	handler, writer := fixture{}.New(t)
	member = &client{t: t, base: parityBase, origin: parityBase,
		c: fixture{}.SignIn(t, handler, writer, "member")}
	return member, writer
}

// fill gives the only person in the database count notes.
func fill(t *testing.T, writer *sql.DB, count int) {
	t.Helper()
	if _, err := writer.Exec(`WITH RECURSIVE numbers (number) AS (
			SELECT 1 UNION ALL SELECT number + 1 FROM numbers WHERE number < ?)
		INSERT INTO notes (user_id, title, body, created_at, updated_at)
		SELECT users.id, 'Note ' || number, 'Body',
			'2026-12-24 12:00:00+00:00', '2026-12-24 12:00:00+00:00'
		FROM users, numbers`, count); err != nil {
		t.Fatal(err)
	}
}

func countNotes(t *testing.T, writer *sql.DB) (count int) {
	t.Helper()
	err := writer.QueryRow("SELECT count(*) FROM notes").Scan(&count)
	if err != nil {
		t.Fatal(err)
	}
	return count
}

func TestANoteThatIsTooLongIsRefusedBesideItsField(t *testing.T) {
	member, writer := newMember(t)
	fill(t, writer, 1)
	const titleError = "Use 200 characters or fewer."
	const bodyError = "Use 20,000 characters or fewer."
	for name, test := range map[string]struct {
		title, body, field, want string
	}{
		"longest": {strings.Repeat("é", 200),
			strings.Repeat("é", 19_999) + "\r\n", "", ""},
		"title": {strings.Repeat("é", 201), "Body", "title", titleError},
		"body":  {"Title", strings.Repeat("é", 20_001), "body", bodyError},
	} {
		for _, path := range []string{"/notes", "/notes/1"} {
			t.Run(name+path, func(t *testing.T) {
				before := countNotes(t, writer)
				response := member.postForm(path, url.Values{
					"title": {test.title}, "body": {test.body}})
				defer response.Body.Close()
				page := body(t, response)
				if test.want == "" {
					if response.StatusCode != http.StatusSeeOther {
						t.Errorf("status %d, want 303", response.StatusCode)
					}
					return
				}
				if response.StatusCode != http.StatusUnprocessableEntity {
					t.Errorf("status %d, want 422", response.StatusCode)
				}
				message := fmt.Sprintf(`id="%s-error">%s<`,
					test.field, test.want)
				if !strings.Contains(page, message) {
					t.Errorf("the page has no %s", message)
				}
				if after := countNotes(t, writer); after != before {
					t.Errorf("%d notes, want %d", after, before)
				}
			})
		}
	}
}

// Two posts at once must not both take the last place.
func TestAPersonKeepsAtMostAThousandNotes(t *testing.T) {
	member, writer := newMember(t)
	fill(t, writer, 999)
	statuses := make([]int, 6)
	var posts sync.WaitGroup
	for index := range statuses {
		posts.Go(func() {
			response := member.postForm("/notes", url.Values{
				"title": {"One more"}})
			defer response.Body.Close()
			statuses[index] = response.StatusCode
		})
	}
	posts.Wait()
	slices.Sort(statuses)
	if want := []int{303, 422, 422, 422, 422, 422}; !slices.Equal(
		statuses, want) {
		t.Errorf("answers %v, want %v", statuses, want)
	}
	if count := countNotes(t, writer); count != 1000 {
		t.Errorf("%d notes, want 1000", count)
	}
	response := member.postForm("/notes", url.Values{
		"title": {"Too many"}, "body": {"Keep this text"}})
	defer response.Body.Close()
	page := body(t, response)
	if response.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("status %d, want 422", response.StatusCode)
	}
	for _, want := range []string{"Keep this text", `id="title-error">` +
		"You have 1,000 notes. Delete one to add another.<"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page has no %q", want)
		}
	}
}

// Reading a body here is an error, so the list shows only if it reads none.
func TestTheListDoesNotReadTheBodies(t *testing.T) {
	member, writer := newMember(t)
	fill(t, writer, 2)
	if _, err := writer.Exec("ALTER TABLE notes DROP COLUMN body; " +
		"ALTER TABLE notes ADD COLUMN body AS (json('not ' || id))",
	); err != nil {
		t.Fatal(err)
	}
	response, err := member.c.Get(parityBase + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	page := body(t, response)
	if response.StatusCode != http.StatusOK ||
		!strings.Contains(page, "Note 2") {
		t.Errorf("status %d, want 200 and both notes:\n%s",
			response.StatusCode, page)
	}
}
