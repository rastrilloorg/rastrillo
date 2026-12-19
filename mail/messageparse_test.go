package mail

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"strings"
	"testing"
)

// The byte test pins one message's framing; this reads messages back
// with Go's own MIME parser, so it holds whatever the framing becomes:
// two parts and then the end, text then HTML, each UTF-8, each decoding
// to exactly the words that went in.
func TestAnHTMLMessageRoundTripsThroughAMIMEParser(t *testing.T) {
	cases := map[string]struct{ text, html string }{
		"trailing newlines":   {"one\ntwo\n", "<p>one</p>\n"},
		"no trailing newline": {"one\ntwo", "<p>one</p>"},
		"CRLF and bare CR":    {"one\r\ntwo\rthree", "<p>a</p>\r\n<p>b</p>"},
		"a long HTML line": {"long", "<p>" +
			strings.Repeat("word ", 600) + "</p>"},
		"Unicode": {"Olá, café ñandú 日本語 مرحبا 👋🏽 é",
			"<p>Olá 日本語 مرحبا 👋🏽</p>"},
		"trailing whitespace": {"spaces   \ntab\t\nend  ",
			"<p>x</p>  \n<p>y</p>\t"},
		"boundary-like lines": {"--=_\n--=_X--\n--\n=_\n",
			"--=_\r\n<p>--=_X--</p>\n=_=_"},
		"equals signs": {"a=b =3D =\n=", "<a href=\"x?a=b&c=d\">=</a>"},
	}
	for name, example := range cases {
		for _, via := range transports {
			raw, err := via.send(t, Message{To: "who@example.com",
				Subject: "s", Text: example.text, HTML: example.html})
			if err != nil {
				t.Fatalf("%s, %s: %v", name, via.name, err)
			}
			parts := readAlternatives(t, raw)
			want := [][2]string{
				{"text/plain", example.text}, {"text/html", example.html},
			}
			for index, part := range parts {
				if part[0] != want[index][0] {
					t.Errorf("%s, %s: part %d is %s, want %s", name,
						via.name, index, part[0], want[index][0])
				}
				if part[1] != string(crlf([]byte(want[index][1]))) {
					t.Errorf("%s, %s: %s decodes to\n%q\nwant\n%q", name,
						via.name, part[0], part[1],
						crlf([]byte(want[index][1])))
				}
			}
		}
	}
}

// readAlternatives reads raw as multipart/alternative and returns each
// part's media type and decoded content, failing unless there are
// exactly two parts, each UTF-8 and quoted-printable with no encoded
// line over 76 characters.
func readAlternatives(t *testing.T, raw []byte) [][2]string {
	t.Helper()
	parsed, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("not a message: %v", err)
	}
	kind, params, err := mime.ParseMediaType(
		parsed.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/alternative" {
		t.Fatalf("Content-Type %q, %v", kind, err)
	}
	reader := multipart.NewReader(parsed.Body, params["boundary"])
	var parts [][2]string
	for {
		// NextRawPart, not NextPart: NextPart decodes quoted-printable
		// itself and hides the encoded lines, whose length is checked.
		part, err := reader.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("part %d: %v", len(parts), err)
		}
		parts = append(parts, [2]string{
			partType(t, part), decodedPart(t, part),
		})
	}
	if len(parts) != 2 {
		t.Fatalf("%d parts, want 2", len(parts))
	}
	return parts
}

func partType(t *testing.T, part *multipart.Part) string {
	t.Helper()
	kind, params, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
	if err != nil || params["charset"] != "utf-8" {
		t.Errorf("part Content-Type %q: %v", part.Header.Get("Content-Type"),
			err)
	}
	if encoding := part.Header.Get("Content-Transfer-Encoding"); encoding !=
		"quoted-printable" {
		t.Errorf("%s is %q, want quoted-printable", kind, encoding)
	}
	return kind
}

func decodedPart(t *testing.T, part *multipart.Part) string {
	t.Helper()
	encoded, err := io.ReadAll(part)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(encoded), "\r\n") {
		if len(line) > 76 || !ascii(line) || strings.ContainsAny(line,
			"\r\n") {
			t.Errorf("encoded line %q is not 76 ASCII characters or "+
				"fewer", line)
		}
	}
	decoded, err := io.ReadAll(quotedprintable.NewReader(
		bytes.NewReader(encoded)))
	if err != nil {
		t.Fatal(err)
	}
	return string(decoded)
}
