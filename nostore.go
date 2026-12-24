package rastrillo

import (
	"bufio"
	"io"
	"net"
	"net/http"

	"amadan.net/rastrillo/rastrillo/internal/sessioncookie"
)

const cacheControl = "Cache-Control"

// hardened is app with what holds for every answer, the error page for a
// panic included, which is why recoverPanics is inside noStore.
func hardened(opts Options, app http.Handler) http.Handler {
	app = securityHeaders(opts.CSP, !opts.NoSpeculationRules, app)
	return noStore(recoverPanics(opts.ErrorPage, opts.Logger, app))
}

// noStore keeps the browser, and any proxy, from storing an answer that
// may be one person's: one to a request with a session cookie, or one that
// sets a cookie. Without a Cache-Control either may keep it, and show it to
// whoever uses the machine next. The app's own Cache-Control wins, so it is
// looked for as the answer goes out, when all of the app has run.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(
		response http.ResponseWriter, request *http.Request,
	) {
		keeper := &storeKeeper{ResponseWriter: response,
			signedIn: sessioncookie.On(request)}
		next.ServeHTTP(keeper, request)
		keeper.commit() // net/http now answers for a silent handler.
	})
}

// storeKeeper is modelled on basepath's rewriter.
type storeKeeper struct {
	http.ResponseWriter
	signedIn  bool
	committed bool
}

// commit looks at the header once, as it goes out. A Cache-Control that is
// there with no value is the app's way to send none.
func (keeper *storeKeeper) commit() {
	if keeper.committed {
		return
	}
	keeper.committed = true
	header := keeper.Header()
	if _, chosen := header[cacheControl]; chosen {
		return
	}
	if keeper.signedIn || len(header["Set-Cookie"]) > 0 {
		header.Set(cacheControl, "no-store")
	}
}

func (keeper *storeKeeper) WriteHeader(status int) {
	// An informational answer goes out before the real one, whose header
	// is not decided yet.
	if status < 100 || status >= 200 ||
		status == http.StatusSwitchingProtocols {
		keeper.commit()
	}
	keeper.ResponseWriter.WriteHeader(status)
}

func (keeper *storeKeeper) Write(bytes []byte) (int, error) {
	keeper.commit()
	return keeper.ResponseWriter.Write(bytes)
}

// ReadFrom leaves a file to the writer underneath, which can have the
// kernel send it.
func (keeper *storeKeeper) ReadFrom(from io.Reader) (int64, error) {
	keeper.commit()
	return io.Copy(keeper.ResponseWriter, from)
}

// Unwrap lets http.ResponseController reach the writer underneath.
func (keeper *storeKeeper) Unwrap() http.ResponseWriter {
	return keeper.ResponseWriter
}

func (keeper *storeKeeper) Flush() { _ = keeper.FlushError() }

func (keeper *storeKeeper) FlushError() error {
	keeper.commit()
	return http.NewResponseController(keeper.ResponseWriter).Flush()
}

func (keeper *storeKeeper) Hijack() (
	net.Conn, *bufio.ReadWriter, error,
) {
	return http.NewResponseController(keeper.ResponseWriter).Hijack()
}
