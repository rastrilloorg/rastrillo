package connlimit

import (
	"log/slog"
	"net/http"
)

// defaultMost leaves room beside the 1,000 streams a live hub allows by
// default: 3,584 requests may be at work at once.
const defaultMost = 4096

// Most is how many connections an app may have open: asked, or with 0 a
// default that leaves room beside streams, the live streams its hub
// allows.
func Most(asked, streams int, logger *slog.Logger) int {
	return mostOf(asked, streams, descriptors(), logger)
}

// mostOf is never more than seven eighths of the descriptors: the
// database, files and calls to other services need some too, and a
// server that has none left cannot even refuse a visitor.
func mostOf(
	asked, streams int, descriptors uint64, logger *slog.Logger,
) int {
	most := asked
	if most == 0 {
		most = max(defaultMost, 2*streams)
	}
	if room := max(2, descriptors/8*7); uint64(most) > room {
		if asked != 0 {
			logger.Warn("rastrillo: Options.MaxConnections is more than "+
				"the open file limit allows; raise that limit",
				"asked", most, "connections", room)
		}
		most = int(room)
	}
	if streams >= mostWorking(most) {
		logger.Warn("rastrillo: live streams alone could keep the app "+
			"busy; raise Options.MaxConnections or the open file limit, "+
			"or lower live.Config.MaxStreams",
			"connections", most, "streams", streams)
	}
	return most
}

// mostWorking is how many requests may be at work on most connections:
// seven eighths, rounded down.
func mostWorking(most int) int { return max(1, most-1-(most-1)/8) }

// Probes picks the framework's own two answers that a platform polls, at
// the root and under base. Refused, they would have it restart an app
// that is only busy.
func Probes(base string) func(*http.Request) bool {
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
