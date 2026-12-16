// Package s3 stores a repository in any S3-compatible bucket: AWS S3,
// Backblaze B2, Cloudflare R2, Hetzner Object Storage, MinIO
// (github.com/minio/minio-go). Credentials come from the env vars named in the
// config, then AWS_ACCESS_KEY_ID/AWS_SECRET_ACCESS_KEY, then ~/.aws/credentials.
package s3

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/helloguille/backup-code/internal/backend"
)

type Options struct {
	Endpoint, Bucket, Prefix, Region, Profile string
	AccessKeyEnv, SecretKeyEnv                string
	Insecure                                  bool
}

type S3 struct {
	client *minio.Client
	o      Options
}

func Open(ctx context.Context, o Options, create bool) (*S3, error) {
	var creds *credentials.Credentials
	if o.AccessKeyEnv != "" {
		ak, sk := os.Getenv(o.AccessKeyEnv), os.Getenv(o.SecretKeyEnv)
		if ak == "" || sk == "" {
			return nil, fmt.Errorf("s3: set %s and %s", o.AccessKeyEnv, o.SecretKeyEnv)
		}
		creds = credentials.NewStaticV4(ak, sk, "")
	} else {
		creds = credentials.NewChainCredentials([]credentials.Provider{
			&credentials.EnvAWS{},
			&credentials.FileAWSCredentials{Profile: o.Profile},
		})
	}
	c, err := minio.New(o.Endpoint, &minio.Options{Creds: creds, Secure: !o.Insecure, Region: o.Region})
	if err != nil {
		return nil, fmt.Errorf("s3: %w", err)
	}
	o.Prefix = strings.Trim(o.Prefix, "/")
	b := &S3{client: c, o: o}
	ok, err := c.BucketExists(ctx, o.Bucket)
	if err != nil {
		return nil, fmt.Errorf("s3: %w", err)
	}
	if !ok {
		if !create {
			return nil, fmt.Errorf("s3: bucket %q does not exist", o.Bucket)
		}
		if err := c.MakeBucket(ctx, o.Bucket, minio.MakeBucketOptions{Region: o.Region}); err != nil {
			return nil, fmt.Errorf("s3: creating bucket: %w", err)
		}
	}
	return b, nil
}

func (b *S3) Location() string { return "s3:" + b.o.Endpoint + "/" + b.o.Bucket + "/" + b.o.Prefix }

func (b *S3) key(h backend.Handle) string { return path.Join(b.o.Prefix, h.Path()) }

func (b *S3) Save(ctx context.Context, h backend.Handle, data []byte) error {
	_, err := b.client.PutObject(ctx, b.o.Bucket, b.key(h), bytes.NewReader(data), int64(len(data)),
		minio.PutObjectOptions{ContentType: "application/octet-stream"})
	return err
}

func (b *S3) Load(ctx context.Context, h backend.Handle, length int, offset int64) ([]byte, error) {
	opts := minio.GetObjectOptions{}
	if length > 0 {
		if err := opts.SetRange(offset, offset+int64(length)-1); err != nil {
			return nil, err
		}
	} else if offset > 0 {
		if err := opts.SetRange(offset, 0); err != nil {
			return nil, err
		}
	}
	obj, err := b.client.GetObject(ctx, b.o.Bucket, b.key(h), opts)
	if err != nil {
		return nil, err
	}
	defer obj.Close()
	data, err := io.ReadAll(obj)
	if err != nil {
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return nil, fmt.Errorf("%s: %w", h, backend.ErrNotFound)
		}
		return nil, err
	}
	return data, nil
}

func (b *S3) Remove(ctx context.Context, h backend.Handle) error {
	return b.client.RemoveObject(ctx, b.o.Bucket, b.key(h), minio.RemoveObjectOptions{})
}

func (b *S3) List(ctx context.Context, t backend.FileType, fn func(string, int64) error) error {
	prefix := path.Join(b.o.Prefix, backend.Dir(t)) + "/"
	if t == backend.ConfigFile {
		prefix = path.Join(b.o.Prefix, "config")
	}
	for obj := range b.client.ListObjects(ctx, b.o.Bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if obj.Err != nil {
			return obj.Err
		}
		if t == backend.ConfigFile && obj.Key != prefix {
			continue
		}
		if err := fn(path.Base(obj.Key), obj.Size); err != nil {
			return err
		}
	}
	return nil
}

func (b *S3) Close() error { return nil }
