package mail

import (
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
