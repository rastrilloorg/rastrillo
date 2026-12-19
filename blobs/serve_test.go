package blobs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestS3PutKeepsTheFirstUploadersObject(t *testing.T) {
	store, _ := fakeBucketStore(t, S3Config{})
	ctx := context.Background()
	data := "<svg xmlns='http://www.w3.org/2000/svg'>" +
		"<script>alert(1)</script></svg>"
	ref, err := store.Put(ctx, strings.NewReader(data), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Put(ctx, strings.NewReader(data),
		"image/svg+xml"); err != nil {
		t.Fatalf("a second upload of the same bytes: %v", err)
	}
	if got := presignedType(t, store, ref); got != "text/plain" {
		t.Fatalf("the first uploader's object is now served as %q", got)
	}
}

func TestS3NeverLabelsAnObjectWithATypeThatRunsScript(t *testing.T) {
	store, _ := fakeBucketStore(t, S3Config{})
	for _, declared := range []string{"text/html", "image/svg+xml",
		"text/javascript", "application/xhtml+xml", ""} {
		ref, err := store.Put(context.Background(),
			strings.NewReader("bytes declared "+declared), declared)
		if err != nil {
			t.Fatal(err)
		}
		if got := presignedType(t, store, ref); got != octetStream {
			t.Errorf("declared %q, the bucket serves it as %q, want %q",
				declared, got, octetStream)
		}
	}
}

// presignedType is the Content-Type the bucket answers a presigned GET
// for ref with.
func presignedType(t *testing.T, store *S3, ref Ref) string {
	t.Helper()
	address, err := store.PresignGet(ref.Hash, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	return response.Header.Get("Content-Type")
}

func TestPutRecordsOneSpellingOfTheType(t *testing.T) {
	stores := testStores(t)
	for declared, want := range map[string]string{
		"Text/Plain; Charset=UTF-8; boundary=x": "text/plain; charset=utf-8",
		"image/PNG":                             "image/png",
		"":                                      octetStream,
		"not a type":                            octetStream,
		"text/html; charset=\"unterminated":     octetStream,
	} {
		for name, store := range stores {
			ref, err := store.Put(context.Background(),
				strings.NewReader("x"+declared), declared)
			if err != nil {
				t.Fatal(err)
			}
			if ref.ContentType != want {
				t.Errorf("%s: declared %q, recorded %q, want %q",
					name, declared, ref.ContentType, want)
			}
		}
	}
}

const pngHeader = "\x89PNG\x0d\x0a\x1a\x0a"

func TestServeShowsOnlyTypesThatRunNothing(t *testing.T) {
	store := testStores(t)["dir"]
	for _, test := range []struct {
		declared, data, contentType string
		download                    bool
	}{
		{"image/png", pngHeader + "pixels", "image/png", false},
		{"text/plain; charset=utf-8", "notes", "text/plain; charset=utf-8",
			false},
		{"text/html", "<p>hello</p>", octetStream, true},
		{"image/svg+xml", "<svg></svg>", octetStream, true},
		{"text/javascript", "alert(1)", octetStream, true},
		{"application/pdf", "%PDF-1.7", octetStream, true},
		// The declared type is the uploader's word; the bytes decide.
		{"image/png", "<html><script>alert(1)</script>", octetStream, true},
		{"text/plain", "<!DOCTYPE html><script>alert(1)</script>",
			octetStream, true},
		{"image/jpeg", pngHeader + "pixels", octetStream, true},
	} {
		ref, err := store.Put(context.Background(),
			strings.NewReader(test.data), test.declared)
		if err != nil {
			t.Fatal(err)
		}
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest("GET", "/files/"+ref.Hash, nil)
		if err := Serve(recorder, request, store, ref); err != nil {
			t.Fatal(err)
		}
		header := recorder.Header()
		name := test.declared + " " + test.data
		if got := header.Get("Content-Type"); got != test.contentType {
			t.Errorf("%q: served as %q, want %q",
				name, got, test.contentType)
		}
		download := header.Get("Content-Disposition") == "attachment"
		if download != test.download {
			t.Errorf("%q: download %v, want %v",
				name, download, test.download)
		}
		if header.Get("X-Content-Type-Options") != "nosniff" ||
			!strings.Contains(header.Get("Content-Security-Policy"),
				"sandbox") {
			t.Errorf("%q: headers %v lack nosniff or a sandbox",
				name, header)
		}
		if recorder.Body.String() != test.data {
			t.Errorf("%q: body %q", name, recorder.Body.String())
		}
	}
}

func TestServeWritesNothingForAMissingBlob(t *testing.T) {
	store := testStores(t)["dir"]
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/files/x", nil)
	ref := Ref{Hash: strings.Repeat("0", 64), ContentType: "image/png"}
	err := Serve(recorder, request, store, ref)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Serve of a missing blob: %v, want ErrNotFound", err)
	}
	if len(recorder.Header()) != 0 || recorder.Body.Len() != 0 {
		t.Fatalf("Serve wrote %v %q before failing",
			recorder.Header(), recorder.Body.String())
	}
}
