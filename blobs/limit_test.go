package blobs

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestPutKeepsALargeUploadOutOfMemory(t *testing.T) {
	const size = 24 << 20
	bucket, fake := fakeBucketStore(t, S3Config{})
	fake.discard = true
	dir, err := Dir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, store := range map[string]Store{"s3": bucket, "dir": dir} {
		var putErr error
		allocated := bytesAllocatedBy(func() {
			_, putErr = store.Put(context.Background(),
				io.LimitReader(zeroReader{}, size), "image/png")
		})
		if putErr != nil {
			t.Fatalf("%s: %v", name, putErr)
		}
		if allocated > 8<<20 {
			t.Errorf("%s: a %d MiB upload allocated %d MiB in Put",
				name, size>>20, allocated>>20)
		}
	}
}

func TestPutRefusesAnUploadOverTheLimit(t *testing.T) {
	const size = 64 << 20
	stores := testStores(t)
	bucket, fake := fakeBucketStore(t, S3Config{})
	stores["s3"] = bucket
	root := t.TempDir()
	dir, err := Dir(root)
	if err != nil {
		t.Fatal(err)
	}
	stores["dir"] = dir
	underSealed, err := Dir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stores["sealed"] = Sealed(underSealed, make([]byte, 32))
	for name, store := range stores {
		var putErr error
		allocated := bytesAllocatedBy(func() {
			_, putErr = store.Put(context.Background(),
				io.LimitReader(zeroReader{}, size), "image/png")
		})
		if !errors.Is(putErr, ErrTooLarge) {
			t.Errorf("%s: a %d MiB upload: %v, want ErrTooLarge",
				name, size>>20, putErr)
		}
		if allocated > 3*MaxSize {
			t.Errorf("%s: refusing a %d MiB upload allocated %d MiB",
				name, size>>20, allocated>>20)
		}
	}
	if fake.count() != 0 {
		t.Errorf("the bucket kept %d objects from refused uploads",
			fake.count())
	}
	left, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("Dir kept %d files from a refused upload", len(left))
	}
}

func TestSealedTakesThePlaintextThatFitsUnderTheLimit(t *testing.T) {
	dir, err := Dir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sealed := Sealed(dir, make([]byte, 32))
	_, err = sealed.Put(context.Background(),
		io.LimitReader(zeroReader{}, MaxSize-sealedOverhead), "image/png")
	if err != nil {
		t.Fatalf("the largest plaintext Sealed allows: %v", err)
	}
}

func TestS3MaxSizeSetsThePutLimit(t *testing.T) {
	bucket, _ := fakeBucketStore(t, S3Config{MaxSize: 10})
	ctx := context.Background()
	if _, err := bucket.Put(ctx, strings.NewReader("ten bytes!"),
		"text/plain"); err != nil {
		t.Fatalf("an upload at the limit: %v", err)
	}
	_, err := bucket.Put(ctx, strings.NewReader("eleven byte"), "text/plain")
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("an upload one byte over: %v, want ErrTooLarge", err)
	}
}
