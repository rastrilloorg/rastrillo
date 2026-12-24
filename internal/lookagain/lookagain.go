// Package lookagain asks once more, when a request's body has arrived,
// whether the session it came with is still good. The client chooses how
// long its body takes, so a session that was good at the headers may have
// ended by the time an action writes.
//
// sessions watches the body of a signed-in request. Code that reads a body
// and does not import sessions, form for one, asks through this package.
package lookagain

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
)

// ErrEnded is what reading a body returns when the session has ended. Its
// text is what a signed-out person is shown by sessions.Require.
var ErrEnded = errors.New("signed out")

// ErrNotLooked is what it returns when nobody could say, as with a database
// that does not answer. The request is refused too, but the person is not
// told that they signed out.
var ErrNotLooked = errors.New("could not look the session up again")

// Answer is the status and the text for either error, and 0 for any other.
func Answer(err error) (status int, text string) {
	switch {
	case errors.Is(err, ErrEnded):
		return http.StatusForbidden, ErrEnded.Error()
	case errors.Is(err, ErrNotLooked):
		return http.StatusInternalServerError,
			"Something went wrong. Please try again."
	}
	return 0, ""
}

type bodyKey struct{}

// body is a request body whose end is not reported until look has said
// that the session is still good.
type body struct {
	io.ReadCloser
	// session names what look looks up, so that two middlewares which
	// found the same one look once.
	session any
	look    func() (bool, error)

	mutex sync.Mutex
	// looked is set when look was asked and nothing has been read since:
	// what arrived later may have taken long enough for the session to end.
	looked, ended, quiet bool
	// refusal is ErrEnded or ErrNotLooked once look has not said yes.
	refusal error
}

// Watch returns request with look asked at the end of its body. A request
// without a body is returned as it came: it waited for nothing.
func Watch(
	request *http.Request, session any, look func() (bool, error),
) *http.Request {
	if request.Body == nil || request.Body == http.NoBody {
		return request
	}
	if found := from(request); found != nil && found.session == session {
		return request
	}
	watched := &body{ReadCloser: request.Body, session: session, look: look}
	request = request.WithContext(
		context.WithValue(request.Context(), bodyKey{}, watched))
	request.Body = watched
	return request
}

func from(request *http.Request) *body {
	found, _ := request.Context().Value(bodyKey{}).(*body)
	return found
}

// Read hands over the last of the body only while the session is good.
// Dropping those bytes, rather than failing beside them, stops a reader
// that has all it needs before the end, as a JSON decoder does.
func (watched *body) Read(into []byte) (int, error) {
	count, err := watched.ReadCloser.Read(into)
	watched.mutex.Lock()
	defer watched.mutex.Unlock()
	if !watched.ended {
		watched.looked = false
	}
	if err != io.EOF {
		return count, err
	}
	watched.ended = true
	watched.ask()
	if watched.refusal != nil && !watched.quiet {
		return 0, watched.refusal
	}
	return count, err
}

// ask looks, unless an earlier look still holds or has refused already.
func (watched *body) ask() {
	if watched.looked || watched.refusal != nil {
		return
	}
	watched.looked = true
	good, err := watched.look()
	switch {
	case err != nil:
		watched.refusal = fmt.Errorf("%w: %w", ErrNotLooked, err)
	case !good:
		watched.refusal = ErrEnded
	}
}

// After is ErrEnded when the session ended while the body arrived, and
// ErrNotLooked when that could not be found out. Call it once the body is
// read: a reader that stops short of the end, as a multipart one may, has not
// made the body look.
func After(request *http.Request) error {
	watched := from(request)
	if watched == nil {
		return nil
	}
	refusal := Look(request)
	watched.mutex.Lock()
	defer watched.mutex.Unlock()
	if watched.quiet {
		return nil
	}
	return refusal
}

// Look is After for a handler that is Quiet and still has to tell a session
// that ended from one that nobody could look up.
func Look(request *http.Request) error {
	watched := from(request)
	if watched == nil {
		return nil
	}
	watched.mutex.Lock()
	defer watched.mutex.Unlock()
	watched.ask()
	return watched.refusal
}

// Refused is whether a look has already failed to find the session good.
func Refused(request *http.Request) bool {
	watched := from(request)
	if watched == nil {
		return false
	}
	watched.mutex.Lock()
	defer watched.mutex.Unlock()
	return watched.refusal != nil
}

// Quiet keeps Read and After from refusing though the session has ended,
// for a handler that needs no session, as sign-in does, or that asks who
// is signed in after it has read the body. Refused still tells.
func Quiet(request *http.Request) {
	if watched := from(request); watched != nil {
		watched.mutex.Lock()
		defer watched.mutex.Unlock()
		watched.quiet = true
	}
}
