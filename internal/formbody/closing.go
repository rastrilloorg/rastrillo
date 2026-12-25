package formbody

import (
	"bufio"
	"io"
	"mime"
	"net/http"
	"strings"
)

// withPartAfter is the multipart body of request with the start of one
// more part behind it. Go's parser takes a body that ends between two
// parts, or in a part's headers, for a whole one, so half of a form could
// be saved. It stops at a closing boundary, and never sees the extra
// part. Without one it reaches a part that has no end, and refuses the
// form, so the part cannot turn up as a field either.
//
// When the boundary cannot be read here, the body stays as it is: Go's
// own reading of it may be more lenient, and a whole form must not be
// refused.
func withPartAfter(request *http.Request) io.ReadCloser {
	body := request.Body
	_, params, err := mime.ParseMediaType(
		request.Header.Get("Content-Type"))
	if err != nil || params["boundary"] == "" {
		return body
	}
	first, reader := "--"+params["boundary"], bufio.NewReader(body)
	// Go goes by the line break after the first boundary.
	newline := "\r\n"
	start, _ := reader.Peek(len(first) + 1)
	if string(start) == first+"\n" {
		newline = "\n"
	}
	part := newline + first + newline +
		`Content-Disposition: form-data; name="cut off"` + newline + newline
	return struct {
		io.Reader
		io.Closer
	}{io.MultiReader(reader, strings.NewReader(part)), body}
}
