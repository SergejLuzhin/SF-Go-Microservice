package main

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

// TestRunMinIOFailure проверяет ошибку старта, закрытие адреса и отсутствие секретов.
func TestRunMinIOFailure(t *testing.T) {
	minioListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	minioAddr := minioListener.Addr().String()
	minioListener.Close()
	httpListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	httpAddr := httpListener.Addr().String()
	httpListener.Close()
	t.Setenv("MINIO_ENDPOINT", minioAddr)
	t.Setenv("MINIO_BUCKET", "test-bucket")
	t.Setenv("MINIO_TLS", "false")
	t.Setenv("MINIO_ACCESS_KEY", "fake-access-key")
	t.Setenv("MINIO_SECRET_KEY", "fake-secret-key")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	err = run(ctx, httpAddr)
	if err == nil || strings.Contains(err.Error(), "fake-access-key") || strings.Contains(err.Error(), "fake-secret-key") {
		t.Fatalf("run error: %v", err)
	}
	reopened, err := net.Listen("tcp", httpAddr)
	if err != nil {
		t.Fatalf("listener not released: %v", err)
	}
	reopened.Close()
}
