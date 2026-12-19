package auth

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// countingBody is a request body that counts what the handler read.
type countingBody struct {
	reader io.Reader
	read   int64
}

func (body *countingBody) Read(into []byte) (int, error) {
	count, err := body.reader.Read(into)
	body.read += int64(count)
	return count, err
}

// Redeeming a link is a form anyone may post, with no proof in front
// of it, so the handler must stop reading a body far larger than a
// token: a multipart one would otherwise spill to the temp directory.
func TestRedeemingALinkReadsASmallBodyAtMost(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	app, _ := newTestAuth(t, nil)
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	_ = writer.WriteField("token", "x")
	part, _ := writer.CreateFormFile("junk", "junk.bin")
	_, _ = part.Write(bytes.Repeat([]byte{'z'}, 2<<20))
	_ = writer.Close()
	body := &countingBody{reader: &form}
	request := httptest.NewRequest(http.MethodPost,
		"http://app.test/auth/verify", body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	app.Verify(httptest.NewRecorder(), request)
	if request.MultipartForm != nil {
		_ = request.MultipartForm.RemoveAll()
	}
	if body.read > 1<<20 {
		t.Fatalf("redeeming a link read %d bytes of a stranger's post, "+
			"want at most 1 MiB", body.read)
	}
}

// The sign-in form's proof is checked before any field is read, but
// reading the form to find the proof must not read all of a huge body.
func TestBeginReadsASmallBodyAtMostBeforeTheProof(t *testing.T) {
	app, _ := newProofAuth(t, nil)
	body := &countingBody{reader: strings.NewReader(
		"address=ada%40example.com&pad=" + strings.Repeat("a", 2<<20))}
	request := httptest.NewRequest(http.MethodPost,
		"http://app.test/signin", body)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	app.Begin(httptest.NewRecorder(), request)
	if body.read > 1<<20 {
		t.Fatalf("Begin read %d bytes of an unproved post, want at "+
			"most 1 MiB", body.read)
	}
}
