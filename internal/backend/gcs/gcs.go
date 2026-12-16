// Package gcs stores a repository in a Google Cloud Storage bucket
// (cloud.google.com/go/storage). Credentials come from Application Default
// Credentials: `gcloud auth application-default login` or
// GOOGLE_APPLICATION_CREDENTIALS.
package gcs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"cloud.google.com/go/storage"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/iterator"

	"github.com/helloguille/backup-code/internal/backend"
)

type GCS struct {
	client *storage.Client
	bucket *storage.BucketHandle
	name   string
	prefix string
}

func Open(ctx context.Context, bucket, prefix string) (*GCS, error) {
	c, err := storage.NewClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("gcs: %w (run `gcloud auth application-default login`)", err)
	}
	return &GCS{client: c, bucket: c.Bucket(bucket), name: bucket, prefix: strings.Trim(prefix, "/")}, nil
}

func (b *GCS) Location() string { return "gs:" + b.name + "/" + b.prefix }

func (b *GCS) key(h backend.Handle) string { return path.Join(b.prefix, h.Path()) }

func (b *GCS) Save(ctx context.Context, h backend.Handle, data []byte) error {
	// DoesNotExist makes the write fail instead of overwriting: files are immutable.
	w := b.bucket.Object(b.key(h)).If(storage.Conditions{DoesNotExist: true}).NewWriter(ctx)
	w.ChunkSize = 0 // single request; packs are small
	w.ContentType = "application/octet-stream"
	if _, err := w.Write(data); err != nil {
		w.Close()
		return err
	}
	err := w.Close()
	var gerr *googleapi.Error
	if errors.As(err, &gerr) && gerr.Code == 412 {
		return nil // already there; content-addressed, so identical
	}
	return err
}

func (b *GCS) Load(ctx context.Context, h backend.Handle, length int, offset int64) ([]byte, error) {
	l := int64(length)
	if length == 0 {
		l = -1
	}
	r, err := b.bucket.Object(b.key(h)).NewRangeReader(ctx, offset, l)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil, fmt.Errorf("%s: %w", h, backend.ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

func (b *GCS) Remove(ctx context.Context, h backend.Handle) error {
	err := b.bucket.Object(b.key(h)).Delete(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil
	}
	return err
}

func (b *GCS) List(ctx context.Context, t backend.FileType, fn func(string, int64) error) error {
	prefix := path.Join(b.prefix, backend.Dir(t)) + "/"
	if t == backend.ConfigFile {
		prefix = path.Join(b.prefix, "config")
	}
	it := b.bucket.Objects(ctx, &storage.Query{Prefix: prefix})
	for {
		a, err := it.Next()
		if errors.Is(err, iterator.Done) {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Base(a.Name)
		if t == backend.ConfigFile && a.Name != prefix {
			continue
		}
		if err := fn(name, a.Size); err != nil {
			return err
		}
	}
}

func (b *GCS) Close() error { return b.client.Close() }
