package blobs

import (
	"crypto/hmac"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/sigv4"
)

// strictS3 is a fake bucket that checks presigned URLs the way S3
// does: the canonical request covers the method, the path, the query
// and only the headers the URL signs; the payload is UNSIGNED-PAYLOAD
// unless the URL signs x-amz-content-sha256, which the body must then
// match; an expired URL is refused. A presigned GET takes the
// response-content-type and response-content-disposition overrides;
// any other GET replays the object's stored Content-Type, as S3 does.
// Header-signed requests from the store are accepted on shape, as
// fakeS3 does. Ported from the security review's F075 repro.
type strictS3 struct {
	region, secret string

	lock    sync.Mutex
	objects map[string]strictObject
}

type strictObject struct {
	body        []byte
	contentType string
	encoding    string // Content-Encoding, replayed on GET as S3 does
}

func strictStore(t *testing.T) (*S3, *strictS3) {
	t.Helper()
	bucket := &strictS3{region: "eu-west-1", secret: "secret",
		objects: map[string]strictObject{}}
	server := httptest.NewServer(bucket) // 127.0.0.1
	t.Cleanup(server.Close)
	store, err := NewS3(S3Config{Bucket: "b", Region: bucket.region,
		Endpoint: server.URL, AccessKey: "AKIATEST",
		SecretKey: bucket.secret})
	if err != nil {
		t.Fatal(err)
	}
	return store, bucket
}

// object is what the bucket holds at key, a store key such as
// store.key(hash).
func (bucket *strictS3) object(key string) (strictObject, bool) {
	bucket.lock.Lock()
	defer bucket.lock.Unlock()
	object, ok := bucket.objects["/b/"+key]
	return object, ok
}

// seed stores object at key directly, as an older release, or a bucket
// that enforced nothing, would have left it.
func (bucket *strictS3) seed(key string, object strictObject) {
	bucket.lock.Lock()
	defer bucket.lock.Unlock()
	bucket.objects["/b/"+key] = object
}

func (bucket *strictS3) ServeHTTP(
	response http.ResponseWriter, request *http.Request,
) {
	presigned := request.URL.Query().Has("X-Amz-Signature")
	headerSigned := strings.HasPrefix(request.Header.Get("Authorization"),
		"AWS4-HMAC-SHA256 Credential=")
	if presigned && !bucket.verify(request) ||
		!presigned && !headerSigned {
		http.Error(response, "SignatureDoesNotMatch",
			http.StatusForbidden)
		return
	}
	switch request.Method {
	case http.MethodPut:
		bucket.put(response, request, presigned)
	case http.MethodGet:
		bucket.get(response, request, presigned)
	case http.MethodDelete:
		bucket.lock.Lock()
		delete(bucket.objects, request.URL.Path)
		bucket.lock.Unlock()
		response.WriteHeader(http.StatusNoContent)
	}
}

func (bucket *strictS3) verify(request *http.Request) bool {
	query := request.URL.Query()
	signature := query.Get("X-Amz-Signature")
	query.Del("X-Amz-Signature")
	date := query.Get("X-Amz-Date")
	signedAt, err := time.Parse("20060102T150405Z", date)
	if err != nil {
		return false
	}
	ttl, err := strconv.Atoi(query.Get("X-Amz-Expires"))
	expires := signedAt.Add(time.Duration(ttl) * time.Second)
	if err != nil || time.Now().After(expires) {
		return false
	}
	names := strings.Split(query.Get("X-Amz-SignedHeaders"), ";")
	if !slices.IsSorted(names) {
		return false
	}
	canonical := request.Method + "\n" + request.URL.EscapedPath() +
		"\n" + sigv4.CanonicalQuery(query) + "\n" +
		sentHeaders(request, names) + "\n" +
		strings.Join(names, ";") + "\n" + sentPayloadHash(request, names)
	scope := signedAt.Format("20060102") + "/" + bucket.region +
		"/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + date + "\n" + scope + "\n" +
		sigv4.HexSHA256([]byte(canonical))
	key := sigv4.HMACSHA256([]byte("AWS4"+bucket.secret),
		signedAt.Format("20060102"))
	for _, part := range []string{bucket.region, "s3", "aws4_request"} {
		key = sigv4.HMACSHA256(key, part)
	}
	want := hex.EncodeToString(sigv4.HMACSHA256(key, toSign))
	return hmac.Equal([]byte(want), []byte(signature))
}

// sentHeaders is the signed headers as the request sent them, so
// a header sent with another value than the one signed fails.
func sentHeaders(request *http.Request, names []string) string {
	var block strings.Builder
	for _, name := range names {
		value := request.Header.Get(name)
		if name == "host" {
			value = request.Host
		}
		block.WriteString(name + ":" + strings.TrimSpace(value) + "\n")
	}
	return block.String()
}

func sentPayloadHash(request *http.Request, names []string) string {
	if slices.Contains(names, "x-amz-content-sha256") {
		return request.Header.Get("x-amz-content-sha256")
	}
	return "UNSIGNED-PAYLOAD"
}

func (bucket *strictS3) put(
	response http.ResponseWriter, request *http.Request, presigned bool,
) {
	body, _ := io.ReadAll(request.Body)
	claimed := request.Header.Get("x-amz-content-sha256")
	if presigned && claimed != "" && claimed != "UNSIGNED-PAYLOAD" &&
		claimed != sigv4.HexSHA256(body) {
		http.Error(response, "XAmzContentSHA256Mismatch",
			http.StatusBadRequest)
		return
	}
	bucket.lock.Lock()
	defer bucket.lock.Unlock()
	bucket.objects[request.URL.Path] = strictObject{body,
		request.Header.Get("Content-Type"),
		request.Header.Get("Content-Encoding")}
}

func (bucket *strictS3) get(
	response http.ResponseWriter, request *http.Request, presigned bool,
) {
	bucket.lock.Lock()
	object, ok := bucket.objects[request.URL.Path]
	bucket.lock.Unlock()
	if !ok {
		http.NotFound(response, request)
		return
	}
	header := response.Header()
	if object.contentType != "" {
		header.Set("Content-Type", object.contentType)
	}
	if object.encoding != "" {
		header.Set("Content-Encoding", object.encoding)
	}
	query := request.URL.Query()
	if presigned && query.Has("response-content-type") {
		header.Set("Content-Type", query.Get("response-content-type"))
	}
	if presigned && query.Has("response-content-disposition") {
		header.Set("Content-Disposition",
			query.Get("response-content-disposition"))
	}
	response.Write(object.body)
}
