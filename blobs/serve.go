package blobs

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net/http"
	"strings"
)

// Source is where Serve reads a blob from: any Store.
type Source interface {
	Get(ctx context.Context, hash string) (io.ReadCloser, error)
}

// Serve answers request with the blob ref names, read from source.
// The uploader chose ref's type, so Serve never lets it make a page on
// the app's origin: a blob is served as itself only when its type is
// one a browser shows without running anything (an image, plain text,
// audio, video) and its first bytes are that type; any other is served
// as application/octet-stream and as a download. Every answer carries
// nosniff and a sandboxing Content-Security-Policy.
//
// An error from source (ErrNotFound for a blob it does not hold) comes
// back with nothing written, so the caller answers it. An error copying
// the bytes comes after the response has started.
func Serve(
	response http.ResponseWriter, request *http.Request,
	source Source, ref Ref,
) error {
	body, err := source.Get(request.Context(), ref.Hash)
	if err != nil {
		return err
	}
	defer body.Close()
	head, err := readHead(body)
	if err != nil {
		return err
	}
	contentType, inline := shown(ref.ContentType, head)
	header := response.Header()
	header.Set("Content-Type", contentType)
	header.Set("X-Content-Type-Options", "nosniff")
	// style-src lets Firefox centre an image opened on its own; sandbox
	// gives the document an origin of its own, should one ever render.
	header.Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; sandbox")
	if !inline {
		header.Set("Content-Disposition", "attachment")
	}
	if request.Method == http.MethodHead {
		return nil
	}
	_, err = io.Copy(response, io.MultiReader(bytes.NewReader(head), body))
	return err
}

// readHead reads the bytes http.DetectContentType looks at, or fewer
// when the blob is shorter.
func readHead(body io.Reader) ([]byte, error) {
	head := make([]byte, sniffLength)
	read, err := io.ReadFull(body, head)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		err = nil
	}
	return head[:read], err
}

const sniffLength = 512

const octetStream = "application/octet-stream"

// displayable maps each type a browser shows without running anything
// in it to what http.DetectContentType must find in a blob's first
// bytes before it is shown as that type: the declared type is only the
// uploader's word, and the bytes may be anything. HTML, SVG, XML and
// script types are left out because they run script; PDF because a
// viewer will not open it sandboxed; AVIF because Go cannot sniff it.
var displayable = map[string]string{
	"image/png": "image/png", "image/jpeg": "image/jpeg",
	"image/gif": "image/gif", "image/webp": "image/webp",
	"text/plain": "text/plain", "audio/mpeg": "audio/mpeg",
	"audio/ogg": "application/ogg", "audio/wav": "audio/wave",
	"video/mp4": "video/mp4", "video/webm": "video/webm",
}

// shown is the type to label a blob with wherever a browser may open
// it, given its first bytes, and whether it is shown inline: its own
// type when that is displayable and the bytes agree, and
// application/octet-stream otherwise.
func shown(contentType string, head []byte) (string, bool) {
	normal := mediaType(contentType)
	bare, _, _ := strings.Cut(normal, ";")
	sniffed, _, _ := strings.Cut(http.DetectContentType(head), ";")
	if want, ok := displayable[bare]; ok && want == sniffed {
		return normal, true
	}
	return octetStream, false
}

// mediaType is the type every Put records: contentType parsed and
// written again in lower case, keeping only a charset parameter, or
// application/octet-stream when it does not parse. What a row stores
// is then one spelling a serve path can compare.
func mediaType(contentType string) string {
	parsed, parameters, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.Contains(parsed, "/") {
		return octetStream
	}
	kept := map[string]string{}
	if charset, ok := parameters["charset"]; ok {
		kept["charset"] = strings.ToLower(charset)
	}
	if formatted := mime.FormatMediaType(parsed, kept); formatted != "" {
		return formatted
	}
	return octetStream
}
