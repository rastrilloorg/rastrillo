package mail

import (
	"bytes"
	"context"
	"net"
	netmail "net/mail"
	"net/textproto"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type listTransport struct {
	name     string
	sendFrom func(*testing.T, string, ListMessage) ([]byte, error)
}

func (via listTransport) send(
	t *testing.T, list ListMessage,
) ([]byte, error) {
	t.Helper()
	return via.sendFrom(t, "app@example.com", list)
}

// The right To header over the wrong envelope still delivers to the
// wrong person, so check both at the receiving end.
var listTransports = []listTransport{
	{"smtp", func(
		t *testing.T, from string, list ListMessage,
	) ([]byte, error) {
		sender, received := listRelay(t, from)
		if err := SendList(context.Background(), sender, list); err != nil {
			return nil, err
		}
		return received(), nil
	}},
	{"submit", func(
		t *testing.T, from string, list ListMessage,
	) ([]byte, error) {
		fake := newFakeControl(t)
		if err := SendList(context.Background(),
			fake.sender(from), list); err != nil {
			return nil, err
		}
		if fake.requests() != 1 {
			t.Fatalf("requests = %d, want 1", fake.requests())
		}
		if envelope := fake.received[0]; envelope.From !=
			testFromOf(t, from) || len(envelope.To) != 1 ||
			envelope.To[0] != "who@example.com" {
			t.Fatalf("envelope = %+v", envelope)
		}
		return fake.raws[0], nil
	}},
}

// fakeRelay accepts just one connection. A second dial could sit in
// the listen queue unnoticed until the sender's timeout.
func listRelay(t *testing.T, from string) (*smtpSender, func() []byte) {
	t.Helper()
	got, address := fakeRelay(t)
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	sender := SMTP(host, port, from, "", "").(*smtpSender)
	var dials atomic.Int32
	sender.dial = func(
		ctx context.Context, network, address string,
	) (net.Conn, error) {
		if dials.Add(1) > 1 {
			return nil, errDialled
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	return sender, func() []byte {
		t.Helper()
		if count := dials.Load(); count != 1 {
			t.Fatalf("the sender dialled %d times, want one", count)
		}
		select {
		case wire := <-got:
			return listData(t, wire, testFromOf(t, from))
		case <-time.After(5 * time.Second):
			t.Fatal("the relay never saw the message")
			return nil
		}
	}
}

const leave = "https://example.com/u/abc?x=1"

// Long lines and Unicode force both parts through the encoder. The
// reader needs the leave link even if the client hides the list headers.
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

// A retry needs the same Message-Id even with a fresh MIME boundary.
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

// A literal DATA line belongs to the newsletter. A lone dot must
// survive SMTP's end-of-message convention too.
func TestListHTMLKeepsSMTPCommandsInTheBody(t *testing.T) {
	list := htmlList
	list.Body = "report\nDATA\n.\n..more\n"
	list.HTML = "<pre>\n" + list.Body + "</pre>"
	for _, via := range listTransports {
		raw, err := via.send(t, list)
		if err != nil {
			t.Fatalf("%s: %v", via.name, err)
		}
		parts := readAlternatives(t, raw)
		for index, want := range []string{list.Body, list.HTML} {
			if parts[index][1] != string(crlf([]byte(want))) {
				t.Errorf("%s part %d read as %q", via.name, index,
					parts[index][1])
			}
		}
	}
}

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
		"MIME-Version":          "1.0",
	} {
		if got := onlyHeader(t, raw, header); got != value {
			t.Errorf("%s: %s is %q, want %q", name, header, got, value)
		}
	}
	if subject := decodedSubject(t, raw); subject != htmlList.Subject {
		t.Errorf("%s: Subject decodes to %q", name, subject)
	}
	assertEncodedField(t, raw, "Subject")
	assertFoldedLines(t, raw)
}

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

// A newsletter may contain SMTP commands as text. Only commands
// outside the dot-stuffed body can start a second delivery.
func listData(t *testing.T, wire, from string) []byte {
	t.Helper()
	commands, data, started := strings.Cut(wire, "\r\nDATA\r\n")
	body, rest, ended := strings.Cut(data, "\r\n.\r\n")
	if !started || !ended || rest != "QUIT\r\n" {
		t.Fatalf("want one DATA followed by QUIT:\n%s", wire)
	}
	want := map[string]string{
		"MAIL FROM:": "MAIL FROM:<" + from + ">",
		"RCPT TO:":   "RCPT TO:<who@example.com>",
	}
	for verb, line := range want {
		var seen []string
		for _, command := range strings.Split(commands, "\r\n") {
			if strings.HasPrefix(command, verb) {
				seen = append(seen, command)
			}
		}
		// MAIL FROM can carry the relay's 8BITMIME parameter.
		if len(seen) != 1 ||
			(seen[0] != line && !strings.HasPrefix(seen[0], line+" ")) {
			t.Fatalf("%s commands %q, want one %s", verb, seen, line)
		}
	}
	lines := strings.Split(body, "\r\n")
	for index, line := range lines {
		lines[index] = strings.TrimPrefix(line, ".")
	}
	return []byte(strings.Join(lines, "\r\n") + "\r\n")
}

// A decoder also accepts raw UTF-8 and overlong encoded lines. Check
// the physical field before unfolding hides either mistake.
func assertEncodedField(t *testing.T, raw []byte, field string) {
	t.Helper()
	header, _, _ := strings.Cut(string(raw), "\r\n\r\n")
	if !ascii(header) {
		t.Errorf("the header block is not ASCII:\n%s", header)
	}
	if !strings.HasPrefix(onlyHeader(t, raw, field), "=?utf-8?q?") {
		t.Errorf("%s is not encoded:\n%s", field, header)
	}
	_, value, _ := strings.Cut("\r\n"+header, "\r\n"+field+": ")
	lines := strings.Split(field+": "+value, "\r\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[1], " ") ||
		field == "Subject" && !strings.HasPrefix(lines[1], " =?utf-8?q?") {
		t.Errorf("%s is not folded:\n%s", field, header)
	}
	for index, line := range lines {
		if index > 0 && !strings.HasPrefix(line, " ") {
			break
		}
		if len(line) > 76 && !strings.HasPrefix(line, " <") {
			t.Errorf("%s line has %d characters, want at most 76: %q",
				field, len(line), line)
		}
	}
}

func TestListHTMLFoldsEncodedNamesAndSubject(t *testing.T) {
	name := strings.Repeat("É", 10)
	from := strings.Repeat("a", 62) + "@example.com"
	list := htmlList
	// Both mailboxes need more than 76 columns. The literal =? in
	// the local part must not turn a mailbox into an encoded word.
	reply := "reply=?news@" + strings.Repeat("long.", 12) + "example.com"
	list.ReplyTo = name + " <" + reply + ">"
	list.Subject = strings.Repeat("News 👋🏽 ", 20)
	for _, via := range listTransports {
		t.Run(via.name, func(t *testing.T) {
			raw, err := via.sendFrom(t, name+" <"+from+">", list)
			if err != nil {
				t.Fatal(err)
			}
			assertFoldedLines(t, raw)
			assertEncodedField(t, raw, "Subject")
			if got := decodedSubject(t, raw); got != list.Subject {
				t.Errorf("Subject decodes to %q", got)
			}
			for field, mailbox := range map[string]string{
				"From": from, "Reply-To": reply,
			} {
				assertEncodedField(t, raw, field)
				if !strings.Contains(string(raw), "\r\n <"+mailbox+">\r\n") {
					t.Errorf("%s mailbox did not get its own line", field)
				}
				value := onlyHeader(t, raw, field)
				address, err := netmail.ParseAddress(value)
				if err != nil || address.Name != name ||
					address.Address != mailbox {
					t.Errorf("%s decodes to %v, %v", field, address, err)
				}
			}
		})
	}
}

func TestListHTMLAllowsAMailboxLineOf998Characters(t *testing.T) {
	list := htmlList
	// The leading space and brackets also count toward the line limit.
	mailbox := strings.Repeat("a", 983) + "@example.com"
	list.ReplyTo = "É <" + mailbox + ">"
	for _, via := range listTransports {
		raw, err := via.send(t, list)
		if err != nil {
			t.Errorf("%s: %v", via.name, err)
			continue
		}
		if !strings.Contains(string(raw), "\r\n <"+mailbox+">\r\n") {
			t.Errorf("%s split the 998-character mailbox line", via.name)
		}
	}
}

func TestListHTMLFoldsBeforeTheMailboxButKeepsTheLeaveLinkWhole(t *testing.T) {
	list := htmlList
	// This line fits the ordinary 78 columns but would occupy 77
	// with the encoded name. The URL has no safe fold point at all.
	list.ReplyTo = "É <" + strings.Repeat("a", 34) + "@example.com>"
	list.Unsubscribe = leave + strings.Repeat("x", 80)
	for _, via := range listTransports {
		raw, err := via.send(t, list)
		if err != nil {
			t.Fatalf("%s: %v", via.name, err)
		}
		assertEncodedField(t, raw, "Reply-To")
		if onlyHeader(t, raw, "List-Unsubscribe") != "<"+list.Unsubscribe+">" {
			t.Errorf("%s changed the unsubscribe link", via.name)
		}
	}
}
