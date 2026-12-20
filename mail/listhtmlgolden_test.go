package mail

import (
	"mime"
	"strings"
	"testing"
	"time"
)

// Parsing the individual fields would miss an extra top-level transfer
// encoding or a change to the order of the list headers.
func TestListHTMLHeadersMatchTheirGolden(t *testing.T) {
	body, err := alternative(Message{Text: htmlList.Body, HTML: htmlList.HTML})
	if err != nil || body == nil {
		t.Fatalf("expected a multipart body, got %v, %v", body, err)
	}
	raw, err := mimeMessage("app@example.com", htmlList, goldenDate, *body)
	if err != nil {
		t.Fatal(err)
	}
	assertListHeaderGolden(t, raw, goldenDate)
	for _, via := range listTransports {
		t.Run(via.name, func(t *testing.T) {
			raw, err := via.send(t, htmlList)
			if err != nil {
				t.Fatal(err)
			}
			date, err := time.Parse(time.RFC1123Z, wireDate(t, raw))
			if err != nil {
				t.Fatal(err)
			}
			assertListHeaderGolden(t, raw, date)
		})
	}
}

func assertListHeaderGolden(t *testing.T, raw []byte, date time.Time) {
	t.Helper()
	header, _, ok := strings.Cut(string(raw), "\r\n\r\n")
	if !ok {
		t.Fatal("no blank line after the headers")
	}
	kind, params, err := mime.ParseMediaType(onlyHeader(t, raw, "Content-Type"))
	boundary := params["boundary"]
	if err != nil || kind != "multipart/alternative" ||
		!strings.HasPrefix(boundary, "=_") {
		t.Fatalf("Content-Type %q, boundary %q, %v", kind, boundary, err)
	}
	got := strings.Replace(header, boundary, "=_BOUNDARY", 1)
	want := "From: app@example.com\r\n" +
		"To: who@example.com\r\n" +
		"Subject: =?utf-8?q?N=C3=BAmero_4=3A_caf=C3=A9=2C_" +
		"=C3=B1and=C3=BA=2C_?=\r\n" +
		" =?utf-8?q?=E6=97=A5=E6=9C=AC=E8=AA=9E_" +
		"and_news_from_every_corner?=\r\n" +
		"Date: " + date.Format(time.RFC1123Z) + "\r\n" +
		"Message-Id: <issue-4@example.com>\r\n" +
		"Reply-To: \"Editor\" <editor@example.com>\r\n" +
		"List-Id: <announce.example.com>\r\n" +
		"List-Unsubscribe: <https://example.com/u/abc?x=1>\r\n" +
		"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=\"=_BOUNDARY\""
	if got != want {
		t.Errorf("list HTML headers\n%q\nwant\n%q", got, want)
	}
}
