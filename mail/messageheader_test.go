package mail

import (
	"bytes"
	"context"
	"errors"
	"mime"
	"net"
	netmail "net/mail"
	"strings"
	"testing"
	"time"
)

// transport sends one HTML message from app@example.com and hands back
// the message as the relay or the platform received it.
type transport struct {
	name string
	send func(t *testing.T, message Message) ([]byte, error)
}

// transports are the two senders with an HTML path.
var transports = []transport{
	{"smtp", func(t *testing.T, message Message) ([]byte, error) {
		got, address := fakeRelay(t)
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			t.Fatal(err)
		}
		sender := SMTP(host, port, "app@example.com", "", "")
		if err := SendMessage(context.Background(), sender,
			message); err != nil {
			return nil, err
		}
		select {
		case wire := <-got:
			return dataOf(t, wire), nil
		case <-time.After(5 * time.Second):
			t.Fatal("the relay never saw the message")
			return nil, nil
		}
	}},
	{"submit", func(t *testing.T, message Message) ([]byte, error) {
		fake := newFakeControl(t)
		if err := SendMessage(context.Background(),
			fake.sender("app@example.com"), message); err != nil {
			return nil, err
		}
		return fake.raws[0], nil
	}},
}

// A translated Subject is RFC 2047 encoded on both transports, so the
// header block stays ASCII and a reader's client decodes the words.
func TestAnHTMLMessageEncodesANonASCIISubject(t *testing.T) {
	subject := "Olá: o seu link — 日本語"
	for _, via := range transports {
		message := htmlMessage
		message.Subject = subject
		raw, err := via.send(t, message)
		if err != nil {
			t.Fatalf("%s: %v", via.name, err)
		}
		header, _, _ := bytes.Cut(raw, []byte("\r\n\r\n"))
		if !ascii(string(header)) {
			t.Errorf("%s: the header is not ASCII:\n%s", via.name, header)
		}
		if got := decodedSubject(t, raw); got != subject {
			t.Errorf("%s: Subject decodes to %q", via.name, got)
		}
	}
}

// A Subject longer than a mail line may be is folded between encoded
// words, never cut, on both transports: no line over RFC 5322's 998.
func TestAnHTMLMessageFoldsALongSubject(t *testing.T) {
	subject := strings.Repeat("A long subject line, ", 60)
	for _, via := range transports {
		message := htmlMessage
		message.Subject = subject
		raw, err := via.send(t, message)
		if err != nil {
			t.Fatalf("%s: %v", via.name, err)
		}
		assertFoldedLines(t, raw)
		header, _, _ := bytes.Cut(raw, []byte("\r\n\r\n"))
		if folds := strings.Count(string(header), "\r\n "); folds < 10 {
			t.Errorf("%s: a %d-character Subject folded %d times",
				via.name, len(subject), folds)
		}
		if got := decodedSubject(t, raw); got != subject {
			t.Errorf("%s: Subject decodes to %q", via.name, got)
		}
	}
}

func decodedSubject(t *testing.T, raw []byte) string {
	t.Helper()
	parsed, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("not a message: %v", err)
	}
	var decoder mime.WordDecoder
	subject, err := decoder.DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil {
		t.Fatalf("Subject does not decode: %v", err)
	}
	return subject
}

// errDialled is the refusing dial of a relay that must never be called.
var errDialled = errors.New("dialled")

// A control character in From, To or Subject is refused on both
// transports before any connection is made: refused by the header
// check, not by a network error that would hide whether it ran.
func TestAnHTMLMessageRefusesHeaderControlsBeforeConnecting(t *testing.T) {
	cases := []struct {
		name, from string
		message    Message
	}{
		{"to line break", "app@example.com",
			Message{To: "b@x.com\r\nBcc: victim@x.com", Subject: "s"}},
		{"subject line break", "app@example.com",
			Message{To: "b@x.com", Subject: "s\nX-Forged: 1"}},
		{"subject NUL", "app@example.com",
			Message{To: "b@x.com", Subject: "s\x00"}},
		{"subject DEL", "app@example.com",
			Message{To: "b@x.com", Subject: "s\x7f"}},
		{"subject C1", "app@example.com",
			Message{To: "b@x.com", Subject: "s\u0085t"}},
		{"from line break", "app@example.com\r\nBcc: victim@x.com",
			Message{To: "b@x.com", Subject: "s"}},
		{"from NUL", "App\x00 <app@example.com>",
			Message{To: "b@x.com", Subject: "s"}},
	}
	for _, example := range cases {
		example.message.Text, example.message.HTML = "text", "<p>html</p>"
		dialled := false
		smtp := SMTP("relay.example.com", "587", example.from, "",
			"").(*smtpSender)
		smtp.dial = func(context.Context, string, string) (net.Conn, error) {
			dialled = true
			return nil, errDialled
		}
		fake := newFakeControl(t)
		for name, sender := range map[string]Sender{
			"smtp": smtp, "submit": fake.sender(example.from),
		} {
			err := SendMessage(context.Background(), sender, example.message)
			if err == nil || errors.Is(err, errDialled) ||
				!strings.Contains(err.Error(), "rastrillo/mail") {
				t.Errorf("%s, %s: err = %v, want the header refusal",
					example.name, name, err)
			}
		}
		if dialled || fake.requests() != 0 {
			t.Errorf("%s: dialled %v, %d submit requests; want neither",
				example.name, dialled, fake.requests())
		}
	}
}

// HTML mail goes the same way as Send: to a relay elsewhere with no
// STARTTLS, nothing of the message crosses the network.
func TestAnHTMLMessageRefusesTheClearToARelayElsewhere(t *testing.T) {
	seen, address := fakeRelay(t)
	sender := relayElsewhere(SMTP("relay.example.com", "587",
		"app@example.com", "", ""), address)
	message := htmlMessage
	message.Text = "https://app.example.com/verify?token=secret"
	message.HTML = `<a href="https://app.example.com/verify?token=secret">`
	err := SendMessage(context.Background(), sender, message)
	wire := <-seen
	if err == nil || strings.Contains(wire, "secret") ||
		strings.Contains(wire, "DATA") {
		t.Fatalf("SendMessage = %v; a relay elsewhere with no STARTTLS "+
			"saw:\n%s", err, wire)
	}
}

// A From with a display name is the bare address in the SMTP envelope
// and the whole name, encoded, in the From header that readers see.
func TestAnHTMLMessageSendsTheBareAddressInTheEnvelope(t *testing.T) {
	got, address := fakeRelay(t)
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	sender := SMTP(host, port, "Oficina Páginas <docs@app.example>", "", "")
	message := htmlMessage
	message.To = "<who@example.com>"
	if err := SendMessage(context.Background(), sender,
		message); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	wire := <-got
	for _, want := range []string{
		"MAIL FROM:<docs@app.example>", "RCPT TO:<who@example.com>",
	} {
		if !strings.Contains(wire, want) {
			t.Errorf("the relay never saw %q in:\n%s", want, wire)
		}
	}
	parsed, err := netmail.ReadMessage(bytes.NewReader(dataOf(t, wire)))
	if err != nil {
		t.Fatal(err)
	}
	from, err := parsed.Header.AddressList("From")
	if err != nil || len(from) != 1 || from[0].Name != "Oficina Páginas" ||
		from[0].Address != "docs@app.example" {
		t.Errorf("From decodes to %v, %v", from, err)
	}
}
