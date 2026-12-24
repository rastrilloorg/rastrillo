package notestest

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// endedBody is a form whose person is signed out just before its last
// bytes arrive.
type endedBody struct {
	io.Reader
	signOut func()
}

func (body endedBody) Read(into []byte) (int, error) {
	count, err := body.Reader.Read(into)
	if err == io.EOF {
		body.signOut()
	}
	return count, err
}

// A generated create went by the session found before the form arrived,
// and stored a bookmark for someone who had signed out meanwhile.
func TestABookmarkIsNotStoredForAnEndedSession(t *testing.T) {
	app, db := fixture{}.New(t)
	ana := fixture{}.SignIn(t, app, db, "ana")
	request := httptest.NewRequest(http.MethodPost, parityBase+"/bookmarks",
		endedBody{strings.NewReader("Title=late"), func() {
			if _, err := db.Exec(`DELETE FROM sessions`); err != nil {
				t.Error(err)
			}
		}})
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", parityBase)
	for _, cookie := range ana.Jar.Cookies(request.URL) {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	app.ServeHTTP(response, request)
	var stored int
	err := db.QueryRow(`SELECT COUNT(*) FROM bookmarks`).Scan(&stored)
	if err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusForbidden || stored != 0 {
		t.Errorf("answered %d and %d bookmarks are stored, want 403 and none",
			response.Code, stored)
	}
}
