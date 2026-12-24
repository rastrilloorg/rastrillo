package sessions

import (
	"context"
	"net/http"

	"amadan.net/rastrillo/rastrillo/internal/lookagain"
)

// ErrEnded is what reading a request's body returns when the session it
// came with ended while the body arrived. Answer it as a signed-out
// request, with 403.
var ErrEnded = lookagain.ErrEnded

// StillSignedIn is ErrEnded when the request's session ended while its
// body arrived. The end of the body checks it by itself, so
// request.ParseForm already returns ErrEnded. Call StillSignedIn after a
// reader that may stop before the end, a JSON decoder or
// ParseMultipartForm, and before you write. It costs nothing on a request
// without a body or a session.
func StillSignedIn(request *http.Request) error {
	return lookagain.After(request)
}

// WithSession returns a request whose context carries session for Current
// and UserID: the stash half of Middleware and Require, for middleware
// outside this package that resolves a session itself. Code downstream of
// any session-guarding middleware, generated scoped actions in particular,
// reads identity through Current alone, whichever plugin did the guarding.
// For a session a store resolved, use the store's own WithSession.
func WithSession(request *http.Request, session Session) *http.Request {
	return request.WithContext(
		context.WithValue(request.Context(), ctxKey{}, session))
}

// WithSession is the package's WithSession for a session that this store
// resolved from request: when the body has arrived, the store looks the
// session up again.
func (store *Sessions) WithSession(
	request *http.Request, session Session,
) *http.Request {
	return WithSession(store.watch(request), session)
}

// carry is WithSession for a gate, which trusts a session that is on the
// request already. The store may never have held that one, so it is not
// looked up here: whoever resolved it has the body watched.
func (store *Sessions) carry(
	request *http.Request, session Session,
) *http.Request {
	if _, trusted := Current(request); trusted {
		return WithSession(request, session)
	}
	return store.WithSession(request, session)
}

// cookieHeld is one store's session on a request, as lookagain names it.
type cookieHeld struct {
	store  *Sessions
	cookie string
}

func (store *Sessions) watch(request *http.Request) *http.Request {
	cookie, err := request.Cookie(store.CookieName())
	if err != nil {
		return request
	}
	return lookagain.Watch(request, cookieHeld{store, cookie.Value},
		func() bool { return store.stillGood(request) })
}

// stillGood is resolve once more, with some patience for a signed cookie
// that ran out while the body arrived. At the headers it would have been
// refreshed, which cannot be done once the body is read, and refusing it
// would lose what the person typed. One more lifetime bounds how long a
// slow body can use a session that was signed out everywhere.
func (store *Sessions) stillGood(request *http.Request) bool {
	_, ok, _ := store.resolve(request)
	if ok || store.cfg.Signed == nil {
		return ok
	}
	cookie, err := request.Cookie(store.CookieName())
	if err != nil {
		return false
	}
	claims, state := verifyCookie(store.keys, cookie.Value, store.now())
	return state == cookieExpired &&
		store.now().Unix() < claims.EXP+int64(SignedLifetime.Seconds())
}
