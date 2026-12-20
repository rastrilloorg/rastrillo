package mail

import (
	"context"
	"log/slog"
	"net"
	"os"
	"sync/atomic"
	"time"
)

// The lines Logged and FromEnv write, for the operator reading the log.
const (
	notSent = "rastrillo/mail: NOT SENT (no SMTP configured) — " +
		"logging instead"
	notConfigured = "rastrillo/mail: SMTP not configured — outbound " +
		"email will be logged, not sent, and its text shown only under " +
		"rastrillo dev on loopback"
	withheld = "(not shown: the app is not running under rastrillo dev " +
		"on loopback only, and the text may hold a sign-in link)"
)

// devEnv is the variable rastrillo dev sets to 1 in the app it runs,
// tmpl.DevEnv by another name: mail cannot import tmpl's weight.
const devEnv = "RASTRILLO_DEV"

// loopback is whether the process has listened on a loopback address,
// and elsewhere whether it has listened anywhere else: Logged prints a
// message whole only with the first and never the second, so a second
// server on loopback cannot open the log of one that faces a network.
var loopback, elsewhere atomic.Bool

// ListeningOn tells Logged where the app listens. Only a loopback TCP
// address under rastrillo dev, which is local development, lets it
// print a message's text: a sign-in link in a log is a sign-in for
// whoever reads the log, a log service or its vendor among them.
// Loopback alone is not enough, because a live app behind a proxy on
// the same server listens there too. rastrillo.Serve calls it once it
// has bound; an app that serves itself calls it the same way. Any
// other address withholds text for the rest of the process.
func ListeningOn(address net.Addr) {
	tcp, ok := address.(*net.TCPAddr)
	if ok && tcp.IP.IsLoopback() {
		loopback.Store(true)
	} else {
		elsewhere.Store(true)
	}
}

// shown is text when the process runs under rastrillo dev and has
// listened on loopback alone, else a placeholder with nothing in it to
// use.
func shown(text string) string {
	if text == "" || os.Getenv(devEnv) == "1" &&
		loopback.Load() && !elsewhere.Load() {
		return text
	}
	return withheld
}

// Logged returns a Sender that writes the message to the log instead of
// sending it — the dev/unconfigured fallback. Every line is labelled
// unmistakably and FromEnv warns when it falls back to this. The body,
// a live credential for the magic-link flow, is printed only under
// rastrillo dev on loopback (ListeningOn); anywhere else it is withheld.
// It answers Delivers false, so bulk mail can refuse to run against it
// rather than log a list.
func Logged(logger *slog.Logger) Sender {
	if logger == nil {
		logger = slog.Default()
	}
	return loggedSender{logger}
}

type loggedSender struct{ logger *slog.Logger }

func (sender loggedSender) Send(
	_ context.Context, to, subject, body string,
) error {
	sender.logger.Warn(notSent, "to", to, "subject", subject,
		"body", shown(body))
	return nil
}

func (sender loggedSender) SendList(_ context.Context, list ListMessage) error {
	// Validate anyway. A dev instance is where a bad List-Unsubscribe
	// gets written, and finding out only on the box that has a relay
	// is finding out from a mailbox provider.
	if _, err := message("logged@invalid", list, time.Now()); err != nil {
		return err
	}
	if list.HTML != "" {
		return errListHTMLUnconfigured
	}
	sender.logger.Warn(notSent, "to", list.To, "subject", list.Subject,
		"body", shown(list.Body), "list_id", list.ListID,
		"unsubscribe", shown(list.Unsubscribe),
		"message_id", list.MessageID)
	return nil
}

func (sender loggedSender) Delivers() bool { return false }
