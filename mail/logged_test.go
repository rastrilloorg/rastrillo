package mail

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"strings"
	"testing"

	"amadan.net/rastrillo/rastrillo/tmpl"
)

// listenOnLoopback has Logged print messages whole, as a server under
// rastrillo dev does, until the test ends.
func listenOnLoopback(t *testing.T) {
	t.Helper()
	t.Setenv(devEnv, "1")
	forgetListeners(t)
	ListeningOn(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080})
}

// forgetListeners starts the test as a process that has listened
// nowhere, and leaves it so.
func forgetListeners(t *testing.T) {
	t.Helper()
	forget := func() { loopback.Store(false); elsewhere.Store(false) }
	forget()
	t.Cleanup(forget)
}

// sendLink is a sign-in mail through FromEnv with no relay, which is
// what a scaffolded app sends with, and the log it left.
func sendLink(t *testing.T) string {
	t.Helper()
	t.Setenv("DEMO_SMTP_HOST", "")
	t.Setenv("DEMO_SMTP_FROM", "")
	t.Setenv("CARLOS_MAIL", "")
	var logs bytes.Buffer
	sender := FromEnv("DEMO", slog.New(slog.NewTextHandler(&logs, nil)))
	err := sender.Send(context.Background(), "victim@example.org",
		"Your sign-in link", "Open this link to sign in:\n\n"+
			"https://app.example/auth/verify?token=LIVE-CREDENTIAL")
	if err != nil {
		t.Fatal(err)
	}
	return logs.String()
}

// Anyone who can read the log of an app with no relay could otherwise
// ask for a link to someone's account and sign in with it.
func TestUnconfiguredMailLogsNoLiveLinkOffLoopback(t *testing.T) {
	for _, address := range []net.Addr{nil,
		&net.TCPAddr{Port: 8080},
		&net.TCPAddr{IP: net.ParseIP("192.0.2.7"), Port: 8080},
		&net.UnixAddr{Name: "/run/app.sock", Net: "unix"},
	} {
		forgetListeners(t)
		ListeningOn(address)
		logs := sendLink(t)
		if strings.Contains(logs, "LIVE-CREDENTIAL") ||
			!strings.Contains(logs, "not shown") {
			t.Errorf("listening on %v, the log holds:\n%s", address, logs)
		}
	}
}

// One process with a server on the network and one on loopback, in
// either order, logs no link: the second server cannot open the
// first one's log.
func TestALoopbackServerBesideAnotherLogsNoLiveLink(t *testing.T) {
	local := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
	public := &net.TCPAddr{Port: 443}
	for _, order := range [][]net.Addr{{local, public}, {public, local}} {
		forgetListeners(t)
		ListeningOn(order[0])
		ListeningOn(order[1])
		if logs := sendLink(t); strings.Contains(logs, "LIVE-CREDENTIAL") {
			t.Errorf("listening on %v then %v, the log holds the link",
				order[0], order[1])
		}
	}
}

// Under rastrillo dev on loopback alone, the link is in the log, which
// is the only way to sign in without a relay.
func TestUnconfiguredMailLogsTheLinkUnderDevOnLoopback(t *testing.T) {
	t.Setenv(devEnv, "1")
	for _, ip := range []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback} {
		forgetListeners(t)
		ListeningOn(&net.TCPAddr{IP: ip, Port: 8080})
		if logs := sendLink(t); !strings.Contains(logs, "LIVE-CREDENTIAL") {
			t.Errorf("listening on %v, the log lacks the link:\n%s", ip, logs)
		}
	}
}

// A live app on loopback behind its own proxy is not development:
// without rastrillo dev's marker, its log holds no link.
func TestLoopbackOutsideDevLogsNoLiveLink(t *testing.T) {
	for _, marker := range []string{"", "0", "true"} {
		t.Setenv(devEnv, marker)
		forgetListeners(t)
		ListeningOn(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080})
		if logs := sendLink(t); strings.Contains(logs, "LIVE-CREDENTIAL") {
			t.Errorf("with %s=%q on loopback, the log holds the link:\n%s",
				devEnv, marker, logs)
		}
	}
}

// mail reads the marker rastrillo dev sets for templates.
func TestMailReadsDevsMarker(t *testing.T) {
	if devEnv != tmpl.DevEnv {
		t.Errorf("mail reads %s, rastrillo dev sets %s", devEnv, tmpl.DevEnv)
	}
}

// FromEnv says once, at start, that mail is not configured.
func TestUnconfiguredMailWarnsOnceAtStart(t *testing.T) {
	t.Setenv("DEMO_SMTP_HOST", "")
	t.Setenv("DEMO_SMTP_FROM", "")
	t.Setenv("CARLOS_MAIL", "")
	var logs bytes.Buffer
	FromEnv("DEMO", slog.New(slog.NewTextHandler(&logs, nil)))
	if strings.Count(logs.String(), "SMTP not configured") != 1 {
		t.Fatalf("FromEnv with no relay logged:\n%s", logs.String())
	}
}
