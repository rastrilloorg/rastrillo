package mail

import (
	"bytes"
	"context"
	"log/slog"
	"mime"
	"net"
	netmail "net/mail"
	"strings"
	"testing"
	"time"
)

// htmlMessage is a message whose two parts each need encoding: an
// equals sign and an accented letter in the text, a line break inside
// the HTML.
var htmlMessage = Message{
	To: "who@example.com", Subject: "Your sign-in link",
	Text: "Open this link:\n\nhttps://app.example/v?t=x\n\nCafé = 15.",
	HTML: "<p>Café</p>\n",
}

// wantAlternative is htmlMessage on the wire from app@example.com, at
// date, split at boundary: the whole message, so a header out of order,
// a part out of order, a bare LF or a missing charset all fail.
func wantAlternative(date, boundary string) string {
	return "From: app@example.com\r\n" +
		"To: who@example.com\r\n" +
		"Subject: Your sign-in link\r\n" +
		"Date: " + date + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=\"" + boundary +
		"\"\r\n" +
		"\r\n" +
		"--" + boundary + "\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n" +
		"\r\n" +
		"Open this link:\r\n\r\nhttps://app.example/v?t=3Dx\r\n\r\n" +
		"Caf=C3=A9 =3D 15.\r\n" +
		"--" + boundary + "\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n" +
		"\r\n" +
		"<p>Caf=C3=A9</p>\r\n" +
		"\r\n" +
		"--" + boundary + "--\r\n"
}

// assertAlternative wants raw to be htmlMessage, reading the two values
// that differ on every send, the Date and the boundary, from raw itself.
func assertAlternative(t *testing.T, raw []byte) {
	t.Helper()
	parsed, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("not a message: %v\n%s", err, raw)
	}
	kind, params, err := mime.ParseMediaType(
		parsed.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/alternative" {
		t.Fatalf("Content-Type is %q, %v", kind, err)
	}
	boundary := params["boundary"]
	// Quoted-printable writes "=" only before two hex digits or a line
	// end, so a boundary holding "=_" cannot occur inside either part,
	// whatever the caller's words are.
	if !strings.Contains(boundary, "=_") {
		t.Errorf("boundary %q could occur in a quoted-printable part",
			boundary)
	}
	want := wantAlternative(parsed.Header.Get("Date"), boundary)
	if string(raw) != want {
		t.Errorf("message\n%q\nwant\n%q", raw, want)
	}
}

// dataOf is the message a client sent in a relay conversation: what
// came between DATA and the lone dot. None of htmlMessage's lines
// starts with a dot, so there is no dot-stuffing to undo.
func dataOf(t *testing.T, wire string) []byte {
	t.Helper()
	_, data, ok := strings.Cut(wire, "DATA\r\n")
	if !ok {
		t.Fatalf("the client never sent DATA:\n%s", wire)
	}
	data, _, ok = strings.Cut(data, "\r\n.\r\n")
	if !ok {
		t.Fatalf("the message never ended:\n%s", wire)
	}
	return []byte(data + "\r\n")
}

func TestSMTPSendsTextAndHTMLAsAlternatives(t *testing.T) {
	got, address := fakeRelay(t)
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	sender := SMTP(host, port, "app@example.com", "", "")
	if err := SendMessage(context.Background(), sender,
		htmlMessage); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	select {
	case wire := <-got:
		assertAlternative(t, dataOf(t, wire))
	case <-time.After(5 * time.Second):
		t.Fatal("the relay never saw the message")
	}
}

func TestSubmitSendsTextAndHTMLAsAlternatives(t *testing.T) {
	fake := newFakeControl(t)
	if err := SendMessage(context.Background(),
		fake.sender("app@example.com"), htmlMessage); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if fake.requests() != 1 {
		t.Fatalf("requests = %d, want 1", fake.requests())
	}
	raw := fake.raws[0]
	assertAlternative(t, raw)
	if _, err := platformHeaderBlock(raw); err != nil {
		t.Errorf("the platform refuses the header: %v", err)
	}
	if env := fake.received[0]; len(env.To) != 1 ||
		env.To[0] != "who@example.com" {
		t.Errorf("envelope = %+v", env)
	}
}

// A message with no HTML is the text-only message Send writes, byte for
// byte, so a caller can always build a Message without changing a mail.
func TestAMessageWithoutHTMLIsTheTextOnlyMessage(t *testing.T) {
	fake := newFakeControl(t)
	plain := htmlMessage
	plain.HTML = ""
	if err := SendMessage(context.Background(),
		fake.sender("app@example.com"), plain); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if err := fake.sender("app@example.com").Send(context.Background(),
		plain.To, plain.Subject, plain.Text); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if fake.requests() != 2 {
		t.Fatalf("requests = %d, want 2", fake.requests())
	}
	strip := func(raw []byte) string {
		header, body, _ := strings.Cut(string(raw), "\r\n\r\n")
		var kept []string
		for _, line := range strings.Split(header, "\r\n") {
			if !strings.HasPrefix(line, "Date: ") {
				kept = append(kept, line)
			}
		}
		return strings.Join(kept, "\r\n") + "\r\n\r\n" + body
	}
	if strip(fake.raws[0]) != strip(fake.raws[1]) {
		t.Errorf("SendMessage without HTML\n%q\nSend\n%q", fake.raws[0],
			fake.raws[1])
	}
}

// A Sender that knows only Send, a wrapper an app wrote before HTML
// mail, still delivers the message: as the text, which is the message.
func TestASendOnlySenderGetsTheText(t *testing.T) {
	var to, subject, body string
	sender := senderFunc(func(_ context.Context, gotTo, gotSubject,
		gotBody string) error {
		to, subject, body = gotTo, gotSubject, gotBody
		return nil
	})
	if err := SendMessage(context.Background(), sender,
		htmlMessage); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if to != htmlMessage.To || subject != htmlMessage.Subject ||
		body != htmlMessage.Text {
		t.Errorf("Send got (%q, %q, %q), want the text", to, subject, body)
	}
}

// Logged writes the text and never the HTML: the text is the message,
// and the HTML would put a second copy of a live link in the log.
func TestLoggedLogsOnlyTheText(t *testing.T) {
	listenOnLoopback(t)
	var logs bytes.Buffer
	sender := Logged(slog.New(slog.NewTextHandler(&logs, nil)))
	message := htmlMessage
	message.HTML = "<p>HTML-ONLY-MARKER</p>"
	if err := SendMessage(context.Background(), sender, message); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if !strings.Contains(logs.String(), "Caf") {
		t.Errorf("the log lost the text: %s", logs.String())
	}
	if strings.Contains(logs.String(), "HTML-ONLY-MARKER") {
		t.Errorf("the log holds the HTML: %s", logs.String())
	}
}

// The text is the message; HTML alone would leave a reader whose client
// shows text, and the log, with nothing.
func TestHTMLWithoutTextIsRefused(t *testing.T) {
	sender := senderFunc(func(context.Context, string, string,
		string) error {
		t.Error("a message with no text was sent")
		return nil
	})
	err := SendMessage(context.Background(), sender, Message{
		To: "who@example.com", Subject: "s", HTML: "<p>hi</p>",
	})
	if err == nil || !strings.Contains(err.Error(), "Text") {
		t.Fatalf("err = %v, want a refusal naming Text", err)
	}
}
