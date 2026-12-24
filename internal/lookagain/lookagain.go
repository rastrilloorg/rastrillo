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
	"io"
	"net/http"
	"sync"
)

// ErrEnded is what reading a body returns when the session has ended. Its
// text is what a signed-out person is shown by sessions.Require.
var ErrEnded = errors.New("signed out")

type bodyKey struct{}

// body is a request body whose end is not reported until look has said
// that the session is still good.
type body struct {
	io.ReadCloser
	// session names what look looks up, so that two middlewares which
	// found the same one look once.
	session any
	look    func() bool

	mutex sync.Mutex
	// looked is set once the whole body was read, and look was asked.
	looked, ended, quiet bool
}

// Watch returns request with look asked at the end of its body. A request
// without a body is returned as it came: it waited for nothing.
func Watch(
	request *http.Request, session any, look func() bool,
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
	if err != io.EOF {
		return count, err
	}
	watched.mutex.Lock()
	defer watched.mutex.Unlock()
	if !watched.looked {
		watched.looked = true
		watched.ended = watched.ended || !watched.look()
	}
	if watched.ended && !watched.quiet {
		return 0, ErrEnded
	}
	return count, err
}

// After is ErrEnded when the session ended while the body arrived. Call it
// once the body is read: a reader that stops short of the end, as a
// multipart one may, has not made the body look.
func After(request *http.Request) error {
	watched := from(request)
	if watched == nil {
		return nil
	}
	watched.mutex.Lock()
	defer watched.mutex.Unlock()
	if !watched.looked && !watched.ended {
		watched.ended = !watched.look()
	}
	if watched.ended && !watched.quiet {
		return ErrEnded
	}
	return nil
}

// Ended reports what was already learned, without looking.
func Ended(request *http.Request) bool {
	watched := from(request)
	if watched == nil {
		return false
	}
	watched.mutex.Lock()
	defer watched.mutex.Unlock()
	return watched.ended
}

// Quiet keeps Read and After from refusing though the session has ended,
// for a handler that needs no session, as sign-in does, or that asks who
// is signed in after it has read the body. Ended still tells.
func Quiet(request *http.Request) {
	if watched := from(request); watched != nil {
		watched.mutex.Lock()
		defer watched.mutex.Unlock()
		watched.quiet = true
	}
}
