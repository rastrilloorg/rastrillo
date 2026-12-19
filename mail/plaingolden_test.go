package mail

import (
	"strings"
	"testing"
	"time"
)

// goldenDate is the Date every golden message is built at.
var goldenDate = time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)

// A text-only message is the bytes it was before HTML mail existed, on
// both transports: every sign-in link an app already sends is one of
// these, and a change to them is a change nobody asked for.
func TestATextOnlyMessageIsUnchanged(t *testing.T) {
	list := ListMessage{To: "who@example.com", Subject: "Your sign-in link",
		Body: "Open this link:\n\nhttps://app.example/v?t=x\n"}
	smtpRaw, err := message("app@example.com", list, goldenDate)
	if err != nil {
		t.Fatal(err)
	}
	wantSMTP := "From: app@example.com\r\n" +
		"To: who@example.com\r\n" +
		"Subject: Your sign-in link\r\n" +
		"Date: Tue, 08 Dec 2026 09:30:00 +0000\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" +
		"Open this link:\n\nhttps://app.example/v?t=x\n"
	if string(smtpRaw) != wantSMTP {
		t.Errorf("SMTP message\n%q\nwant\n%q", smtpRaw, wantSMTP)
	}
	submitRaw, err := submitMessage("app@example.com", list, goldenDate)
	if err != nil {
		t.Fatal(err)
	}
	wantSubmit := "From: app@example.com\r\n" +
		"To: who@example.com\r\n" +
		"Subject: Your sign-in link\r\n" +
		"Date: Tue, 08 Dec 2026 09:30:00 +0000\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n" +
		"\r\n" +
		"Open this link:\r\n\r\nhttps://app.example/v?t=3Dx\r\n"
	if string(submitRaw) != wantSubmit {
		t.Errorf("submit message\n%q\nwant\n%q", submitRaw, wantSubmit)
	}
}

// goldenList is a list message with every list header set, a long
// subject that is not ASCII and a body line over 76 characters, so a
// change to any header, to folding or to the body's encoding shows up
// in the goldens below.
var goldenList = ListMessage{
	To: "who@example.com",
	Subject: "Número 4: the long-awaited issue, with news from every " +
		"corner of the list",
	Body: "Hello.\n\n" + strings.Repeat("word ", 20) + "\n\n" +
		"Leave: https://example.com/u/abc?x=1\n",
	ListID:      "announce.example.com",
	Unsubscribe: "https://example.com/u/abc?x=1",
	MessageID:   "issue-4@example.com",
	ReplyTo:     "editor@example.com",
}

// A list message with no HTML is the bytes it was before list mail
// could carry HTML, on both transports: every newsletter an app already
// sends is one of these.
func TestAPlainListMessageIsUnchanged(t *testing.T) {
	smtpRaw, err := message("app@example.com", goldenList, goldenDate)
	if err != nil {
		t.Fatal(err)
	}
	headers := "Date: Tue, 08 Dec 2026 09:30:00 +0000\r\n" +
		"Message-Id: <issue-4@example.com>\r\n" +
		"Reply-To: editor@example.com\r\n" +
		"List-Id: <announce.example.com>\r\n" +
		"List-Unsubscribe: <https://example.com/u/abc?x=1>\r\n" +
		"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n"
	wantSMTP := "From: app@example.com\r\n" +
		"To: who@example.com\r\n" +
		"Subject: Número 4: the long-awaited issue, with news from " +
		"every corner of the list\r\n" +
		headers + "\r\n" + goldenList.Body
	if string(smtpRaw) != wantSMTP {
		t.Errorf("SMTP message\n%q\nwant\n%q", smtpRaw, wantSMTP)
	}
	submitRaw, err := submitMessage("app@example.com", goldenList,
		goldenDate)
	if err != nil {
		t.Fatal(err)
	}
	wantSubmit := "From: app@example.com\r\n" +
		"To: who@example.com\r\n" +
		"Subject: =?utf-8?q?N=C3=BAmero_4=3A_the_long-awaited_issue=2C_" +
		"with_news_from_every?=\r\n =?utf-8?q?_corner_of_the_list?=\r\n" +
		headers +
		"Content-Transfer-Encoding: quoted-printable\r\n" +
		"\r\n" +
		"Hello.\r\n\r\n" + strings.Repeat("word ", 15) + "=\r\n" +
		strings.Repeat("word ", 4) + "word=20\r\n\r\n" +
		"Leave: https://example.com/u/abc?x=3D1\r\n"
	if string(submitRaw) != wantSubmit {
		t.Errorf("submit message\n%q\nwant\n%q", submitRaw, wantSubmit)
	}
}

// The goldens pin what message and submitMessage build; this pins that
// SendList with no HTML still puts exactly that on the wire, on both
// transports, rather than taking another path to the relay.
func TestAPlainListMessageGoesOutAsItsGolden(t *testing.T) {
	for _, via := range listTransports {
		raw, err := via.send(t, goldenList)
		if err != nil {
			t.Fatalf("%s: %v", via.name, err)
		}
		date, err := time.Parse(time.RFC1123Z, wireDate(t, raw))
		if err != nil {
			t.Fatalf("%s: %v", via.name, err)
		}
		want, err := message("app@example.com", goldenList, date)
		// net/smtp's DATA writer ends each line CRLF; the submit path
		// sends its own bytes untouched.
		want = crlf(want)
		if via.name == "submit" {
			want, err = submitMessage("app@example.com", goldenList, date)
		}
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != string(want) {
			t.Errorf("%s sent\n%q\nwant\n%q", via.name, raw, want)
		}
	}
}

// wireDate is raw's Date header, the one value that differs per send.
func wireDate(t *testing.T, raw []byte) string {
	t.Helper()
	_, rest, ok := strings.Cut(string(raw), "\r\nDate: ")
	date, _, _ := strings.Cut(rest, "\r\n")
	if !ok {
		t.Fatalf("no Date in\n%s", raw)
	}
	return date
}
