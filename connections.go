package rastrillo

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/connlimit"
	"amadan.net/rastrillo/rastrillo/internal/jsonerror"
)

const (
	// defaultMaxConnections leaves room beside the 1,000 streams a live
	// hub allows by default: 3,584 requests may be at work at once.
	defaultMaxConnections = 4096
	// silence is how long a client may send nothing of a body, or take
	// nothing of an answer. rastrillo/spec, RUN-10, allows a limit on
	// standing still and none on the whole.
	silence = 20 * time.Second
)

// limitConnections puts the limits on server and returns the listener to
// serve on.
func limitConnections(
	server *http.Server, listener net.Listener, opts Options,
	logger *slog.Logger,
) net.Listener {
	return connlimit.Install(server, listener, connlimit.Config{
		Most:           connectionLimit(opts, descriptors(), logger),
		Silence:        silence,
		AlwaysAnswered: isProbe(opts),
		Busy:           http.HandlerFunc(answerBusy),
	})
}

func checkMaxConnections(most int) error {
	if most < 0 || most == 1 {
		return fmt.Errorf("Options.MaxConnections is %d: set it to 2 or "+
			"more, or to 0 for the default", most)
	}
	return nil
}

// connectionLimit is Options.MaxConnections or its default, and never
// more than seven eighths of the descriptors this process may open: the
// database, files and calls to other services need some too, and a
// server that has none left cannot even refuse a visitor.
func connectionLimit(
	opts Options, descriptors uint64, logger *slog.Logger,
) int {
	streams := 0
	if opts.Live != nil {
		streams = opts.Live.MaxStreams()
	}
	most := opts.MaxConnections
	if most == 0 {
		most = max(defaultMaxConnections, 2*streams)
	}
	if room := max(2, descriptors/8*7); uint64(most) > room {
		if opts.MaxConnections != 0 {
			logger.Warn("rastrillo: Options.MaxConnections is more than "+
				"the open file limit allows; raise that limit",
				"asked", most, "connections", room)
		}
		most = int(room)
	}
	if streams >= most-most/8 {
		logger.Warn("rastrillo: live streams alone could keep the app "+
			"busy; raise Options.MaxConnections or the open file limit, "+
			"or lower live.Config.MaxStreams",
			"connections", most, "streams", streams)
	}
	return most
}

// isProbe picks the framework's own two answers that a platform polls.
// Refused, they would have it restart an app that is only busy.
func isProbe(opts Options) func(*http.Request) bool {
	base := ""
	if opts.BasePath.Enabled() {
		base = "/" + opts.BasePath.Slug
	}
	return func(request *http.Request) bool {
		if request.Method != http.MethodGet &&
			request.Method != http.MethodHead {
			return false
		}
		switch request.URL.Path {
		case "/healthz", "/api/version",
			base + "/healthz", base + "/api/version":
			return true
		}
		return false
	}
}

func answerBusy(response http.ResponseWriter, request *http.Request) {
	const status = http.StatusServiceUnavailable
	response.Header().Set("Retry-After", "2")
	if !jsonerror.Write(response, request, status, "") {
		http.Error(response,
			"This app is busy. Try again in a moment.", status)
	}
}
