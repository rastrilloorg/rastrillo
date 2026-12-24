package passkey

import (
	"encoding/json"
	"errors"
	"net/http"

	"amadan.net/rastrillo/rastrillo/internal/lookagain"
	"amadan.net/rastrillo/rastrillo/sessions"
)

// current resolves the calling session: valid is enough, fresh is not
// required, since a stale session is exactly who step-up serves. The
// request it returns has its body watched, so that readJSON can refuse a
// session that ended while the body arrived.
func (handlers *Handlers) current(
	request *http.Request,
) (*http.Request, sessions.Session, bool) {
	if session, ok := sessions.Current(request); ok {
		return request, session, true
	}
	session, ok := handlers.cfg.Sessions.From(request)
	if ok {
		request = handlers.cfg.Sessions.WithSession(request, session)
	}
	return request, session, ok
}

// sessionless is request for a ceremony that signs someone in, which must
// go on though the browser's old session ends meanwhile.
func sessionless(request *http.Request) *http.Request {
	lookagain.Quiet(request)
	return request
}

// readJSON reads a ceremony's body into into. The decoder stops at the end
// of the value, which may be before the end of the body, so the session is
// asked about here whatever it read.
func readJSON(request *http.Request, into any) error {
	err := json.NewDecoder(
		http.MaxBytesReader(nil, request.Body, 1<<20)).Decode(into)
	if refusal := lookagain.After(request); refusal != nil {
		return refusal
	}
	if err != nil {
		return errors.New("unreadable request body")
	}
	return nil
}

// notGoodAgain answers err and reports true when it is the second look's
// refusal, which is no failed ceremony and none for Config.Refused.
func notGoodAgain(response http.ResponseWriter, err error) bool {
	status, text := lookagain.Answer(err)
	if status == 0 {
		return false
	}
	writeJSON(response, status, map[string]string{"error": text})
	return true
}
