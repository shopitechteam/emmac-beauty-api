package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
)

var ErrStorageUnavailable = errors.New("object storage is not configured")
var ErrUnsupportedContentType = errors.New("unsupported content type")

var imageTypes = map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp", "image/avif": "avif"}
var videoTypes = map[string]string{"video/mp4": "mp4", "video/webm": "webm", "video/quicktime": "mov"}

type SignedUpload struct {
	URL              string
	Key              string
	PublicURL        string
	ExpiresInSeconds int
	MaxBytes         int
	ContentType      string
}

type Storage struct{ cfg config.Config }

func NewStorage(cfg config.Config) Storage { return Storage{cfg: cfg} }

func (s Storage) PublicURL(key string) string {
	if key == "" {
		return ""
	}
	if strings.HasPrefix(key, "http://") || strings.HasPrefix(key, "https://") {
		return key
	}
	if s.cfg.PublicURL == "" {
		return ""
	}
	return s.cfg.PublicURL + "/" + strings.TrimLeft(key, "/")
}

func (s Storage) client() (*s3.Client, error) {
	if s.cfg.R2AccountID == "" || s.cfg.R2AccessKeyID == "" || s.cfg.R2SecretAccessKey == "" || s.cfg.R2Bucket == "" || s.cfg.PublicURL == "" {
		return nil, ErrStorageUnavailable
	}
	endpoint := "https://" + s.cfg.R2AccountID + ".r2.cloudflarestorage.com"
	cfg := aws.Config{Region: "auto", Credentials: credentials.NewStaticCredentialsProvider(s.cfg.R2AccessKeyID, s.cfg.R2SecretAccessKey, ""), BaseEndpoint: aws.String(endpoint)}
	return s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true }), nil
}

func (s Storage) Sign(ctx context.Context, folder, contentType string, review bool) (SignedUpload, error) {
	ext, ok := imageTypes[contentType]
	maxBytes := 8 * 1024 * 1024
	if !ok || review && contentType == "image/avif" {
		return SignedUpload{}, ErrUnsupportedContentType
	}
	client, err := s.client()
	if err != nil {
		return SignedUpload{}, err
	}
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return SignedUpload{}, err
	}
	key := folder + "/" + hex.EncodeToString(buffer) + "." + ext
	ttl := s.cfg.R2UploadTTL
	if ttl == 0 {
		ttl = 5 * time.Minute
	}
	result, err := s3.NewPresignClient(client).PresignPutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(s.cfg.R2Bucket), Key: aws.String(key), ContentType: aws.String(contentType)}, func(opts *s3.PresignOptions) { opts.Expires = ttl })
	if err != nil {
		return SignedUpload{}, err
	}
	return SignedUpload{URL: result.URL, Key: key, PublicURL: s.PublicURL(key), ExpiresInSeconds: int(ttl.Seconds()), MaxBytes: maxBytes, ContentType: contentType}, nil
}

func (s Storage) Uploaded(ctx context.Context, key string, video bool) bool {
	client, err := s.client()
	if err != nil || strings.Contains(key, "..") || strings.HasPrefix(key, "/") {
		return false
	}
	head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.cfg.R2Bucket), Key: aws.String(key)})
	if err != nil {
		return false
	}
	if video {
		_, valid := videoTypes[aws.ToString(head.ContentType)]
		return valid && aws.ToInt64(head.ContentLength) <= 120*1024*1024
	}
	_, valid := imageTypes[aws.ToString(head.ContentType)]
	return valid && aws.ToInt64(head.ContentLength) <= 8*1024*1024
}
