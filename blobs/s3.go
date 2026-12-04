package blobs

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"amadan.net/rastrillo/rastrillo/internal/sigv4"
)

// S3Config configures an S3 store. Bucket and Region are required;
// Endpoint is only for non-AWS backends (path-style addressing is used
// when it is set, virtual-hosted otherwise — the same convention the
// platform's own s3compat layer follows).
type S3Config struct {
	Bucket    string
	Region    string
	Endpoint  string // e.g. "https://minio.local:9000"; empty = AWS
	AccessKey string
	SecretKey string
	Prefix    string // key prefix inside the bucket; default "blobs/"
	HTTP      *http.Client
	// MaxSize is the most bytes one Put stores (default MaxSize). Put
	// spools to a temporary file, so a larger limit costs disk, not
	// memory.
	MaxSize int64
}

// S3 is a Store over one bucket, speaking the platform's delivered
// contract and nothing more: Put/Get/Delete with the delivered
// credentials against the delivered endpoint — no versioning, no SDK,
// and one conditional write, Put's If-None-Match. Presigned URLs are
// minted here (PresignGet/PresignUpload) because the platform
// deliberately ships no signing service.
type S3 struct {
	cfg S3Config
}

// NewS3 validates cfg and returns the store.
func NewS3(cfg S3Config) (*S3, error) {
	if cfg.Bucket == "" || cfg.Region == "" {
		return nil, fmt.Errorf("rastrillo/blobs: S3 needs Bucket and Region (got %q, %q)", cfg.Bucket, cfg.Region)
	}
	if cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, fmt.Errorf("rastrillo/blobs: S3 needs credentials")
	}
	if cfg.Prefix == "" {
		cfg.Prefix = "blobs/"
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 60 * time.Second}
	}
	if cfg.MaxSize <= 0 {
		cfg.MaxSize = MaxSize
	}
	return &S3{cfg}, nil
}

// S3FromEnv builds an S3 store from the platform's object-storage
// primitive env surface: CARLOS_STORE_{BUCKET, REGION, ENDPOINT,
// ACCESS_KEY, SECRET_KEY} — the vars `carlos store grant` materializes
// into the app's config env. No bucket configured (BUCKET unset) is not
// an error, it is the answer "this app has no store": (nil, nil), so
// callers can fall back to Inline or Dir without special-casing.
func S3FromEnv() (*S3, error) {
	bucket := os.Getenv("CARLOS_STORE_BUCKET")
	if bucket == "" {
		return nil, nil
	}
	return NewS3(S3Config{
		Bucket:    bucket,
		Region:    os.Getenv("CARLOS_STORE_REGION"),
		Endpoint:  os.Getenv("CARLOS_STORE_ENDPOINT"),
		AccessKey: os.Getenv("CARLOS_STORE_ACCESS_KEY"),
		SecretKey: os.Getenv("CARLOS_STORE_SECRET_KEY"),
	})
}

// baseURL returns scheme+host for requests, and the path prefix that
// addressing style puts before the key.
func (s *S3) baseURL() (host string, pathPrefix string) {
	if s.cfg.Endpoint != "" {
		return strings.TrimSuffix(s.cfg.Endpoint, "/"), "/" + s.cfg.Bucket
	}
	return "https://" + s.cfg.Bucket + ".s3." + s.cfg.Region + ".amazonaws.com", ""
}

func (s *S3) key(hash string) string { return s.cfg.Prefix + hash }

func (s *S3) newRequest(ctx context.Context, method, hash string, body []byte, contentType string) (*http.Request, error) {
	base, prefix := s.baseURL()
	u := base + prefix + "/" + s.key(hash)
	req, err := http.NewRequestWithContext(ctx, method, u, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	payloadHash := sigv4.EmptyPayloadHash
	if len(body) > 0 {
		payloadHash = sigv4.HexSHA256(body)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("x-amz-content-sha256", payloadHash)
	req.Header.Set("x-amz-date", time.Now().UTC().Format("20060102T150405Z"))
	sigv4.Sign(req, s.cfg.AccessKey, s.cfg.SecretKey, s.cfg.Region, "s3", time.Now())
	return req, nil
}

func (s *S3) Get(ctx context.Context, hash string) (io.ReadCloser, error) {
	if err := checkHash(hash); err != nil {
		return nil, err
	}
	req, err := s.newRequest(ctx, http.MethodGet, hash, nil, "")
	if err != nil {
		return nil, err
	}
	resp, err := s.cfg.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("rastrillo/blobs: s3 get: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, ErrNotFound
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, s3Error("get", resp)
	}
	return resp.Body, nil
}

func (s *S3) Delete(ctx context.Context, hash string) error {
	if err := checkHash(hash); err != nil {
		return err
	}
	req, err := s.newRequest(ctx, http.MethodDelete, hash, nil, "")
	if err != nil {
		return err
	}
	resp, err := s.cfg.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("rastrillo/blobs: s3 delete: %w", err)
	}
	defer resp.Body.Close()
	// Deleting what is not there is not an error — S3 answers 204 either way.
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNotFound {
		return s3Error("delete", resp)
	}
	return nil
}

func s3Error(op string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Errorf("rastrillo/blobs: s3 %s: %s: %s", op, resp.Status, strings.TrimSpace(string(body)))
}

// PresignGet mints a URL that downloads the blob directly from the
// bucket for ttl — the §5 "download straight to the bucket" path, bytes
// never proxied through the app process. The URL signs a
// Content-Disposition: attachment override, because an object stored
// by an older release kept its uploader's type, text/html included. It
// keeps such an object from opening as a page only where the backend
// sends the header (AWS documents it for 200, not 206) and the browser
// honours it; docs/site/reference/blobs.md says so.
func (s *S3) PresignGet(hash string, ttl time.Duration) (string, error) {
	if err := checkHash(hash); err != nil {
		return "", err
	}
	return s.presign(http.MethodGet, s.key(hash), asDownload, ttl)
}

// binding is what a presigned URL fixes besides its method and key:
// headers the request must send with exactly these values (lower-case
// names), and query parameters the bucket acts on.
type binding struct {
	header map[string]string
	query  url.Values
}

// asDownload asks the bucket to answer a presigned GET as a file to
// save. S3 applies response- overrides only to a signed request, and
// the signature covers them, so a link cannot drop them. The stored
// type is left alone: an <img> ignores the disposition but needs an
// SVG's own type.
var asDownload = binding{query: url.Values{
	"response-content-disposition": {"attachment"},
}}

// presign implements SigV4 query-parameter signing ("Authenticating
// Requests: Using Query Parameters"): credentials ride the query, host
// and bound's headers are signed, and the payload is UNSIGNED-PAYLOAD
// (the bytes aren't known when the URL is minted). Pinned against the
// official worked example in sigv4_test.go.
func (s *S3) presign(
	method, key string, bound binding, ttl time.Duration,
) (string, error) {
	base, prefix := s.baseURL()
	return presignURL(method, base+prefix+"/"+key, bound,
		s.cfg.Region, s.cfg.AccessKey, s.cfg.SecretKey, ttl, time.Now())
}

// presignURL signs one URL with query-parameter SigV4. Split from the
// store so the algorithm is pinnable against the official AWS worked
// example verbatim, legacy global host and all.
func presignURL(
	method, rawURL string, bound binding,
	region, accessKey, secretKey string, ttl time.Duration, now time.Time,
) (string, error) {
	address, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	amzDate := now.UTC().Format("20060102T150405Z")
	scope := now.UTC().Format("20060102") + "/" + region + "/s3/aws4_request"
	names, headers := signedHeaders(address.Host, bound.header)

	query := url.Values{}
	for name, values := range bound.query {
		query[name] = values
	}
	query.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	query.Set("X-Amz-Credential", accessKey+"/"+scope)
	query.Set("X-Amz-Date", amzDate)
	query.Set("X-Amz-Expires", strconv.Itoa(int(ttl.Seconds())))
	query.Set("X-Amz-SignedHeaders", names)

	canonical := method + "\n" +
		address.EscapedPath() + "\n" +
		sigv4.CanonicalQuery(query) + "\n" +
		headers + "\n" +
		names + "\n" +
		"UNSIGNED-PAYLOAD"

	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" +
		sigv4.HexSHA256([]byte(canonical))
	kSig := sigv4.HMACSHA256([]byte("AWS4"+secretKey), now.UTC().Format("20060102"))
	kSig = sigv4.HMACSHA256(kSig, region)
	kSig = sigv4.HMACSHA256(kSig, "s3")
	kSig = sigv4.HMACSHA256(kSig, "aws4_request")
	sig := hex.EncodeToString(sigv4.HMACSHA256(kSig, stringToSign))

	address.RawQuery = sigv4.CanonicalQuery(query) + "&X-Amz-Signature=" + sig
	return address.String(), nil
}

// signedHeaders is the SignedHeaders list and the canonical header
// block for host and header, both in the sorted order SigV4 requires.
func signedHeaders(host string, header map[string]string) (string, string) {
	values := map[string]string{"host": host}
	maps.Copy(values, header)
	names := slices.Sorted(maps.Keys(values))
	var block strings.Builder
	for _, name := range names {
		block.WriteString(name + ":" + strings.TrimSpace(values[name]) + "\n")
	}
	return strings.Join(names, ";"), block.String()
}
