package blobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/sigv4"
)

// Put spools the upload to a temporary file while hashing it, then
// sends the file with its length and hash, so memory stays at one copy
// buffer whatever the size. It refuses past cfg.MaxSize with
// ErrTooLarge. The bucket replays an object's label on a presigned GET,
// so the object is labelled with its type only when the bytes verify as
// a displayable one (shown); the Ref keeps the uploader's own type.
func (store *S3) Put(
	ctx context.Context, body io.Reader, contentType string,
) (Ref, error) {
	upload, err := spool("", body, store.cfg.MaxSize)
	if err != nil {
		return Ref{}, err
	}
	defer upload.discard()
	ref := Ref{Hash: upload.hash, Size: upload.size,
		ContentType: mediaType(contentType)}
	head, err := upload.head()
	if err != nil {
		return Ref{}, err
	}
	label, _ := shown(ref.ContentType, head)
	if err := store.write(ctx, upload, label, head); err != nil {
		return Ref{}, err
	}
	return ref, nil
}

// write stores the upload under its hash. The first write is
// conditional (If-None-Match), so a later upload of the same bytes
// leaves the first one's object and label alone. A refusal is not
// taken on trust: 412 says only that the key exists, and it may hold
// an object written before labels were checked, or other bytes a
// presigned PUT sent; 409 says another write is in flight. So the
// object is read back, and replaced when its bytes or label are wrong.
func (store *S3) write(
	ctx context.Context, upload *spooled, label string, head []byte,
) error {
	status, err := store.send(ctx, upload, label, true)
	if err != nil || status/100 == 2 {
		return err
	}
	safe, err := store.holdsSafely(ctx, upload, head)
	if err != nil || safe {
		return err
	}
	_, err = store.send(ctx, upload, label, false)
	return err
}

// send PUTs the upload, only if the key is new when conditional, and
// returns the status: a 2xx, or for a conditional write 412 or 409.
func (store *S3) send(
	ctx context.Context, upload *spooled, label string, conditional bool,
) (int, error) {
	request, err := store.putRequest(ctx, upload, label)
	if err != nil {
		return 0, err
	}
	if conditional {
		request.Header.Set("If-None-Match", "*")
	}
	response, err := store.cfg.HTTP.Do(request)
	if err != nil {
		return 0, fmt.Errorf("rastrillo/blobs: s3 put: %w", err)
	}
	defer response.Body.Close()
	status := response.StatusCode
	refused := status == http.StatusPreconditionFailed ||
		status == http.StatusConflict
	if status/100 == 2 || conditional && refused {
		return status, nil
	}
	return 0, s3Error("put", response)
}

// holdsSafely reads back the object at upload's key and reports whether
// it holds exactly upload's bytes under a label those bytes verify as.
// It asks for the bytes as stored: Go's transport would otherwise
// decode a gzip object, so other stored bytes could hash as these, and
// a browser on a presigned GET would decode them too.
func (store *S3) holdsSafely(
	ctx context.Context, upload *spooled, head []byte,
) (bool, error) {
	request, err := store.newRequest(ctx, http.MethodGet, upload.hash,
		nil, "")
	if err != nil {
		return false, err
	}
	request.Header.Set("Accept-Encoding", "identity")
	response, err := store.cfg.HTTP.Do(request)
	if err != nil {
		return false, fmt.Errorf("rastrillo/blobs: s3 get: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if response.StatusCode/100 != 2 {
		return false, s3Error("get", response)
	}
	if !safelyLabelled(response.Header, head) {
		return false, nil
	}
	return sameBytes(response.Body, upload)
}

// safelyLabelled reports whether a stored object's headers are ones Put
// itself would leave for bytes beginning head: one Content-Type, in the
// exact form mediaType writes, that the bytes verify as, and no
// Content-Encoding. The header is compared raw, because the bucket
// replays it raw: a malformed one normalised first would pass here and
// still reach the browser malformed.
func safelyLabelled(header http.Header, head []byte) bool {
	types := header.Values("Content-Type")
	if len(types) != 1 || len(header.Values("Content-Encoding")) != 0 {
		return false
	}
	label, _ := shown(types[0], head)
	return label == types[0]
}

// sameBytes reports whether body is exactly upload's bytes.
func sameBytes(body io.Reader, upload *spooled) (bool, error) {
	digest := sha256.New()
	size, err := io.Copy(digest, io.LimitReader(body, upload.size))
	if err == nil && size == upload.size {
		err = refuseMore(body)
	}
	if err == ErrTooLarge {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	same := hex.EncodeToString(digest.Sum(nil)) == upload.hash
	return same && size == upload.size, nil
}

// putRequest is a signed PUT of the spooled file to its hash's key.
func (store *S3) putRequest(
	ctx context.Context, upload *spooled, contentType string,
) (*http.Request, error) {
	base, prefix := store.baseURL()
	address := base + prefix + "/" + store.key(upload.hash)
	// http.NoBody for an empty blob: a zero length beside any other
	// body is sent chunked, which S3 refuses.
	var body io.Reader = http.NoBody
	if upload.size > 0 {
		body = io.NewSectionReader(upload.file, 0, upload.size)
	}
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPut, address, body)
	if err != nil {
		return nil, err
	}
	request.ContentLength = upload.size
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("x-amz-content-sha256", upload.hash)
	now := time.Now()
	request.Header.Set("x-amz-date", now.UTC().Format("20060102T150405Z"))
	sigv4.Sign(request, store.cfg.AccessKey, store.cfg.SecretKey,
		store.cfg.Region, "s3", now)
	return request, nil
}
