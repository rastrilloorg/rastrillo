package rastrillo

import (
	"log/slog"
	"net/http"
	"runtime/debug"

	"amadan.net/rastrillo/rastrillo/internal/jsonerror"
)

// recoverPanics turns a panicking handler into a logged 500, answered
// as view.Fail answers one: JSON for a client that asked for it, else
// the app's errorPage, else plain text. It is outside every wrapper but
// Options.BasePath's, because only a wrapper above a middleware can
// catch its panic. Headers the inner wrappers set are still there when
// the recovery writes, so a recovered response is a hardened one.
//
// http.ErrAbortHandler goes straight back up: it is net/http's own
// "abandon this response, quietly" signal, and answering it with a 500
// page would append a bogus body to a stream the handler deliberately
// abandoned.
//
// There is no ResponseWriter wrapper here, and so no "did we already
// write?" check. A panic AFTER the first byte leaves a broken response:
// the status and headers are gone, and the error page or JSON lands
// appended to whatever was written. The alternative, wrapping every
// response in a recording writer, costs every request to improve the
// rarest one. An app that streams should not panic mid-stream.
func recoverPanics(
	errorPage ErrorPageFunc, logger *slog.Logger, next http.Handler,
) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return http.HandlerFunc(func(
		response http.ResponseWriter, request *http.Request,
	) {
		ref := ""
		encoding := response.Header().Values("Content-Encoding")
		defer catch(func(value any) {
			// The app's error page crashed too. The answer must not need
			// it, or the client gets a closed connection.
			logPanic(logger, "panic in the error page", ref, value)
			plainAnswer(response, encoding)
		})
		defer catch(func(value any) {
			ref = NewRef()
			logPanic(logger, "panic", ref, value)
			answerPanic(errorPage, response, request, ref, encoding)
		})
		next.ServeHTTP(response, request)
	})
}

// catch hands a panic's value to answer. It is deferred itself, because
// recover works only in the deferred function.
func catch(answer func(value any)) {
	value := recover()
	if value == nil {
		return
	}
	if value == http.ErrAbortHandler {
		panic(value)
	}
	answer(value)
}

func logPanic(logger *slog.Logger, what, ref string, value any) {
	logger.Error(what, "ref", ref, "err", value,
		"stack", string(debug.Stack()))
}

func answerPanic(
	errorPage ErrorPageFunc, response http.ResponseWriter,
	request *http.Request, ref string, encoding []string,
) {
	const status = http.StatusInternalServerError
	switch {
	case jsonerror.Write(response, request, status, ref):
	case errorPage != nil:
		errorPage(response, request, status, ref)
	default:
		plainAnswer(response, encoding)
	}
}

// plainAnswer drops the headers that describe the body nobody sent, as
// http.FileServer does before its errors; http.Error drops only the
// length. Content-Encoding goes back to encoding, what it was before the
// handler ran: a wrapper around the app that set it still compresses this
// text, and one set by what crashed would make the text unreadable.
func plainAnswer(response http.ResponseWriter, encoding []string) {
	header := response.Header()
	for _, name := range []string{
		"Cache-Control", "Content-Encoding", "ETag", "Last-Modified",
	} {
		header.Del(name)
	}
	if len(encoding) > 0 {
		header["Content-Encoding"] = encoding
	}
	http.Error(response, "Something went wrong.",
		http.StatusInternalServerError)
}
