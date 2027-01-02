package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
)

// PrivatePhotos keeps customers' own photos. They live in a bucket of their
// own with no public address, and reach a browser only through the API, which
// checks whose they are. Never give out their keys.
type PrivatePhotos struct {
	client *s3.Client
	bucket string
}

// NewPrivatePhotos returns a store that answers ErrStorageUnavailable to
// everything when R2_PRIVATE_BUCKET is not set.
func NewPrivatePhotos(cfg config.Config) PrivatePhotos {
	if cfg.R2AccountID == "" || cfg.R2AccessKeyID == "" || cfg.R2SecretAccessKey == "" || cfg.R2PrivateBucket == "" {
		return PrivatePhotos{}
	}
	endpoint := cfg.R2Endpoint
	if endpoint == "" {
		endpoint = "https://" + cfg.R2AccountID + ".r2.cloudflarestorage.com"
	}
	return PrivatePhotos{bucket: cfg.R2PrivateBucket, client: s3.New(s3.Options{
		Region: "auto", BaseEndpoint: aws.String(endpoint), UsePathStyle: true,
		Credentials: credentials.NewStaticCredentialsProvider(cfg.R2AccessKeyID, cfg.R2SecretAccessKey, ""),
	})}
}

// Save stores a JPEG and returns its key.
func (p PrivatePhotos) Save(ctx context.Context, folder string, jpeg []byte) (string, error) {
	if p.client == nil {
		return "", ErrStorageUnavailable
	}
	name := make([]byte, 24)
	if _, err := rand.Read(name); err != nil {
		return "", err
	}
	key := folder + "/" + hex.EncodeToString(name) + ".jpg"
	_, err := p.client.PutObject(ctx, &s3.PutObjectInput{Bucket: &p.bucket, Key: &key, Body: bytes.NewReader(jpeg), ContentType: aws.String("image/jpeg")})
	return key, err
}

func (p PrivatePhotos) Read(ctx context.Context, key string) ([]byte, error) {
	if p.client == nil {
		return nil, ErrStorageUnavailable
	}
	object, err := p.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &p.bucket, Key: &key})
	if err != nil {
		return nil, err
	}
	defer object.Body.Close()
	return io.ReadAll(object.Body)
}

// Delete removes a photo; one that is already gone is not an error.
func (p PrivatePhotos) Delete(ctx context.Context, key string) error {
	if p.client == nil {
		return ErrStorageUnavailable
	}
	_, err := p.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &p.bucket, Key: &key})
	return err
}
