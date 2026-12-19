package sessions_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// A page request's actor is the signed-in person with full access, so
// op.Check sees the same subject the scoped store filters by. A visitor
// who has not signed in must not come out as the zero Actor, the app
// itself, and neither may a factory's or a stamped actor that names
// nobody: each is trusted with resources that have no owner scope.
func TestPageActorMarksAVisitorWithNoSessionAnonymous(t *testing.T) {
	request := func() *http.Request {
		return httptest.NewRequest("GET", "/", nil)
	}
	signedIn := func() *http.Request {
		return sessions.WithSession(request(), sessions.Session{
			Subject: "42", Method: "password", AuthTime: time.Now(),
			At: time.Now()})
	}
	person := rastrillo.Actor{Subject: "42", Access: rastrillo.Write}
	anonymous := rastrillo.Actor{Anonymous: true}
	factory := rastrillo.Actor{Subject: "f", Access: rastrillo.Read}
	token := rastrillo.Actor{Subject: "7", Credential: "x",
		Access: rastrillo.Read}
	nobody := rastrillo.Actor{Access: rastrillo.Write}
	cases := []struct {
		name    string
		request *http.Request
		built   rastrillo.Actor
		want    rastrillo.Actor
	}{
		{"signed in", signedIn(), rastrillo.Actor{}, person},
		{"no session", request(), rastrillo.Actor{}, anonymous},
		{"a session with no subject", sessions.WithSession(request(),
			sessions.Session{}), rastrillo.Actor{}, anonymous},
		{"the factory's actor", signedIn(), factory, factory},
		{"a stamped actor", rastrillo.WithActor(signedIn(), token),
			factory, token},
		{"a factory actor naming nobody", request(), nobody, anonymous},
		{"a stamped actor naming nobody",
			rastrillo.WithActor(request(), nobody), rastrillo.Actor{},
			anonymous},
		{"a stamped zero actor", rastrillo.WithActor(signedIn(),
			rastrillo.Actor{}), rastrillo.Actor{}, person},
	}
	for _, each := range cases {
		got := sessions.PageActor(each.request, each.built)
		if got != each.want {
			t.Errorf("%s: PageActor = %#v, want %#v", each.name, got,
				each.want)
		}
	}
}
