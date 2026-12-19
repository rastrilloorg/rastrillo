package mail

import (
	"bytes"
	"context"
	"net"
	netmail "net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

// listTransport sends one list message from app@example.com through
// SendList and hands back the message as the relay or the platform
// received it.
type listTransport struct {
	name string
	send func(t *testing.T, list ListMessage) ([]byte, error)
}

// listTransports are the two senders SendList reaches the wire through.
var listTransports = []listTransport{
	{"smtp", func(t *testing.T, list ListMessage) ([]byte, error) {
		got, address := fakeRelay(t)
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			t.Fatal(err)
		}
		sender := SMTP(host, port, "app@example.com", "", "")
		if err := SendList(context.Background(), sender,
			list); err != nil {
			return nil, err
		}
		select {
		case wire := <-got:
			if count := strings.Count(wire, "\r\nDATA\r\n"); count != 1 {
				t.Fatalf("the client sent DATA %d times", count)
			}
			return undotted(dataOf(t, wire)), nil
		case <-time.After(5 * time.Second):
			t.Fatal("the relay never saw the message")
			return nil, nil
		}
	}},
	{"submit", func(t *testing.T, list ListMessage) ([]byte, error) {
		fake := newFakeControl(t)
		if err := SendList(context.Background(),
			fake.sender("app@example.com"), list); err != nil {
			return nil, err
		}
		if fake.requests() != 1 {
			t.Fatalf("requests = %d, want 1", fake.requests())
		}
		return fake.raws[0], nil
	}},
}

// undotted undoes SMTP's dot-stuffing (RFC 5321 4.5.2), so a line the
// message began with a dot reads as it was written.
func undotted(data []byte) []byte {
	lines := strings.Split(string(data), "\r\n")
	for index, line := range lines {
		lines[index] = strings.TrimPrefix(line, ".")
	}
	return []byte(strings.Join(lines, "\r\n"))
}

// leave is where htmlList's reader goes to leave the list.
const leave = "https://example.com/u/abc?x=1"

// htmlList is a newsletter whose two parts and Subject each need
// encoding: Unicode in each, a text line and an HTML line far over 76
// characters, and the leave link in both parts, where a reader sees it.
var htmlList = ListMessage{
	To:      "who@example.com",
	Subject: "Número 4: café, ñandú, 日本語 and news from every corner",
	Body: "Olá! Café ñandú 日本語 مرحبا 👋🏽\n\n" +
		strings.Repeat("A long line of text. ", 12) + "\n\n" +
		"Leave the list: " + leave + "\n",
	HTML: "<p>Olá! Café ñandú 日本語 مرحبا 👋🏽</p>\n<p>" +
		strings.Repeat("A long line of HTML. ", 12) + "</p>\n" +
		"<p><a href=\"" + leave + "\">Leave the list</a>: " + leave +
		"</p>\n",
	ListID:      "announce.example.com",
	Unsubscribe: leave,
	MessageID:   "issue-4@example.com",
	ReplyTo:     "Editor <editor@example.com>",
}

// List mail with HTML goes out on both transports as one message:
// multipart/alternative, text then HTML, each decoding to the words
// that went in, under exactly one of each list header, the same
// Message-Id on every send.
func TestListHTMLGoesOutAsOneMessageWithItsListHeaders(t *testing.T) {
	for _, via := range listTransports {
		first, err := via.send(t, htmlList)
		if err != nil {
			t.Fatalf("%s: %v", via.name, err)
		}
		assertListAlternative(t, via.name, first)
		again, err := via.send(t, htmlList)
		if err != nil {
			t.Fatalf("%s: %v", via.name, err)
		}
		if id := onlyHeader(t, again, "Message-Id"); id !=
			"<issue-4@example.com>" {
			t.Errorf("%s: a second send has Message-Id %q", via.name, id)
		}
	}
}

// assertListAlternative wants raw to be htmlList as one message.
func assertListAlternative(t *testing.T, name string, raw []byte) {
	t.Helper()
	parts := readAlternatives(t, raw)
	want := [][2]string{
		{"text/plain", htmlList.Body}, {"text/html", htmlList.HTML},
	}
	for index, part := range parts {
		if part != [2]string{want[index][0],
			string(crlf([]byte(want[index][1])))} {
			t.Errorf("%s: part %d is %s\n%q\nwant %s\n%q", name, index,
				part[0], part[1], want[index][0], want[index][1])
		}
		if !strings.Contains(part[1], leave) {
			t.Errorf("%s: %s does not show %s", name, part[0], leave)
		}
	}
	for header, value := range map[string]string{
		"List-Id":               "<announce.example.com>",
		"List-Unsubscribe":      "<" + leave + ">",
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
		"Message-Id":            "<issue-4@example.com>",
		"Reply-To":              `"Editor" <editor@example.com>`,
		"To":                    "who@example.com",
		"From":                  "app@example.com",
	} {
		if got := onlyHeader(t, raw, header); got != value {
			t.Errorf("%s: %s is %q, want %q", name, header, got, value)
		}
	}
	if subject := decodedSubject(t, raw); subject != htmlList.Subject {
		t.Errorf("%s: Subject decodes to %q", name, subject)
	}
	if _, err := platformHeaderBlock(raw); err != nil {
		t.Errorf("%s: the platform refuses the header: %v", name, err)
	}
}

// onlyHeader is the value of header in raw, failing unless raw holds
// exactly one.
func onlyHeader(t *testing.T, raw []byte, header string) string {
	t.Helper()
	parsed, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("not a message: %v", err)
	}
	values := parsed.Header[textproto.CanonicalMIMEHeaderKey(header)]
	if len(values) != 1 {
		t.Fatalf("%d %s headers, want 1:\n%s", len(values), header, raw)
	}
	return values[0]
}
