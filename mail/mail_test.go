package mail

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func TestMessageShape(t *testing.T) {
	msg, err := message("app@example.com", ListMessage{
		To:      "who@example.com",
		Subject: "Hello",
		Body:    "line one\nline two",
	}, time.Date(2026, 9, 5, 11, 30, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("message: %v", err)
	}
	s := string(msg)
	for _, want := range []string{
		"From: app@example.com\r\n",
		"To: who@example.com\r\n",
		"Subject: Hello\r\n",
		"Date: Sat, 05 Sep 2026 11:30:00 +0000\r\n",
		"Content-Type: text/plain; charset=utf-8\r\n",
		"\r\n\r\nline one\nline two",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("message missing %q in:\n%s", want, s)
		}
	}
	// A transactional message must not grow list headers by accident:
	// List-Unsubscribe on a magic link tells a provider the credential
	// is bulk mail.
	for _, unwanted := range []string{"List-", "Message-Id", "Reply-To"} {
		if strings.Contains(s, unwanted) {
			t.Errorf("plain message carries %q:\n%s", unwanted, s)
		}
	}
}

func TestMessageListHeaders(t *testing.T) {
	msg, err := message("app@example.com", ListMessage{
		To:          "who@example.com",
		Subject:     "Issue 4",
		Body:        "hello",
		ListID:      "announce.example.com",
		Unsubscribe: "https://example.com/u/abc",
		MessageID:   "issue-4@example.com",
		ReplyTo:     "editor@example.com",
	}, time.Now())
	if err != nil {
		t.Fatalf("message: %v", err)
	}
	s := string(msg)
	for _, want := range []string{
		"List-Id: <announce.example.com>\r\n",
		"List-Unsubscribe: <https://example.com/u/abc>\r\n",
		"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n",
		"Message-Id: <issue-4@example.com>\r\n",
		"Reply-To: editor@example.com\r\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("message missing %q in:\n%s", want, s)
		}
	}
	// Every header belongs above the blank line that starts the body.
	head, _, ok := strings.Cut(s, "\r\n\r\n")
	if !ok {
		t.Fatalf("message has no header/body separator:\n%s", s)
	}
	if !strings.Contains(head, "List-Unsubscribe-Post") {
		t.Errorf("list headers landed in the body:\n%s", s)
	}
}

func TestUnsubscribeAndPostAreInseparable(t *testing.T) {
	// One without the other is the misconfiguration the closed set
	// exists to prevent, so there must be no way to ask for it.
	msg, err := message("app@x.com", ListMessage{
		To: "b@x.com", Subject: "s", Body: "b",
		Unsubscribe: "https://x.com/u",
	}, time.Now())
	if err != nil {
		t.Fatalf("message: %v", err)
	}
	s := string(msg)
	if strings.Count(s, "List-Unsubscribe:") != 1 || strings.Count(s, "List-Unsubscribe-Post:") != 1 {
		t.Fatalf("want exactly one of each unsubscribe header:\n%s", s)
	}
}

func TestMessageNormalisesBracketedIDs(t *testing.T) {
	msg, err := message("app@x.com", ListMessage{
		To: "b@x.com", Subject: "s", Body: "b",
		MessageID: "<id@x.com>",
		ListID:    "<news.x.com>",
	}, time.Now())
	if err != nil {
		t.Fatalf("message: %v", err)
	}
	s := string(msg)
	if !strings.Contains(s, "Message-Id: <id@x.com>\r\n") || strings.Contains(s, "<<") {
		t.Errorf("message id not normalised to one pair of brackets:\n%s", s)
	}
	if !strings.Contains(s, "List-Id: <news.x.com>\r\n") {
		t.Errorf("list id not normalised to one pair of brackets:\n%s", s)
	}
}

func TestMessageRefusesBadListValues(t *testing.T) {
	base := ListMessage{To: "b@x.com", Subject: "s", Body: "b"}
	cases := []struct {
		name string
		m    func(ListMessage) ListMessage
		want string
	}{
		{"http unsubscribe", func(m ListMessage) ListMessage {
			m.Unsubscribe = "http://x.com/u"
			return m
		}, "https"},
		{"mailto unsubscribe", func(m ListMessage) ListMessage {
			m.Unsubscribe = "mailto:leave@x.com"
			return m
		}, "https"},
		{"bare-word list id", func(m ListMessage) ListMessage {
			m.ListID = "news"
			return m
		}, "domain-shaped"},
		{"list id with an address", func(m ListMessage) ListMessage {
			m.ListID = "news@x.com"
			return m
		}, "domain-shaped"},
		{"message id without a domain", func(m ListMessage) ListMessage {
			m.MessageID = "just-an-id"
			return m
		}, "id@domain"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := message("app@x.com", c.m(base), time.Now())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want one mentioning %q", err, c.want)
			}
		})
	}
}

func TestMessageRefusesHeaderInjection(t *testing.T) {
	base := ListMessage{To: "b@x", Subject: "s", Body: "body"}
	cases := []struct {
		name string
		from string
		m    func(ListMessage) ListMessage
	}{
		{"to", "a@x", func(m ListMessage) ListMessage {
			m.To = "b@x\r\nBcc: victim@x"
			return m
		}},
		{"subject", "a@x", func(m ListMessage) ListMessage {
			m.Subject = "s\nX-Forged: 1"
			return m
		}},
		{"from", "a@x\rX: 1", func(m ListMessage) ListMessage { return m }},
		{"reply-to", "a@x", func(m ListMessage) ListMessage {
			m.ReplyTo = "c@x\r\nBcc: victim@x"
			return m
		}},
		{"unsubscribe", "a@x", func(m ListMessage) ListMessage {
			m.Unsubscribe = "https://x.com/u\r\nBcc: victim@x"
			return m
		}},
		{"list id", "a@x", func(m ListMessage) ListMessage {
			m.ListID = "news.x.com\r\nBcc: victim@x"
			return m
		}},
		{"message id", "a@x", func(m ListMessage) ListMessage {
			m.MessageID = "id@x.com\r\nBcc: victim@x"
			return m
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := message(c.from, c.m(base), time.Now()); err == nil {
				t.Fatal("accepted a header line break")
			}
		})
	}
}

func TestSMTPSenderRefusesInjectionBeforeDialing(t *testing.T) {
	// An injection error must surface before any network attempt: the
	// host below is unroutable, so reaching the dial would hang or fail
	// with a network error instead of the injection error.
	s := SMTP("invalid.invalid", "1", "app@example.com", "", "")
	err := s.Send(context.Background(), "b@x\r\nBcc: v@x", "s", "body")
	if err == nil || !strings.Contains(err.Error(), "line break") {
		t.Fatalf("Send with injected recipient: %v, want the injection error", err)
	}
}

func TestLoggedSenderLabelsItself(t *testing.T) {
	listenOnLoopback(t)
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	if err := Logged(logger).Send(context.Background(), "who@example.com", "Sub", "Body"); err != nil {
		t.Fatalf("Logged Send: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "NOT SENT") {
		t.Fatalf("Logged output is not unmistakably labelled: %s", out)
	}
	if !strings.Contains(out, "who@example.com") || !strings.Contains(out, "Body") {
		t.Fatalf("Logged output dropped the message: %s", out)
	}
}

func TestLoggedSendListValidatesAnyway(t *testing.T) {
	// A dev instance is where a bad unsubscribe URL gets written;
	// finding out only on the box with a relay is finding out from a
	// mailbox provider.
	var buf bytes.Buffer
	s := Logged(slog.New(slog.NewTextHandler(&buf, nil)))
	err := SendList(context.Background(), s, ListMessage{
		To: "b@x.com", Subject: "s", Body: "b", Unsubscribe: "http://x.com/u",
	})
	if err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("Logged SendList with an http unsubscribe: %v, want the https error", err)
	}
}

func TestIsConfigured(t *testing.T) {
	if IsConfigured(Logged(slog.Default())) {
		t.Error("Logged reports itself configured; a bulk caller would log a whole list")
	}
	if !IsConfigured(SMTP("relay.example.com", "", "app@x.com", "", "")) {
		t.Error("SMTP reports itself unconfigured")
	}
	if !IsConfigured(senderFunc(nil)) {
		t.Error("an unknown Sender should be assumed to deliver")
	}
}

type senderFunc func(ctx context.Context, to, subject, body string) error

func (f senderFunc) Send(ctx context.Context, to, subject, body string) error {
	return f(ctx, to, subject, body)
}

func TestSendListRefusesAPlainSender(t *testing.T) {
	// Falling back to Send would deliver the message stripped of the
	// unsubscribe header the caller reached for SendList to get.
	err := SendList(context.Background(), senderFunc(func(context.Context, string, string, string) error {
		t.Error("SendList fell back to Send and dropped the list headers")
		return nil
	}), ListMessage{To: "b@x.com", Subject: "s", Body: "b", Unsubscribe: "https://x.com/u"})
	if err == nil || !strings.Contains(err.Error(), "ListSender") {
		t.Fatalf("err = %v, want a refusal naming ListSender", err)
	}
}

func TestSMTPSendListPutsTheHeadersOnTheWire(t *testing.T) {
	got, addr := fakeRelay(t)
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	s := SMTP(host, port, "app@example.com", "", "")
	if err := SendList(context.Background(), s, ListMessage{
		To: "who@example.com", Subject: "Issue 4", Body: "hello",
		ListID:      "announce.example.com",
		Unsubscribe: "https://example.com/u/abc",
		MessageID:   "issue-4@example.com",
	}); err != nil {
		t.Fatalf("SendList: %v", err)
	}
	wire := <-got
	for _, want := range []string{
		"MAIL FROM:<app@example.com>",
		"RCPT TO:<who@example.com>",
		"List-Unsubscribe: <https://example.com/u/abc>",
		"List-Unsubscribe-Post: List-Unsubscribe=One-Click",
		"List-Id: <announce.example.com>",
		"Message-Id: <issue-4@example.com>",
	} {
		if !strings.Contains(wire, want) {
			t.Errorf("the relay never saw %q in:\n%s", want, wire)
		}
	}
}

func TestSMTPSendHonoursContextCancellation(t *testing.T) {
	// A relay that accepts the connection and then says nothing is the
	// wedged relay this used to block on forever: net/smtp.SendMail
	// dials with no deadline and cannot be given a context.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { conn.Close() })
		}
	}()

	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- SMTP(host, port, "app@example.com", "", "").
			Send(ctx, "who@example.com", "s", "b")
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Send against a silent relay returned nil")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Send ignored the context deadline and blocked on a silent relay")
	}
}

// fakeRelay speaks just enough ESMTP for net/smtp to complete a
// delivery, and hands back everything the client said. It advertises
// neither STARTTLS nor AUTH, which is what a local relay on a trusted
// network looks like.
func fakeRelay(t *testing.T) (<-chan string, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var seen strings.Builder
		r := bufio.NewReader(conn)
		fmt.Fprint(conn, "220 fake ESMTP\r\n")
		inData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				break
			}
			seen.WriteString(line)
			if inData {
				if strings.TrimRight(line, "\r\n") == "." {
					inData = false
					fmt.Fprint(conn, "250 queued\r\n")
				}
				continue
			}
			cmd := strings.ToUpper(strings.TrimRight(line, "\r\n"))
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				fmt.Fprint(conn, "250-fake\r\n250 8BITMIME\r\n")
			case strings.HasPrefix(cmd, "HELO"):
				fmt.Fprint(conn, "250 fake\r\n")
			case strings.HasPrefix(cmd, "DATA"):
				inData = true
				fmt.Fprint(conn, "354 go ahead\r\n")
			case strings.HasPrefix(cmd, "QUIT"):
				fmt.Fprint(conn, "221 bye\r\n")
				got <- seen.String()
				return
			default:
				fmt.Fprint(conn, "250 ok\r\n")
			}
		}
		got <- seen.String()
	}()
	return got, ln.Addr().String()
}

// scriptedRelay is fakeRelay with a failure to order: it can hang up
// right after the end of DATA, answer it with 451, hang up on QUIT, or
// refuse RCPT with 550.
type scriptedRelay struct {
	dropAfterData, refuseData, dropOnQuit, refuseRcpt bool

	received  chan<- []byte
	holdReply <-chan struct{}
}

func (script scriptedRelay) start(t *testing.T) (host, port string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		lines := bufio.NewReader(conn)
		fmt.Fprint(conn, "220 fake ESMTP\r\n")
		var data strings.Builder
		inData := false
		for {
			line, err := lines.ReadString('\n')
			if err != nil {
				return
			}
			if inData {
				if strings.TrimRight(line, "\r\n") != "." {
					data.WriteString(strings.TrimPrefix(line, "."))
					continue
				}
				inData = false
				// Capture before replying so a lost reply can still be
				// distinguished from a failure to send the message.
				if script.received != nil {
					script.received <- []byte(data.String())
				}
				data.Reset()
				if script.holdReply != nil {
					<-script.holdReply
				}
				if script.dropAfterData {
					return
				}
				if script.refuseData {
					fmt.Fprint(conn, "451 try again later\r\n")
					continue
				}
				fmt.Fprint(conn, "250 queued\r\n")
				continue
			}
			cmd := strings.ToUpper(strings.TrimRight(line, "\r\n"))
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				fmt.Fprint(conn, "250-fake\r\n250 8BITMIME\r\n")
			case strings.HasPrefix(cmd, "RCPT") && script.refuseRcpt:
				fmt.Fprint(conn, "550 no such user\r\n")
			case strings.HasPrefix(cmd, "DATA"):
				inData = true
				fmt.Fprint(conn, "354 go ahead\r\n")
			case strings.HasPrefix(cmd, "QUIT"):
				if script.dropOnQuit {
					return
				}
				fmt.Fprint(conn, "221 bye\r\n")
				return
			default:
				fmt.Fprint(conn, "250 ok\r\n")
			}
		}
	}()
	host, port, err = net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return host, port
}

func sendVia(t *testing.T, script scriptedRelay) error {
	t.Helper()
	host, port := script.start(t)
	return SMTP(host, port, "app@example.com", "", "").Send(
		context.Background(), "who@example.com", "s", "b")
}

func TestSMTPDataCloseFailureMaybeSent(t *testing.T) {
	err := sendVia(t, scriptedRelay{dropAfterData: true})
	if !errors.Is(err, ErrMaybeSent) {
		t.Fatalf("err = %v, want ErrMaybeSent", err)
	}
}

// A 451 after the final dot is the relay saying it did not take the
// message, so the send is retried rather than held as maybe sent.
func TestSMTPDataRefusal451NotMaybeSent(t *testing.T) {
	err := sendVia(t, scriptedRelay{refuseData: true})
	if err == nil || errors.Is(err, ErrMaybeSent) {
		t.Fatalf("err = %v, want a refusal that is not ErrMaybeSent", err)
	}
	var reply *textproto.Error
	if !errors.As(err, &reply) || reply.Code != 451 {
		t.Fatalf("err = %v, want the relay's 451", err)
	}
}

func TestSMTPQuitFailureIsSent(t *testing.T) {
	if err := sendVia(t, scriptedRelay{dropOnQuit: true}); err != nil {
		t.Fatalf("Send = %v, want nil: the relay had answered 250", err)
	}
}

func TestSMTPRcptRefusalNotMaybeSent(t *testing.T) {
	err := sendVia(t, scriptedRelay{refuseRcpt: true})
	if err == nil || errors.Is(err, ErrMaybeSent) {
		t.Fatalf("err = %v, want a refusal that is not ErrMaybeSent", err)
	}
}

// A relay that offers no STARTTLS takes the message in the clear, a
// sign-in link say, for anyone on the path to read, and anyone on the
// path can also strip the offer from a relay that makes it.
func TestSMTPRefusesTheClearToARelayElsewhere(t *testing.T) {
	seen, address := fakeRelay(t)
	sender := relayElsewhere(SMTP("relay.example.com", "587",
		"app@example.com", "", ""), address)
	err := sender.Send(context.Background(), "who@example.com",
		"Your sign-in link", "https://app.example.com/verify?token=secret")
	wire := <-seen
	if err == nil || strings.Contains(wire, "token=secret") {
		t.Fatalf("Send = %v; a relay elsewhere with no STARTTLS saw:\n%s",
			err, wire)
	}
}

// An operator whose relay shares a network they trust, a sidecar say,
// says so, and the message goes in the clear.
func TestSMTPSendsInTheClearWhenTheOperatorTrustsTheNetwork(t *testing.T) {
	t.Setenv("CARLOS_MAIL", "")
	t.Setenv("APP_SMTP_HOST", "relay.example.com")
	t.Setenv("APP_SMTP_FROM", "app@example.com")
	t.Setenv("APP_SMTP_PLAINTEXT", "1")
	seen, address := fakeRelay(t)
	sender := relayElsewhere(FromEnv("APP", nil), address)
	err := sender.Send(context.Background(), "who@example.com", "s", "b")
	if wire := <-seen; err != nil || !strings.Contains(wire, "DATA") {
		t.Fatalf("Send = %v with APP_SMTP_PLAINTEXT=1; the relay saw:\n%s",
			err, wire)
	}
}

// relayElsewhere is sender dialling the test's relay at address while
// it believes it is talking to its configured host.
func relayElsewhere(sender Sender, address string) *smtpSender {
	relay := sender.(*smtpSender)
	relay.dial = func(
		ctx context.Context, network, _ string,
	) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	return relay
}
