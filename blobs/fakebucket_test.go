package blobs

import (
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// fakeBucket is an S3 bucket in memory that keeps each object's
// Content-Type and replays it on GET, as S3 does. It accepts a request
// that carries a SigV4 header or a presigned query, without checking
// the signature; sigv4_test.go pins the signing.
type fakeBucket struct {
	lock    sync.Mutex
	objects map[string]bucketObject
	discard bool // read and drop PUT bodies
	// conflicts is how many conditional PUTs to answer 409, storing
	// nothing, as S3 does while another write to the key is in flight.
	conflicts int
}

type bucketObject struct {
	body        []byte
	contentType string
	encoding    string // Content-Encoding, replayed on GET as S3 does
}

func (bucket *fakeBucket) ServeHTTP(
	response http.ResponseWriter, request *http.Request,
) {
	signed := strings.HasPrefix(request.Header.Get("Authorization"),
		"AWS4-HMAC-SHA256 Credential=") ||
		request.URL.Query().Get("X-Amz-Signature") != ""
	if !signed {
		http.Error(response, "no sigv4", http.StatusForbidden)
		return
	}
	switch request.Method {
	case http.MethodPut:
		bucket.put(response, request)
	case http.MethodGet:
		bucket.get(response, request)
	case http.MethodDelete:
		bucket.lock.Lock()
		delete(bucket.objects, request.URL.Path)
		bucket.lock.Unlock()
		response.WriteHeader(http.StatusNoContent)
	}
}

func (bucket *fakeBucket) put(
	response http.ResponseWriter, request *http.Request,
) {
	var body []byte
	if bucket.discard {
		io.Copy(io.Discard, request.Body)
	} else {
		body, _ = io.ReadAll(request.Body)
	}
	bucket.lock.Lock()
	defer bucket.lock.Unlock()
	conditional := request.Header.Get("If-None-Match") == "*"
	if conditional && bucket.conflicts > 0 {
		bucket.conflicts--
		http.Error(response, "ConditionalRequestConflict",
			http.StatusConflict)
		return
	}
	_, exists := bucket.objects[request.URL.Path]
	if exists && conditional {
		http.Error(response, "PreconditionFailed",
			http.StatusPreconditionFailed)
		return
	}
	bucket.objects[request.URL.Path] = bucketObject{body: body,
		contentType: request.Header.Get("Content-Type"),
		encoding:    request.Header.Get("Content-Encoding")}
}

func (bucket *fakeBucket) get(
	response http.ResponseWriter, request *http.Request,
) {
	bucket.lock.Lock()
	object, ok := bucket.objects[request.URL.Path]
	bucket.lock.Unlock()
	if !ok {
		http.NotFound(response, request)
		return
	}
	if object.contentType != "" {
		response.Header().Set("Content-Type", object.contentType)
	}
	if object.encoding != "" {
		response.Header().Set("Content-Encoding", object.encoding)
	}
	response.Write(object.body)
}

// object is what the bucket holds for hash under the store's prefix.
func (bucket *fakeBucket) object(hash string) (bucketObject, bool) {
	bucket.lock.Lock()
	defer bucket.lock.Unlock()
	object, ok := bucket.objects["/b/blobs/"+hash]
	return object, ok
}

// seed puts an object at hash's key directly, as an older release or a
// presigned PUT could have.
func (bucket *fakeBucket) seed(hash string, object bucketObject) {
	bucket.lock.Lock()
	defer bucket.lock.Unlock()
	bucket.objects["/b/blobs/"+hash] = object
}

func (bucket *fakeBucket) count() int {
	bucket.lock.Lock()
	defer bucket.lock.Unlock()
	return len(bucket.objects)
}

// fakeBucketStore is an S3 store over a new fakeBucket on 127.0.0.1.
func fakeBucketStore(t *testing.T, config S3Config) (*S3, *fakeBucket) {
	t.Helper()
	bucket := &fakeBucket{objects: map[string]bucketObject{}}
	server := httptest.NewServer(bucket)
	t.Cleanup(server.Close)
	config.Bucket, config.Region = "b", "eu-west-1"
	config.Endpoint = server.URL
	config.AccessKey, config.SecretKey = "AKIATEST", "secret"
	store, err := NewS3(config)
	if err != nil {
		t.Fatal(err)
	}
	return store, bucket
}

// zeroReader is an endless reader that allocates nothing, so an upload
// of any size costs only what the store spends on it.
type zeroReader struct{}

func (zeroReader) Read(buffer []byte) (int, error) {
	clear(buffer)
	return len(buffer), nil
}

// bytesAllocatedBy is what run allocated, in every goroutine.
func bytesAllocatedBy(run func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}
