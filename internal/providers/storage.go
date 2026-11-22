package providers

import (
	"bytes"
	"context"
	"io"
	"net/url"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// ObjectStorage — abstraksi penyimpanan file (Phase 6.15). Implementasi
// konkret di bawah pakai MinIO (lokal) yang API-compatible dengan
// S3 (produksi) — kode yang sama, tinggal ganti endpoint (ADR-008).
type ObjectStorage interface {
	Upload(ctx context.Context, bucket, objectKey string, data []byte, contentType string) error
	Download(ctx context.Context, bucket, objectKey string) ([]byte, error)
	// SignedURL — downloadName tidak kosong => browser mengunduh dengan nama itu.
	SignedURL(ctx context.Context, bucket, objectKey string, expiry time.Duration, downloadName string) (string, error)
}

type MinioStorage struct {
	client *minio.Client
}

func NewMinioStorage(endpoint, accessKey, secretKey string, useSSL bool) (*MinioStorage, error) {
	client, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(accessKey, secretKey, ""),
		Secure: useSSL,
	})
	if err != nil {
		return nil, err
	}
	return &MinioStorage{client: client}, nil
}

func (m *MinioStorage) Upload(ctx context.Context, bucket, objectKey string, data []byte, contentType string) error {
	exists, err := m.client.BucketExists(ctx, bucket)
	if err != nil {
		return err
	}
	if !exists {
		if err := m.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
			return err
		}
	}
	_, err = m.client.PutObject(ctx, bucket, objectKey, bytes.NewReader(data), int64(len(data)),
		minio.PutObjectOptions{ContentType: contentType})
	return err
}

func (m *MinioStorage) Download(ctx context.Context, bucket, objectKey string) ([]byte, error) {
	obj, err := m.client.GetObject(ctx, bucket, objectKey, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	defer obj.Close()
	return io.ReadAll(obj)
}

// SignedURL — URL berumur pendek (Phase 6.15/6.25), bukan URL publik permanen.
func (m *MinioStorage) SignedURL(ctx context.Context, bucket, objectKey string, expiry time.Duration, downloadName string) (string, error) {
	params := url.Values{}
	if downloadName != "" {
		params.Set("response-content-disposition", `attachment; filename="`+downloadName+`"`)
	}
	u, err := m.client.PresignedGetObject(ctx, bucket, objectKey, expiry, params)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}
