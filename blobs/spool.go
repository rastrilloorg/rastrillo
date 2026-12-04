package blobs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
)

// MaxSize is the most bytes one Put stores, unless S3Config.MaxSize
// says otherwise. Put refuses more rather than read an upload of any
// size: a request body is as large as its sender makes it.
const MaxSize = 32 << 20

// ErrTooLarge is an upload over the store's size limit. Answer it
// with 413, or raise S3Config.MaxSize.
var ErrTooLarge = errors.New("rastrillo/blobs: the upload is over " +
	"the store's size limit (blobs.MaxSize, or S3Config.MaxSize)")

// spooled is an upload copied to a file as it was read, with its hash
// and size, so a large blob never sits in memory whole.
type spooled struct {
	file *os.File
	hash string
	size int64
}

// spool copies body into a new file in dir ("" for the system's temp
// directory), hashing it on the way, and refuses it with ErrTooLarge
// once it passes limit bytes. The caller discards the file.
func spool(dir string, body io.Reader, limit int64) (*spooled, error) {
	file, err := os.CreateTemp(dir, ".put-*")
	if err != nil {
		return nil, err
	}
	digest := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, digest),
		io.LimitReader(body, limit))
	upload := &spooled{file, hex.EncodeToString(digest.Sum(nil)), size}
	if err == nil && size == limit {
		err = refuseMore(body)
	}
	if err != nil {
		upload.discard()
		return nil, err
	}
	return upload, nil
}

// head is the file's first bytes, for http.DetectContentType.
func (upload *spooled) head() ([]byte, error) {
	return readHead(io.NewSectionReader(upload.file, 0, upload.size))
}

// discard closes and removes the file. After a rename it removes
// nothing, which is why its errors are dropped.
func (upload *spooled) discard() {
	upload.file.Close()
	os.Remove(upload.file.Name())
}

// readAtMost reads the whole of body, or refuses it with ErrTooLarge
// once it passes limit bytes. For the stores that must hold a blob in
// memory: Inline writes it in one statement and Sealed seals it whole.
func readAtMost(body io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit))
	if err == nil && int64(len(data)) == limit {
		err = refuseMore(body)
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

// refuseMore answers ErrTooLarge when body, already read to the limit,
// has another byte. Call it only when the copy stopped at the limit: a
// body that ended before it has said EOF, and reading again could wait
// on a sender that is done. Reading one more is how the limit is checked,
// rather than reading limit+1, which overflows at math.MaxInt64 and
// would then read nothing at all.
func refuseMore(body io.Reader) error {
	var extra [1]byte
	read, err := io.ReadFull(body, extra[:])
	if read > 0 {
		return ErrTooLarge
	}
	if err == io.EOF {
		return nil
	}
	return err
}
