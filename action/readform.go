package action

import (
	"amadan.net/rastrillo/rastrillo/form"
	"amadan.net/rastrillo/rastrillo/internal/formbody"
	"amadan.net/rastrillo/rastrillo/op"
)

// maxBodyBytes caps a form post at 1 MiB, so one request cannot make
// the server hold an unbounded body in memory.
const maxBodyBytes = 1 << 20

// BadRequest refuses a request whose body could not be read. Refused
// answers it with Message at Status and nothing else, because a broken
// body has no form worth showing back.
type BadRequest struct {
	Status  int
	Message string
}

// Error returns the message, which is also what the person is shown.
func (refusal BadRequest) Error() string { return refusal.Message }

// ReadBody caps the body at 1 MiB and parses it, as a urlencoded form or as
// multipart/form-data. An action calls it first, before any path or database
// work, so a broken body is a 400 whatever else is wrong with the request. It
// is a 403 when the person's session ended while the body arrived, and a 500
// when that could not be looked up. Calling it again returns the same answer.
// A body that middleware has parsed already keeps that parse, and its limits,
// but one that broke off is refused all the same.
func (visit *Visit) ReadBody() error {
	if visit.bodyRead {
		return visit.bodyErr
	}
	visit.bodyRead = true
	// The memory limit equals the cap, so no part can spill to a temporary
	// file that nothing would remove.
	err := formbody.Read(visit.response, visit.request, maxBodyBytes)
	if err != nil {
		status, text := formbody.Answer(err)
		visit.bodyErr = BadRequest{Status: status, Message: text}
	}
	return visit.bodyErr
}

// ReadForm reads the body, then the fields. A field that does not parse
// comes back as op.Invalid beside the parsed form, because showing the
// form again needs what the person typed (Echo) as well as the errors.
func (visit *Visit) ReadForm(fields ...form.Field) (*form.Parsed, error) {
	if err := visit.ReadBody(); err != nil {
		return nil, err
	}
	parsed := form.Parse(visit.request, fields...)
	if !parsed.OK() {
		return parsed, op.Invalid{Fields: parsed.Errors()}
	}
	return parsed, nil
}
