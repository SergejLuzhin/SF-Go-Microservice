package services

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/s3utils"
)

// objectWriter описывает сохранение объекта в S3.
type objectWriter interface {
	PutObject(context.Context, string, string, io.Reader, int64, minio.PutObjectOptions) (minio.UploadInfo, error)
}

// AuditObjectWriter сохраняет каждое событие в отдельный JSON-объект S3.
type AuditObjectWriter struct {
	client  objectWriter
	bucket  string
	random  io.Reader
	timeout time.Duration
}

// NewAuditObjectWriter создаёт обработчик с ограничением времени записи.
func NewAuditObjectWriter(client *minio.Client, bucket string) *AuditObjectWriter {
	return &AuditObjectWriter{client: client, bucket: bucket, random: rand.Reader, timeout: 2 * time.Second}
}

// Handle записывает событие с независимым случайным ключом и возвращает ошибку.
func (a *AuditObjectWriter) Handle(ctx context.Context, event Event) error {
	var id [16]byte
	if _, err := io.ReadFull(a.random, id[:]); err != nil {
		return fmt.Errorf("generate audit object key: %w", err)
	}
	data, err := json.Marshal(struct {
		Operation EventOperation `json:"operation"`
		UserID    int            `json:"user_id"`
	}{event.Operation, event.UserID})
	if err != nil {
		return fmt.Errorf("encode audit event: %w", err)
	}
	writeCtx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	_, err = a.client.PutObject(writeCtx, a.bucket, "audit/"+hex.EncodeToString(id[:])+".json", bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{ContentType: "application/json"})
	if err != nil {
		return fmt.Errorf("write audit object: %w", err)
	}
	return nil
}

// MinIOConfig содержит настройки соединения с S3-совместимым хранилищем.
type MinIOConfig struct {
	Endpoint  string
	Bucket    string
	TLS       bool
	AccessKey string
	SecretKey string
}

// LoadMinIOConfig читает настройки окружения; отсутствие всех переменных отключает интеграцию.
func LoadMinIOConfig() (MinIOConfig, bool, error) {
	names := []string{"MINIO_ENDPOINT", "MINIO_BUCKET", "MINIO_TLS", "MINIO_ACCESS_KEY", "MINIO_SECRET_KEY"}
	values := make([]string, len(names))
	present := 0
	for i, name := range names {
		value, ok := os.LookupEnv(name)
		if ok {
			present++
			values[i] = value
		}
	}
	if present == 0 {
		return MinIOConfig{}, false, nil
	}
	if present != len(names) {
		return MinIOConfig{}, false, errors.New("incomplete MinIO configuration")
	}
	if values[2] != "true" && values[2] != "false" {
		return MinIOConfig{}, false, errors.New("invalid MINIO_TLS")
	}
	config := MinIOConfig{Endpoint: values[0], Bucket: values[1], TLS: values[2] == "true", AccessKey: values[3], SecretKey: values[4]}
	if err := config.Validate(); err != nil {
		return MinIOConfig{}, false, err
	}
	return config, true, nil
}

// Validate проверяет адрес, имя bucket и наличие ключей, не раскрывая их значения.
func (c MinIOConfig) Validate() error {
	u, err := url.Parse("//" + c.Endpoint)
	if err != nil || u.Host != c.Endpoint || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(c.Endpoint, " \t\r\n/") {
		return errors.New("invalid MinIO endpoint")
	}
	if strings.Contains(c.Endpoint, ":") && u.Port() != "" {
		if _, err := net.LookupPort("tcp", u.Port()); err != nil {
			return errors.New("invalid MinIO endpoint port")
		}
	}
	if err := s3utils.CheckValidBucketNameStrict(c.Bucket); err != nil {
		return errors.New("invalid MinIO bucket")
	}
	if strings.TrimSpace(c.AccessKey) == "" || strings.TrimSpace(c.SecretKey) == "" {
		return errors.New("empty MinIO credentials")
	}
	return nil
}

// NewMinIOClient создаёт клиент без проверки сетевого соединения.
func NewMinIOClient(config MinIOConfig) (*minio.Client, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	client, err := minio.New(config.Endpoint, &minio.Options{Creds: credentials.NewStaticV4(config.AccessKey, config.SecretKey, ""), Secure: config.TLS})
	if err != nil {
		return nil, errors.New("invalid MinIO client configuration")
	}
	return client, nil
}

// bucketClient описывает операции подготовки bucket.
type bucketClient interface {
	BucketExists(context.Context, string) (bool, error)
	MakeBucket(context.Context, string, minio.MakeBucketOptions) error
}

// PrepareBucket проверяет bucket и создаёт отсутствующий с учётом гонки создания.
func PrepareBucket(ctx context.Context, client bucketClient, bucket string) error {
	exists, err := client.BucketExists(ctx, bucket)
	if err != nil {
		return fmt.Errorf("check MinIO bucket: %w", err)
	}
	if exists {
		return nil
	}
	if err := client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
		response := minio.ToErrorResponse(err)
		if response.Code == "BucketAlreadyOwnedByYou" {
			exists, checkErr := client.BucketExists(ctx, bucket)
			if checkErr == nil && exists {
				return nil
			}
		}
		return fmt.Errorf("create MinIO bucket: %w", err)
	}
	return nil
}
