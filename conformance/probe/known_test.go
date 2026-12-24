package main

import (
	"net/http"
	"strings"
	"testing"
)

// known.txt lists three checks of the kit that Go does not pass. Each holds
// several cases, and a listed check says nothing about the rest of them.
// The tests here hold the cases that pass.

const multipartX = "multipart/form-data; boundary=x"

// parts joins parts into a whole body, each with its headers and value.
func parts(each ...string) string {
	return "--x\r\n" + strings.Join(each, "\r\n--x\r\n") + "\r\n--x--\r\n"
}

func field(name, value string, headers ...string) string {
	headers = append([]string{
		`Content-Disposition: form-data; name="` + name + `"`}, headers...)
	return strings.Join(headers, "\r\n") + "\r\n\r\n" + value
}

// FORM-1, "a multipart body": known for a quoted-printable part.
func TestAPartIsReadAsItWasSent(t *testing.T) {
	title := field("title", "a")
	for name, sent := range map[string]struct{ body, title, text string }{
		"base64": {parts(title, field("body", "w6k=",
			"Content-Transfer-Encoding: base64")), "a", "w6k="},
		"another charset": {parts(title, field("body", "é",
			"Content-Type: text/plain; charset=iso-8859-1")), "a", "é"},
		"escapes": {parts(title, field("body", "+ %41 &amp;")),
			"a", "+ %41 &amp;"},
		"line breaks at its ends": {parts(title,
			field("body", "\r\n\r\nb\n\r\r\n")), "a", "\r\n\r\nb\n\r\r\n"},
		"dashes": {parts(title, field("body", "--\r\n--\r\n--y\r\n--")),
			"a", "--\r\n--\r\n--y\r\n--"},
		"a name twice": {parts(field("title", "one"), field("body", "1"),
			field("title", "two"), field("body", "2")), "one", "1"},
		"a name twice, first empty": {parts(title, field("body", ""),
			field("body", "2")), "a", ""},
		"a field missing": {parts(title), "a", ""},
		"a header in lower case": {parts(
			"content-disposition: form-data; name=\"title\"\r\n\r\na",
			field("body", "b", "X-Other: x")), "a", "b"},
		"no line break at the end": {strings.TrimSuffix(
			parts(title, field("body", "b")), "\r\n"), "a", "b"},
	} {
		t.Run(name, func(t *testing.T) {
			wantStored(t, "/notes", multipartX, sent.body,
				sent.title, sent.text)
		})
	}
}

// FORM-1, "an upload is not a value": known for an empty filename.
func TestAnUploadIsNotAValue(t *testing.T) {
	upload := func(name string) string {
		return `Content-Disposition: form-data; name="` + name +
			"\"; filename=\"a.txt\"\r\n" +
			"Content-Type: application/octet-stream\r\n\r\nfile"
	}
	wantStored(t, "/notes", multipartX,
		parts(upload("title"), field("title", "a"), upload("body")), "a", "")
}

// The kit checks this apart from the three. It is the case that would hurt
// most if it were lost: a link could then fill in a form.
func TestAQueryParameterIsNotAField(t *testing.T) {
	wantStored(t, "/notes?title=query&body=query", urlencoded,
		"title=a", "a", "")
	wantStored(t, "/notes?title=query&body=query", multipartX,
		parts(field("title", "a")), "a", "")
	start(t).signedIn("ann").send(http.MethodPost, "/notes?title=query", "").
		wants(http.StatusUnprocessableEntity)
}

// wantStored reads the database, because a page shows line breaks changed.
func wantStored(
	t *testing.T, address, contentType, body, title, text string,
) {
	t.Helper()
	probe := start(t)
	probe.signedIn("ann").send(http.MethodPost, address, body,
		"Content-Type", contentType).wants(http.StatusSeeOther)
	var gotTitle, gotText string
	err := probe.database.Writer().QueryRow(
		"SELECT title, body FROM notes").Scan(&gotTitle, &gotText)
	if err != nil {
		t.Fatal(err)
	}
	if gotTitle != title || gotText != text {
		t.Errorf("%q is stored as %q and %q, want %q and %q",
			body, gotTitle, gotText, title, text)
	}
}

// ASSET-4, "no file": known for // and /./, which are redirected.
func TestAPathThatIsNoFilesPlainPathIsNotFound(t *testing.T) {
	visitor := start(t).browser()
	for _, path := range []string{
		"/static/nope.txt", "/static/plain", "/static/PLAIN.TXT",
		"/static/plain.txt.map", "/static/nested/plain.txt",
		"/static/dot.min.js",
		"/static/", "/static/nested", "/static/nested/",
		"/static/plain.txt/", "/static/%2e/plain.txt",
		"/static/%2fplain.txt",
		"/static/nested/%2e%2e/plain.txt",
		"/static/nested%2f..%2fplain.txt",
		"/static/nested/..%2fplain.txt", "/static/nested/%2e./plain.txt",
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			visitor.send(method, path, "").wants(http.StatusNotFound)
		}
	}
	for _, path := range []string{
		"/static/nested/../plain.txt", "/static/nope/../plain.txt",
		"/static/../static/plain.txt", "/static/nested/..",
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			answer := visitor.send(method, path, "").
				wants(http.StatusTemporaryRedirect)
			target := answer.Header.Get("Location")
			if target == "" || strings.Contains(target, "..") {
				t.Errorf("%s %s leads to %q", method, path, target)
			}
		}
	}
}
