# 🤖 blobs

`amadan.net/rastrillo/rastrillo/blobs`

Content-addressed bytes. Rows hold metadata — a `Ref`: hash, size,
content type — while the bytes live in a `Store` keyed by their SHA-256.

Content addressing keeps this simple. Write-once means no state machine
and no lease, and re-uploading the same bytes is idempotent by
construction.

## Store

```go
type Store interface {
	Put(ctx context.Context, r io.Reader, contentType string) (Ref, error)
	Get(ctx context.Context, hash string) (io.ReadCloser, error)
	Delete(ctx context.Context, hash string) error
}
```

There are three backends behind it.

### S3

```go
func S3FromEnv() (*S3, error)
func NewS3(cfg S3Config) (*S3, error)
```

The platform's object-storage primitive: your own bucket, with
credentials delivered as `CARLOS_STORE_*` environment variables. This is
where blobs belong.

`S3.Get`, `S3.Put` and `S3.Delete` are the store operations. `Put`
writes only if the key is new, so the first upload of some bytes
stays the object and a later upload of the same bytes cannot change
it. When the key already exists, `Put` reads the object back and
replaces it if its bytes or its label are wrong, or if it carries a
`Content-Encoding`. The bucket labels an object with its type only when
the bytes match a type that a browser can display without running code
(images, plain text, audio or video). Otherwise it uses
`application/octet-stream`, which an `<img>` on a presigned GET then
sees. `S3.PresignGet` and `S3.PresignUpload` mint presigned URLs
locally, since the platform ships no signing service, so a browser can
upload or download without your app proxying the bytes.

The SigV4 signer is hand-rolled, with no AWS SDK dependency, and pinned
against the official AWS test vectors.

### Presigned uploads

```go
func (s *S3) PresignUpload(size int64, ttl time.Duration) (Upload, error)
func (s *S3) CommitUpload(ctx context.Context, upload Upload, contentType string) (Ref, error)

type Upload struct {
	ID   string
	URL  string
	Size int64
}

var ErrUploadSize = errors.New("rastrillo/blobs: upload size does not match the size signed by PresignUpload; ...")
```

A browser uploads straight to the bucket in three steps:

1. Your app checks the file's size and calls `PresignUpload` with it.
   Keep the `Upload` with the person who requested it, and send them
   the `URL`. A size over the store's `MaxSize` (32 MiB unless
   `S3Config.MaxSize` raises it) is `ErrTooLarge`, as it is for `Put`.
2. The browser PUTs exactly `Size` bytes to the `URL`. The URL is
   signed for that length, so the bucket refuses any other.
3. The browser tells your app the upload is done. Your app calls
   `CommitUpload` with that person's `Upload` and saves the `Ref` it
   returns in the row.

The URL points at a staged object under `uploads/`, never at a blob.
`CommitUpload` reads the staged object, stores it with `Put` under the
hash of its bytes, and deletes it. Whatever the person holding the URL
sends, they can only change their own upload. The browser's upload
skips your app, but the commit does not: your app reads the bytes from
the bucket and writes them back once, so give it the bandwidth and
time for your largest file.

Commit an upload only for the person it was made for: anyone who has
its ID can commit it. `CommitUpload` returns `ErrNotFound` when nothing
was uploaded or the upload was already committed, and `ErrUploadSize`
when the bytes are not `Size` long. A missing object is `ErrNotFound`
only if the store's credentials may list the bucket; without that, S3
answers 403 and you get an error. If saving the row fails after a
commit, the upload is gone: ask for the file again.

Uploads nobody commits stay in the bucket. Add a lifecycle rule that
deletes objects under your prefix's `uploads/` after a day, once you
have checked that nothing else is stored there.

Upgrading from `PresignPut`: URLs it minted still work until they
expire. Wait out the longest TTL you used, or rotate the bucket's
credentials, before you trust that no one can write a blob's key. Then
check the objects already stored, as the next section says.

### Checking stored objects after `PresignPut`

Whoever held a `PresignPut` URL could write any bytes to the blob it
named until the URL expired. If your app handed them out, check every
object under your prefix once the last one has expired:

1. List the keys under your prefix with your bucket's own tools. A
   blob's key is the prefix and then the 64-character hex SHA-256 of
   its bytes; skip `uploads/`, which holds staged uploads.
2. Download each object as stored, without decoding any
   `Content-Encoding` (for example with `aws s3api get-object`), and
   compute the SHA-256 of the file. Don't read through `S3.Get` for
   this: Go's HTTP client may decode a gzip object first, so you would
   hash other bytes.
3. Compare that hash with the key. An object whose bytes hash to
   something else, or that carries a `Content-Encoding`, was not
   written by `Put`. Move it out of the prefix, keep it for
   investigation, and treat the rows that point at it as holding
   unknown content.

### Presigned downloads

```go
func (s *S3) PresignGet(hash string, ttl time.Duration) (string, error)
```

The URL is signed with `response-content-disposition=attachment`, so a
link cannot drop it. AWS documents that S3 then answers a full (200)
GET with `Content-Disposition: attachment`, and a browser that honours
it saves the file instead of showing it. The object keeps the type it
was stored with, so an `<img>` or `<video>` on your page still shows
it.

We have not confirmed whether every backend sends the header on a
partial (206) answer to a `Range` request or whether every browser
honours it. An object an older release stored as `text/html` or SVG
could still open as a page if either condition fails. To avoid that
risk, serve such blobs from your app with `Serve`.

### Dir

```go
func Dir(root string) (Store, error)
```

Content-addressed files under a directory. For development and tests.

### Inline

```go
func Inline(db *sql.DB) Store
```

A SQLite table, for small blobs only.

`InlineMax` is 4 KiB. It is a working rule: stated everywhere, enforced
nowhere. Anything larger belongs in the object store, where bytes do not
ride every database page the row touches, do not bloat the WAL stream
the platform replicates, and can be served by presigned URL.

`blobs.Schema` is the migration set for the inline table.

## Sealed

```go
func Sealed(store Store, key []byte) Store
```

Wraps any backend so bytes are sealed with
[`crypto`](/docs/reference/crypto) before they leave the process.

Two costs come with that, and both are inherent. The address becomes the
ciphertext's hash, so dedup happens per key instead of globally: two
users storing identical bytes store them twice.

## Ref and ErrNotFound

```go
type Ref struct {
	Hash        string // hex SHA-256 of the stored bytes
	Size        int64
	ContentType string
}

var ErrNotFound = errors.New("rastrillo/blobs: no such blob")
```

A `Ref` is what your row stores — the hash is the address, and it is the
hex SHA-256 of the stored bytes.

**Blobs are shared.** Two rows that store the same bytes, even two
people's, hold one object, and `Delete` removes it for both. When you
delete a row, leave its blob. Checking your tables first is not
enough: between the check and `Delete`, another request can upload the
same bytes and save a row that holds them.

Delete a blob only when one lock covers both sides. On the delete side:
the check that no other row holds the hash, the row delete and
`Delete` itself. On the upload side: the uploader's `Put` and the
insert of its row, together. Or keep a reference count for each hash
under the same rule. Without the upload side, a delete can run after
another request's `Put` has stored the bytes and before its row
exists.

`Put` takes an `io.Reader` and `Get` returns an `io.ReadCloser`, and
**you must close what `Get` returns.** `S3` and `Dir` copy an upload
to a temporary file while they hash it, so a large upload costs disk,
not memory. `Inline` and `Sealed` hold the whole blob in memory, so
keep them for small ones.

## Size limit

```go
const MaxSize = 32 << 20

var ErrTooLarge = errors.New("rastrillo/blobs: the upload is over the store's size limit ...")
```

Every `Put` stops reading at its limit and returns `ErrTooLarge`;
answer it with 413. The limit is `MaxSize`, 32 MiB, except on `S3`,
where `S3Config.MaxSize` sets it. Under `Sealed` the plaintext limit is
28 bytes less, the IV and tag that sealing adds.

`ErrNotFound` is what every backend returns for a missing hash, so a
caller can handle a miss without knowing which backend it is talking
to.

`Put` records the content type in one spelling: lower case, with only
a `charset` parameter kept, and `application/octet-stream` for a type
that does not parse.

## Serve

```go
func Serve(w http.ResponseWriter, r *http.Request, source Source, ref Ref) error

type Source interface {
	Get(ctx context.Context, hash string) (io.ReadCloser, error)
}
```

Send a blob from your app with `Serve`, never by copying `Get` to the
response with `ref.ContentType` as its type. The uploader chose that
type, and a `text/html` or `image/svg+xml` upload served as itself is
a page on your origin that runs their script.

`Serve` sends images, plain text, audio and video as their own type, so
an `<img>` can show them, but only if Go's `http.DetectContentType`
identifies the blob as that type. The declared type comes from the
uploader. Go recognises an MP3 only by its ID3 tag, so an MP3 without
one downloads. Every other blob, PDF included, goes as
`application/octet-stream` with `Content-Disposition: attachment`. Every
answer carries `X-Content-Type-Options: nosniff` and a
`Content-Security-Policy` with `sandbox`.

An error from `Get` comes back with nothing written: answer
`ErrNotFound` with 404. An error copying the bytes comes after the
response has started.
