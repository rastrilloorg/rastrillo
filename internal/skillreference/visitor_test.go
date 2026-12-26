package skillreference_test

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"gorm.io/gorm"

	"amadan.net/rastrillo/rastrillo/action"
	"amadan.net/rastrillo/rastrillo/db"
	"amadan.net/rastrillo/rastrillo/form"
	"amadan.net/rastrillo/rastrillo/op"
	"amadan.net/rastrillo/rastrillo/scope"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// App stands in for a scaffolded app: what the page's own code needs.
type App struct {
	database *db.DB
	sessions *sessions.Sessions
}

// Task is a visitor's row, with the owner the page says to give it.
type Task struct {
	ID    int64
	Owner string
	Title string
}

// This function is the page's, letter for letter: a test below compares
// them. The actions after it follow the page's advice on using it.
func (app *App) visitor(visit *action.Visit) (string, error) {
	if session, ok := app.sessions.From(visit.Request()); ok {
		return session.Subject, nil
	}
	name := rand.Text()
	return name, app.sessions.SignIn(visit.Response(), visit.Request(),
		sessions.Session{Subject: name, Method: "visitor"})
}

func (app *App) title(visit *action.Visit) (string, error) {
	parsed, err := visit.ReadForm(form.Field{Name: "Title", Required: true})
	if err == nil && !parsed.OK() {
		err = op.Invalid{Fields: parsed.Errors()}
	}
	if err != nil {
		return "", err
	}
	return parsed.String("Title"), nil
}

func (app *App) addTask(visit *action.Visit) {
	title, err := app.title(visit)
	if visit.RefusedShowing(err, asForm{}) {
		return
	}
	name, err := app.visitor(visit)
	if visit.Refused(err) {
		return
	}
	visit.Refused(app.database.G.Create(
		&Task{Owner: name, Title: title}).Error)
}

func (app *App) renameTask(visit *action.Visit) {
	title, err := app.title(visit)
	if visit.RefusedShowing(err, asForm{}) {
		return
	}
	id, err := visit.PathID("id")
	if visit.Refused(err) {
		return
	}
	// Nobody without a session has a row to change, so this makes none.
	session, ok := app.sessions.From(visit.Request())
	if !ok {
		visit.Refused(op.NotFound{})
		return
	}
	visit.Refused(app.database.G.Transaction(func(tx *gorm.DB) error {
		changed := scope.OwnedBy(tx, "owner", session.Subject).Model(&Task{}).
			Where("id = ?", id).Update("title", title)
		if changed.Error == nil && changed.RowsAffected == 0 {
			return op.NotFound{}
		}
		return changed.Error
	}))
}

func (app *App) tasks(visit *action.Visit) {
	session, ok := app.sessions.From(visit.Request())
	if !ok {
		return
	}
	var titles []string
	err := scope.OwnedBy(app.database.G, "owner", session.Subject).
		Model(&Task{}).Pluck("title", &titles).Error
	if !visit.Refused(err) {
		_, _ = visit.Response().Write([]byte(strings.Join(titles, ",")))
	}
}

// posts sends a form with this title, as the visitor with this cookie.
func posts(
	handler http.Handler, path, title, cookie string,
) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path,
		strings.NewReader("Title="+title))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", appOrigin)
	request.Header.Set("Cookie", cookie)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func cookieOf(answer *httptest.ResponseRecorder) string {
	cookie, _, _ := strings.Cut(answer.Header().Get("Set-Cookie"), ";")
	return cookie
}

func TestTheReferencePagesGoIsTheCodeThatRunsHere(t *testing.T) {
	t.Parallel()
	here, err := os.ReadFile("visitor_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(here), fenced(t, "go")) {
		t.Errorf("the go block of %s is not visitor, above", referencePath)
	}
}

func TestEachVisitorHasRowsOfTheirOwn(t *testing.T) {
	t.Parallel()
	app := serving(t, appOrigin)
	ada, bob := cookieOf(posts(app, "/tasks", "ada", "")),
		cookieOf(posts(app, "/tasks", "bob", ""))
	again := posts(app, "/tasks", "ada2", ada)
	if ada == "" || bob == "" || cookieOf(again) != "" {
		t.Fatalf("cookies %q, %q, then %q: want one for each visitor",
			ada, bob, cookieOf(again))
	}
	if code := posts(app, "/tasks/1", "taken", bob).Code; code !=
		http.StatusNotFound {
		t.Errorf("changing another visitor's row = %d, want 404", code)
	}
	if code := posts(app, "/tasks/2", "bobby", bob).Code; code !=
		http.StatusOK {
		t.Errorf("changing one's own row = %d, want 200", code)
	}
	for cookie, want := range map[string]string{
		ada: "ada,ada2", bob: "bobby", "": ""} {
		got := send(app, http.MethodGet, "/tasks", "Cookie", cookie).
			Body.String()
		if got != want {
			t.Errorf("a visitor sees %q, want %q", got, want)
		}
	}
}

func TestARefusedFirstPostLeavesNothing(t *testing.T) {
	t.Parallel()
	app := newApp(t, appOrigin)
	handler := app.serving(t, appOrigin)
	for path, want := range map[string]int{
		"/tasks": http.StatusUnprocessableEntity,
		// With no title either: the page has a form checked first.
		"/tasks/1": http.StatusUnprocessableEntity,
	} {
		answer := posts(handler, path, "", "")
		if answer.Code != want || cookieOf(answer) != "" {
			t.Errorf("an empty post to %s = %d with the cookie %q, want %d",
				path, answer.Code, cookieOf(answer), want)
		}
	}
	if got := posts(handler, "/tasks/1", "x", "").Code; got !=
		http.StatusNotFound {
		t.Errorf("a stranger's change = %d, want 404", got)
	}
	for _, table := range []string{"sessions", "tasks"} {
		var count int64
		err := app.database.G.Table(table).Count(&count).Error
		if err != nil || count != 0 {
			t.Errorf("%s has %d rows, %v: want none", table, count, err)
		}
	}
}
