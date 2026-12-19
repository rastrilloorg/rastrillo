package blobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Upload is one presigned upload. The client PUTs exactly Size bytes to
// URL, then the app calls CommitUpload, which stores them as a blob.
// Whoever holds an ID can commit it, so keep the Upload with the person
// who asked and commit only their own.
type Upload struct {
	ID   string // random; names a staged object, never a blob
	URL  string
	Size int64
}

// ErrUploadSize is CommitUpload's answer when the staged object is not
// the size its URL was signed for.
var ErrUploadSize = errors.New("rastrillo/blobs: upload size does " +
	"not match the size signed by PresignUpload; create a new Upload " +
	"with the file's actual size and send exactly that many bytes")

// PresignUpload mints a URL a client PUTs size bytes to, for ttl,
// without the app proxying them. The URL names a staged object of its
// own, never a blob's key, and signs its Content-Length: a URL for a
// blob's key would let its holder overwrite bytes that other rows
// point to (the client's claimed hash proves nothing about what it
// sends). It refuses a size over the store's MaxSize with ErrTooLarge,
// since CommitUpload's Put would refuse those bytes anyway.
func (store *S3) PresignUpload(
	size int64, ttl time.Duration,
) (Upload, error) {
	if size < 0 {
		return Upload{}, fmt.Errorf("rastrillo/blobs: PresignUpload "+
			"size %d is negative; pass the file's size in bytes", size)
	}
	if size > store.cfg.MaxSize {
		return Upload{}, ErrTooLarge
	}
	id, err := newUploadID()
	if err != nil {
		return Upload{}, err
	}
	length := binding{header: map[string]string{
		"content-length": strconv.FormatInt(size, 10)}}
	address, err := store.presign(http.MethodPut,
		store.key(uploadName(id)), length, ttl)
	if err != nil {
		return Upload{}, err
	}
	return Upload{ID: id, URL: address, Size: size}, nil
}

// CommitUpload stores the bytes staged for upload as a blob, through
// Put, so they land under their own hash whatever the client claimed,
// then removes the staged object. It answers ErrNotFound when nothing
// was uploaded, or the upload was already committed, and ErrUploadSize
// when the staged bytes are not upload.Size long.
func (store *S3) CommitUpload(
	ctx context.Context, upload Upload, contentType string,
) (Ref, error) {
	if err := checkUploadID(upload.ID); err != nil {
		return Ref{}, err
	}
	staged, err := store.staged(ctx, upload.ID)
	if err != nil {
		return Ref{}, err
	}
	defer staged.Close()
	ref, err := store.Put(ctx, &exactSize{staged, upload.Size},
		contentType)
	if err != nil && !errors.Is(err, ErrUploadSize) {
		return Ref{}, err
	}
	// A staged object left behind by a failed delete holds only this
	// uploader's bytes and no row points to it, so the commit stands.
	store.removeStaged(ctx, upload.ID)
	return ref, err
}

// uploadName is where an upload is staged, below the store's prefix.
// No hash contains a slash, so it can never be a blob's key.
func uploadName(id string) string { return "uploads/" + id }

func newUploadID() (string, error) {
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return hex.EncodeToString(random), nil
}

func checkUploadID(id string) error {
	if checkHash(id) != nil {
		return fmt.Errorf("rastrillo/blobs: %q is not an Upload ID "+
			"returned by PresignUpload", id)
	}
	return nil
}

// staged opens the object a client uploaded for id. newRequest takes
// a name below the prefix, and uploadName is one.
func (store *S3) staged(ctx context.Context, id string) (
	io.ReadCloser, error,
) {
	request, err := store.newRequest(ctx, http.MethodGet, uploadName(id),
		nil, "")
	if err != nil {
		return nil, err
	}
	// The client chose the object's Content-Encoding, and Go's transport
	// would otherwise decode it, so the commit would hash other bytes.
	request.Header.Set("Accept-Encoding", "identity")
	response, err := store.cfg.HTTP.Do(request)
	if err != nil {
		return nil, fmt.Errorf("rastrillo/blobs: s3 get upload: %w", err)
	}
	if response.StatusCode == http.StatusNotFound {
		response.Body.Close()
		return nil, ErrNotFound
	}
	if response.StatusCode/100 != 2 {
		defer response.Body.Close()
		return nil, s3Error("get upload", response)
	}
	return response.Body, nil
}

func (store *S3) removeStaged(ctx context.Context, id string) {
	request, err := store.newRequest(ctx, http.MethodDelete,
		uploadName(id), nil, "")
	if err != nil {
		return
	}
	response, err := store.cfg.HTTP.Do(request)
	if err == nil {
		response.Body.Close()
	}
}

// exactSize reads body, failing with ErrUploadSize unless it holds
// exactly left bytes. CommitUpload checks this itself rather than
// trusting the bucket to have enforced the signed Content-Length.
type exactSize struct {
	body io.Reader
	left int64
}

func (reader *exactSize) Read(buffer []byte) (int, error) {
	if reader.left <= 0 {
		return 0, reader.atEnd()
	}
	if int64(len(buffer)) > reader.left {
		buffer = buffer[:reader.left]
	}
	read, err := reader.body.Read(buffer)
	reader.left -= int64(read)
	if err == io.EOF && reader.left > 0 {
		return read, ErrUploadSize
	}
	if err == io.EOF {
		err = nil // atEnd reads it again on the next call
	}
	return read, err
}

// atEnd answers io.EOF when the body has no byte past the size, and
// ErrUploadSize when it does.
func (reader *exactSize) atEnd() error {
	var extra [1]byte
	read, err := io.ReadFull(reader.body, extra[:])
	if read > 0 {
		return ErrUploadSize
	}
	return err
}
