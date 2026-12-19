package rastrillo

import (
	"errors"
	"mime"
	"net/http"
	"time"
)

// maxSwitchForm is far more than a scheme or locale and a return path
// need.
const maxSwitchForm = 4 << 10

// switchFormDeadline bounds the read of that form. Serve sets no
// ReadTimeout, a total deadline that would cut slow uploads elsewhere,
// so a handler bounds its own body read (see Options.ReadTimeout).
var switchFormDeadline = 10 * time.Second

// readSwitchForm parses the switchers' small urlencoded form and
// answers any other body itself. Serve mounts both switchers outside
// Options.Wrap, so an app's own body cap never reaches them, and a
// multipart body would spill its file parts to temporary files.
func readSwitchForm(
	response http.ResponseWriter, request *http.Request,
) bool {
	mediaType, _, _ := mime.ParseMediaType(
		request.Header.Get("Content-Type"))
	if mediaType != "application/x-www-form-urlencoded" {
		http.Error(response, "unsupported form encoding",
			http.StatusUnsupportedMediaType)
		return false
	}
	request.Body = http.MaxBytesReader(
		response, request.Body, maxSwitchForm)
	err := readFormBefore(response, request,
		time.Now().Add(switchFormDeadline))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		http.Error(response, "form too large",
			http.StatusRequestEntityTooLarge)
		return false
	case err != nil:
		// ParseForm's errors can quote the body, so none is shown.
		http.Error(response, "bad form", http.StatusBadRequest)
		return false
	}
	return true
}

// readFormBefore parses the form, giving up on the body at deadline. A
// whole form lifts the deadline so it cannot end the rest of the
// request; after a failure it stays, or the server's own drain of the
// unread body would wait on the stalled client instead. A writer that
// cannot take deadlines, such as a test recorder, reads as before.
func readFormBefore(
	response http.ResponseWriter, request *http.Request,
	deadline time.Time,
) error {
	controller := http.NewResponseController(response)
	controller.SetReadDeadline(deadline)
	if err := request.ParseForm(); err != nil {
		return err
	}
	controller.SetReadDeadline(time.Time{})
	return nil
}
