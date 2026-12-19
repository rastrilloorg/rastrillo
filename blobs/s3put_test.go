package blobs

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"math"
	"strings"
	"testing"
)

func hashOfString(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

// A key that already exists is not proof that it holds its bytes under
// a safe label: an older release labelled objects with any type, and a
// presigned PUT can write other bytes there.
func TestS3PutReplacesAnObjectThatIsWrongForItsKey(t *testing.T) {
	data := "the real contract"
	for name, seeded := range map[string]bucketObject{
		"other bytes": {body: []byte("<script>alert(1)</script>"),
			contentType: "text/plain"},
		"an unsafe type": {body: []byte(data), contentType: "text/html"},
		// Raw labels a browser gets as they are, though they normalise
		// to text/plain.
		"a malformed type": {body: []byte(data),
			contentType: "text/plain;;"},
		"an unnormalised type": {body: []byte(data),
			contentType: "TEXT/Plain"},
		// Other stored bytes whose decoding is these bytes.
		"gzip of the bytes": {body: gzipped(t, data),
			contentType: "text/plain", encoding: "gzip"},
	} {
		store, bucket := fakeBucketStore(t, S3Config{})
		bucket.seed(hashOfString(data), seeded)
		ref, err := store.Put(context.Background(),
			strings.NewReader(data), "text/plain")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		object, _ := bucket.object(ref.Hash)
		if string(object.body) != data ||
			object.contentType != "text/plain" || object.encoding != "" {
			t.Errorf("%s: the key holds %q as %q (encoding %q) after Put, "+
				"want %q as text/plain", name, object.body,
				object.contentType, object.encoding, data)
		}
	}
}

func TestS3PutTakesAConcurrentWriteOfTheSameBytes(t *testing.T) {
	for name, alreadyStored := range map[string]bool{
		"the other write finished": true,
		"the other write failed":   false,
	} {
		store, bucket := fakeBucketStore(t, S3Config{})
		data := "uploaded twice at once"
		if alreadyStored {
			bucket.seed(hashOfString(data), bucketObject{
				body: []byte(data), contentType: "text/plain"})
		}
		bucket.conflicts = 1
		ref, err := store.Put(context.Background(),
			strings.NewReader(data), "text/plain")
		if err != nil {
			t.Fatalf("%s: a 409 from a concurrent write: %v", name, err)
		}
		if object, ok := bucket.object(ref.Hash); !ok ||
			string(object.body) != data {
			t.Errorf("%s: the key holds %q, want %q",
				name, object.body, data)
		}
	}
}

func TestS3MaxSizeAtTheLargestIntStillReadsTheUpload(t *testing.T) {
	store, _ := fakeBucketStore(t, S3Config{MaxSize: math.MaxInt64})
	ref, err := store.Put(context.Background(), strings.NewReader("abc"),
		"text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if ref.Size != 3 || ref.Hash != hashOfString("abc") {
		t.Fatalf("Ref %+v, want the 3 bytes of \"abc\"", ref)
	}
}

func gzipped(t *testing.T, data string) []byte {
	t.Helper()
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

// An upload shorter than the limit has already said EOF; reading again
// could wait on a sender who is done.
func TestPutDoesNotReadPastTheEndOfAShortUpload(t *testing.T) {
	stores := testStores(t)
	bucket, _ := fakeBucketStore(t, S3Config{})
	stores["s3"] = bucket
	stores["sealed"] = Sealed(stores["dir"], make([]byte, 32))
	for name, store := range stores {
		body := &endsOnce{data: []byte("short")}
		if _, err := store.Put(context.Background(), body,
			"text/plain"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if body.readsAfterEnd != 0 {
			t.Errorf("%s: Put read %d times after the upload ended",
				name, body.readsAfterEnd)
		}
	}
}

// endsOnce yields data, then io.EOF, and counts every read after that.
type endsOnce struct {
	data          []byte
	ended         bool
	readsAfterEnd int
}

func (body *endsOnce) Read(buffer []byte) (int, error) {
	if body.ended {
		body.readsAfterEnd++
		return 0, io.EOF
	}
	read := copy(buffer, body.data)
	body.data = body.data[read:]
	if len(body.data) == 0 {
		body.ended = true
		return read, io.EOF
	}
	return read, nil
}
