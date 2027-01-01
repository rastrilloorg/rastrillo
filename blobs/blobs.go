// Package blobs stores content-addressed bytes — design doc §5's blob
// layer, built on what the platform actually shipped: rows hold
// metadata (a Ref: hash, size, content type) while bytes live in a
// Store, keyed by their SHA-256. Content addressing is what keeps this
// simple — write-once means no state machine, no lease, and a re-upload
// of the same bytes is idempotent by construction (messenger's
// blobmirror insight: "the blobs table IS the journal").
//
// Three backends, one interface:
//
//   - S3 — the platform's object-storage primitive: the app's own
//     bucket, credentials delivered as CARLOS_STORE_* env vars
//     (S3FromEnv), a hand-rolled SigV4 signer (no SDK), and presigned
//     GET URLs and staged uploads minted locally, because the platform
//     deliberately ships no signing service. This is where blobs
//     belong.
//   - Dir — content-addressed files under a directory: dev and tests.
//   - Inline — a SQLite table, for small blobs only. The working rule,
//     stated everywhere and enforced nowhere: anything over InlineMax
//     (4 KiB) belongs in the object store, where bytes don't ride every
//     database page the row touches, don't bloat the WAL stream the
//     platform replicates, and can be served by presigned URL without
//     the app proxying them.
//
// E2EE apps wrap any backend in Sealed: bytes are sealed with
// rastrillo/crypto before they leave the process (§5), at the honest
// cost that the address is the ciphertext's hash and dedup happens per
// key.
package blobs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"amadan.net/rastrillo/rastrillo/crypto"
	"amadan.net/rastrillo/rastrillo/internal/sqliteonly"
	"amadan.net/rastrillo/rastrillo/migrate"
)

// InlineMax is the guidance threshold: blobs larger than this belong in
// the object store, not the database. A recommendation the docs and
// checks repeat, deliberately not a hard limit.
const InlineMax = 4 << 10

// Ref is what an app's row stores about a blob: everything except the
// bytes.
type Ref struct {
	Hash        string `json:"hash"` // hex SHA-256 of the stored bytes
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
}

// Store is the byte store. Implementations are content-addressed: Put
// hashes what it reads and stores under that key, so storing the same
// bytes twice yields the same Ref and one stored object. Two people's
// rows can therefore hold one blob, and Delete removes it for both. An
// app leaves a deleted row's blob, unless one lock covers the check that
// no row holds the hash with the Delete, and every uploader's Put with
// its row insert, or it counts references the same way.
type Store interface {
	Put(ctx context.Context, r io.Reader, contentType string) (Ref, error)
	Get(ctx context.Context, hash string) (io.ReadCloser, error)
	Delete(ctx context.Context, hash string) error
}

// ErrNotFound is a hash the store does not hold.
var ErrNotFound = errors.New("rastrillo/blobs: no such blob")

//go:embed migrations/*.sql
var migrationFS embed.FS

// Schema is Inline's migration set, applied with migrate.Apply
// alongside the app's own. It replaces the exported Migrations
// []string: the ledger records what ran, so these statements are no
// longer re-executed on every boot.
var Schema = declare(migrate.MustFromFS(migrationFS, "blobs"))

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func checkHash(hash string) error {
	if len(hash) != 64 {
		return fmt.Errorf("rastrillo/blobs: %q is not a hex SHA-256", hash)
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return fmt.Errorf("rastrillo/blobs: %q is not a hex SHA-256", hash)
	}
	return nil
}

// --- Inline: SQLite-backed, small blobs only ---

type inlineStore struct{ db *sql.DB }

// Inline stores blobs in the app database. For blobs at or under
// InlineMax; see the package doc for why bigger ones belong in the
// object store.
func Inline(db *sql.DB) Store {
	sqliteonly.Must(db, "blobs")
	return &inlineStore{db}
}

func (store *inlineStore) Put(
	ctx context.Context, body io.Reader, contentType string,
) (Ref, error) {
	data, err := readAtMost(body, MaxSize)
	if err != nil {
		return Ref{}, err
	}
	ref := Ref{Hash: hashOf(data), Size: int64(len(data)),
		ContentType: mediaType(contentType)}
	_, err = store.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO blobs (hash, content_type, size, data) `+
			`VALUES (?, ?, ?, ?)`,
		ref.Hash, ref.ContentType, ref.Size, data)
	return ref, err
}

func (s *inlineStore) Get(ctx context.Context, hash string) (io.ReadCloser, error) {
	if err := checkHash(hash); err != nil {
		return nil, err
	}
	var data []byte
	err := s.db.QueryRowContext(ctx, `SELECT data FROM blobs WHERE hash = ?`, hash).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return io.NopCloser(strings.NewReader(string(data))), nil
}

func (s *inlineStore) Delete(ctx context.Context, hash string) error {
	if err := checkHash(hash); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM blobs WHERE hash = ?`, hash)
	return err
}

// --- Dir: content-addressed files ---

type dirStore struct{ root string }

// Dir stores blobs as files under root — dev and tests. Writes are
// temp-file-and-rename so a reader never sees half a blob.
func Dir(root string) (Store, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	return &dirStore{root}, nil
}

func (s *dirStore) path(hash string) string { return filepath.Join(s.root, hash) }

func (store *dirStore) Put(
	_ context.Context, body io.Reader, contentType string,
) (Ref, error) {
	// Spooled into root itself, so the rename below never crosses a
	// filesystem and a reader never sees half a blob.
	upload, err := spool(store.root, body, MaxSize)
	if err != nil {
		return Ref{}, err
	}
	defer upload.discard()
	if err := upload.file.Close(); err != nil {
		return Ref{}, err
	}
	ref := Ref{Hash: upload.hash, Size: upload.size,
		ContentType: mediaType(contentType)}
	path := store.path(ref.Hash)
	if _, err := os.Stat(path); err == nil {
		return ref, nil // content-addressed: already stored
	}
	if err := os.Rename(upload.file.Name(), path); err != nil {
		return Ref{}, err
	}
	return ref, nil
}

func (s *dirStore) Get(_ context.Context, hash string) (io.ReadCloser, error) {
	if err := checkHash(hash); err != nil {
		return nil, err
	}
	f, err := os.Open(s.path(hash))
	if os.IsNotExist(err) {
		return nil, ErrNotFound
	}
	return f, err
}

func (s *dirStore) Delete(_ context.Context, hash string) error {
	if err := checkHash(hash); err != nil {
		return err
	}
	if err := os.Remove(s.path(hash)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// --- Sealed: encrypt-before-store over any backend ---

type sealedStore struct {
	next Store
	key  []byte
}

// Sealed wraps a Store so bytes are sealed (crypto.SealSym, AES-256-GCM
// under key) before Put hands them on, and opened after Get. The
// address becomes the ciphertext's hash — identical plaintexts stored
// under different IVs are different blobs — and Ref.Size is the sealed
// size; both are the honest cost of the server never holding plaintext.
// ContentType passes through as visible metadata: put "application/
// octet-stream" there if the type itself is sensitive.
func Sealed(next Store, key []byte) Store { return &sealedStore{next, key} }

func (store *sealedStore) Put(
	ctx context.Context, body io.Reader, contentType string,
) (Ref, error) {
	data, err := readAtMost(body, MaxSize-sealedOverhead)
	if err != nil {
		return Ref{}, err
	}
	sealed, err := crypto.SealSym(store.key, data)
	if err != nil {
		return Ref{}, err
	}
	return store.next.Put(ctx, bytes.NewReader(sealed), contentType)
}

// sealedOverhead is what SealSym adds, its IV and GCM tag, taken off
// the plaintext's limit so a sealed blob still fits under MaxSize.
const sealedOverhead = 12 + 16

func (s *sealedStore) Get(ctx context.Context, hash string) (io.ReadCloser, error) {
	rc, err := s.next.Get(ctx, hash)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	sealed, err := io.ReadAll(rc)
	if err != nil {
		return nil, err
	}
	plain, err := crypto.OpenSym(s.key, sealed)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(strings.NewReader(string(plain))), nil
}

func (s *sealedStore) Delete(ctx context.Context, hash string) error {
	return s.next.Delete(ctx, hash)
}
