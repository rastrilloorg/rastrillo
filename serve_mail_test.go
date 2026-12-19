package rastrillo

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/mail"
)

// loggedBody is what mail.Logged prints of a body right now.
func loggedBody(t *testing.T) string {
	t.Helper()
	var logs bytes.Buffer
	err := mail.Logged(slog.New(slog.NewTextHandler(&logs, nil))).Send(
		context.Background(), "ada@example.com", "Sign in", "LIVE-LINK")
	if err != nil {
		t.Fatal(err)
	}
	return logs.String()
}

// Serve tells mail where it listens: on a socket, which is how CARLOS
// serves, an unsent sign-in link is withheld. (Loopback showing it is
// mail's own test: other tests here have served on sockets already.)
func TestServeWithholdsLoggedMailOnASocket(t *testing.T) {
	stop := make(chan struct{})
	_, served := serveOptionsOnSocket(t,
		Options{Mux: http.NewServeMux(), Stop: stop})
	if logs := loggedBody(t); strings.Contains(logs, "LIVE-LINK") {
		t.Errorf("serving on a socket, Logged printed the link:\n%s", logs)
	}
	close(stop)
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
