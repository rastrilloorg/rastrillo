package blobs

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The security review's F075 repro, ported: whatever the holder of a
// presigned upload URL sends, and wherever they point it, no stored
// blob changes.
func TestAPresignedUploadCannotChangeAStoredBlob(t *testing.T) {
	store, bucket := strictStore(t)
	ctx := context.Background()
	alice := []byte("alice's contract, v1")
	ref, err := store.Put(ctx, bytes.NewReader(alice), "application/pdf")
	if err != nil {
		t.Fatal(err)
	}
	before, _ := bucket.object(store.key(ref.Hash))

	page := `<script src="/files/x.js"></script>`
	upload, err := store.PresignUpload(int64(len(page)), 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	moved := strings.Replace(upload.URL, uploadName(upload.ID), ref.Hash, 1)
	if status := putTo(t, moved, page, "text/html"); status != 403 {
		t.Fatalf("the upload URL moved onto a blob's key got %d, want 403",
			status)
	}
	if status := putTo(t, upload.URL, page, "text/html"); status != 200 {
		t.Fatalf("the upload itself got %d, want 200", status)
	}
	committed, err := store.CommitUpload(ctx, upload, "text/html")
	if err != nil {
		t.Fatal(err)
	}
	if committed.Hash != hashOf([]byte(page)) {
		t.Fatalf("the upload was stored as %s…, not under its own hash",
			committed.Hash[:12])
	}
	after, _ := bucket.object(store.key(ref.Hash))
	if !bytes.Equal(after.body, alice) ||
		after.contentType != before.contentType {
		t.Fatalf("blob %s… now holds %q (type %q), not the bytes it is "+
			"named for", ref.Hash[:12], after.body, after.contentType)
	}
}

func TestAPresignedUploadIsSignedForItsSize(t *testing.T) {
	store, _ := strictStore(t)
	upload, err := store.PresignUpload(5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"four", "sixsix"} {
		if status := putTo(t, upload.URL, body, ""); status != 403 {
			t.Errorf("%d bytes to a URL signed for 5 got %d, want 403",
				len(body), status)
		}
	}
	if status := putTo(t, upload.URL, "five!", ""); status != 200 {
		t.Errorf("5 bytes to a URL signed for 5 got %d, want 200", status)
	}
}

// A URL for more bytes than the store keeps would let a client stage
// a file CommitUpload can only refuse, so PresignUpload refuses it
// first, at the default limit and at one the app sets.
func TestPresignUploadRefusesASizeOverTheStoreLimit(t *testing.T) {
	store, _ := strictStore(t)
	if _, err := store.PresignUpload(MaxSize, time.Minute); err != nil {
		t.Fatalf("an upload at the default limit: %v", err)
	}
	_, err := store.PresignUpload(MaxSize+1, time.Minute)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("one byte over the default limit: %v, want ErrTooLarge",
			err)
	}
	small, _ := fakeBucketStore(t, S3Config{MaxSize: 10})
	if _, err := small.PresignUpload(10, time.Minute); err != nil {
		t.Fatalf("an upload at a limit of 10: %v", err)
	}
	_, err = small.PresignUpload(11, time.Minute)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("one byte over a limit of 10: %v, want ErrTooLarge", err)
	}
}

func TestCommitUploadStoresTheBytesUnderTheirOwnHash(t *testing.T) {
	store, bucket := strictStore(t)
	ctx := context.Background()
	data := "a photo's bytes"
	upload, err := store.PresignUpload(int64(len(data)), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if status := putTo(t, upload.URL, data, "image/png"); status != 200 {
		t.Fatalf("upload: %d", status)
	}
	ref, err := store.CommitUpload(ctx, upload, "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if ref.Hash != hashOf([]byte(data)) || ref.Size != int64(len(data)) {
		t.Fatalf("committed %+v, want the hash and size of the bytes", ref)
	}
	body, err := store.Get(ctx, ref.Hash)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := io.ReadAll(body)
	body.Close()
	if string(stored) != data {
		t.Fatalf("the blob holds %q, want %q", stored, data)
	}
	if _, ok := bucket.object(store.key(uploadName(upload.ID))); ok {
		t.Error("the staged upload is still in the bucket after commit")
	}
	_, err = store.CommitUpload(ctx, upload, "text/plain")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("a second commit of one upload: %v, want ErrNotFound", err)
	}
}

// A client may label its upload Content-Encoding: gzip, and the bucket
// replays that on GET. The commit must hash the bytes as stored, not as
// Go's transport would decode them.
func TestCommitUploadStoresTheBytesAsUploadedNotDecoded(t *testing.T) {
	store, _ := strictStore(t)
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	writer.Write([]byte(strings.Repeat("unpacked ", 100)))
	writer.Close()
	data := packed.String()
	upload, err := store.PresignUpload(int64(len(data)), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPut, upload.URL,
		strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Encoding", "gzip")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	ref, err := store.CommitUpload(context.Background(), upload,
		"application/gzip")
	if err != nil {
		t.Fatalf("commit of %d gzip bytes: %v", len(data), err)
	}
	if ref.Hash != hashOf([]byte(data)) {
		t.Fatalf("committed %s…, not the hash of the bytes uploaded",
			ref.Hash[:12])
	}
}

// A bucket that ignored the signed Content-Length still cannot make a
// commit store bytes of another size than the app asked for.
func TestCommitUploadRefusesBytesOfAnotherSize(t *testing.T) {
	store, bucket := strictStore(t)
	ctx := context.Background()
	for _, data := range []string{"four", "sixsix", ""} {
		upload, err := store.PresignUpload(5, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		bucket.seed(store.key(uploadName(upload.ID)),
			strictObject{body: []byte(data)})
		_, err = store.CommitUpload(ctx, upload, "text/plain")
		if !errors.Is(err, ErrUploadSize) {
			t.Errorf("%d bytes staged for 5: %v, want ErrUploadSize",
				len(data), err)
		}
		if _, ok := bucket.object(store.key(hashOf([]byte(data)))); ok {
			t.Errorf("%d bytes staged for 5 were stored as a blob",
				len(data))
		}
	}
}

func TestCommitUploadRefusesAnIDItDidNotMake(t *testing.T) {
	store, _ := strictStore(t)
	hash := hashOf([]byte("someone's blob"))
	for _, id := range []string{"", "../" + hash, "uploads/" + hash,
		hash[:63] + "/"} {
		_, err := store.CommitUpload(context.Background(),
			Upload{ID: id, Size: 1}, "text/plain")
		if err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("ID %q: %v, want an error naming the ID", id, err)
		}
	}
}

// An object an older release stored keeps its uploader's label, and S3
// replays it; the URL's signed override makes it a download anyway.
func TestAPresignedGetDownloadsWhateverTheObjectIsLabelled(t *testing.T) {
	store, bucket := strictStore(t)
	page := "<script>alert(document.domain)</script>"
	hash := hashOf([]byte(page))
	bucket.seed(store.key(hash),
		strictObject{body: []byte(page), contentType: "text/html"})
	address, err := store.PresignGet(hash, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	response := getFrom(t, address)
	if response.StatusCode != 200 {
		t.Fatalf("presigned GET: %s", response.Status)
	}
	if got := response.Header.Get("Content-Disposition"); got != "attachment" {
		t.Errorf("Content-Disposition %q, want attachment", got)
	}

	stripped, _ := url.Parse(address)
	query := stripped.Query()
	query.Del("response-content-disposition")
	stripped.RawQuery = query.Encode()
	if response := getFrom(t, stripped.String()); response.StatusCode != 403 {
		t.Errorf("the URL without its override got %s, want 403",
			response.Status)
	}
}

// An <img> ignores Content-Disposition but needs an SVG's own type, so
// the URL leaves the stored type alone.
func TestAPresignedGetKeepsTheTypeAnImgNeeds(t *testing.T) {
	store, bucket := strictStore(t)
	picture := "<svg xmlns='http://www.w3.org/2000/svg'/>"
	hash := hashOf([]byte(picture))
	bucket.seed(store.key(hash),
		strictObject{body: []byte(picture), contentType: "image/svg+xml"})
	address, err := store.PresignGet(hash, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	got := getFrom(t, address).Header.Get("Content-Type")
	if got != "image/svg+xml" {
		t.Errorf("an SVG is served as %q, want image/svg+xml", got)
	}
}

func putTo(t *testing.T, address, body, contentType string) int {
	t.Helper()
	request, err := http.NewRequest(http.MethodPut, address,
		strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	return response.StatusCode
}

func getFrom(t *testing.T, address string) *http.Response {
	t.Helper()
	response, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	return response
}
