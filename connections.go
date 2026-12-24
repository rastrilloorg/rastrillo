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

// silence is how long a client may send nothing of a body, or take
// nothing of an answer. rastrillo/spec, RUN-10, allows a limit on
// standing still and none on the whole.
const silence = 20 * time.Second

// limitConnections puts the limits on server and returns the listener to
// serve on.
func limitConnections(
	server *http.Server, listener net.Listener, opts Options,
	logger *slog.Logger,
) net.Listener {
	base := ""
	if opts.BasePath.Enabled() {
		base = "/" + opts.BasePath.Slug
	}
	return connlimit.Install(server, listener, connlimit.Config{
		Most: connlimit.Most(
			opts.MaxConnections, opts.Live.MaxStreams(), logger),
		Silence:        silence,
		AlwaysAnswered: connlimit.Probes(base),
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

func answerBusy(response http.ResponseWriter, request *http.Request) {
	const status = http.StatusServiceUnavailable
	response.Header().Set("Retry-After", "2")
	if !jsonerror.Write(response, request, status, "") {
		http.Error(response,
			"This app is busy. Try again in a moment.", status)
	}
}
