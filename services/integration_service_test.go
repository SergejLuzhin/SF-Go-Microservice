package services

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
)

// fakeBucket имитирует проверку и создание bucket.
type fakeBucket struct {
	exists    []bool
	checkErr  error
	createErr error
	creates   int
}

// BucketExists возвращает последовательно заданные ответы.
func (f *fakeBucket) BucketExists(context.Context, string) (bool, error) {
	if f.checkErr != nil {
		return false, f.checkErr
	}
	value := f.exists[0]
	if len(f.exists) > 1 {
		f.exists = f.exists[1:]
	}
	return value, nil
}

// MakeBucket фиксирует попытку создания и возвращает заданную ошибку.
func (f *fakeBucket) MakeBucket(context.Context, string, minio.MakeBucketOptions) error {
	f.creates++
	return f.createErr
}

// TestMinIOConfig проверяет выключенный, полный и некорректные режимы конфигурации.
func TestMinIOConfig(t *testing.T) {
	names := []string{"MINIO_ENDPOINT", "MINIO_BUCKET", "MINIO_TLS", "MINIO_ACCESS_KEY", "MINIO_SECRET_KEY"}
	for _, name := range names {
		old, ok := os.LookupEnv(name)
		os.Unsetenv(name)
		t.Cleanup(func() {
			if ok {
				os.Setenv(name, old)
			} else {
				os.Unsetenv(name)
			}
		})
	}
	if _, enabled, err := LoadMinIOConfig(); enabled || err != nil {
		t.Fatalf("disabled: %v %v", enabled, err)
	}
	t.Setenv("MINIO_ENDPOINT", "localhost:9000")
	if _, _, err := LoadMinIOConfig(); err == nil {
		t.Fatal("partial config accepted")
	}
	t.Setenv("MINIO_BUCKET", "test-bucket")
	t.Setenv("MINIO_TLS", "false")
	t.Setenv("MINIO_ACCESS_KEY", "fake-access")
	t.Setenv("MINIO_SECRET_KEY", "fake-secret")
	config, enabled, err := LoadMinIOConfig()
	if err != nil || !enabled || config.Endpoint != "localhost:9000" || config.TLS {
		t.Fatalf("config: %#v %v %v", config, enabled, err)
	}
	if _, err := NewMinIOClient(config); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ key, value string }{
		{"MINIO_ENDPOINT", "http://localhost:9000"}, {"MINIO_ENDPOINT", "localhost/path"},
		{"MINIO_BUCKET", "INVALID"}, {"MINIO_TLS", "1"}, {"MINIO_ACCESS_KEY", ""}, {"MINIO_SECRET_KEY", " "},
	} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			_, _, err := LoadMinIOConfig()
			if err == nil || strings.Contains(err.Error(), "fake-secret") || strings.Contains(err.Error(), "fake-access") {
				t.Fatalf("error: %v", err)
			}
		})
	}
}

// TestPrepareBucket проверяет существующий bucket, создание, гонку и ошибки.
func TestPrepareBucket(t *testing.T) {
	failure := errors.New("failure")
	for _, tc := range []struct {
		client  *fakeBucket
		wantErr bool
		creates int
	}{
		{&fakeBucket{exists: []bool{true}}, false, 0},
		{&fakeBucket{exists: []bool{false}}, false, 1},
		{&fakeBucket{exists: []bool{false, true}, createErr: minio.ErrorResponse{Code: "BucketAlreadyOwnedByYou"}}, false, 1},
		{&fakeBucket{checkErr: failure}, true, 0},
		{&fakeBucket{exists: []bool{false}, createErr: failure}, true, 1},
	} {
		err := PrepareBucket(context.Background(), tc.client, "test-bucket")
		if (err != nil) != tc.wantErr || tc.client.creates != tc.creates {
			t.Fatalf("error %v creates %d", err, tc.client.creates)
		}
	}
}

// TestMinIOUnavailable проверяет ограниченную по времени ошибку соединения.
func TestMinIOUnavailable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	client, err := NewMinIOClient(MinIOConfig{Endpoint: addr, Bucket: "test-bucket", AccessKey: "fake-access", SecretKey: "fake-secret"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := PrepareBucket(ctx, client, "test-bucket"); err == nil {
		t.Fatal("unavailable server accepted")
	}
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	if err := PrepareBucket(cancelled, client, "test-bucket"); err == nil {
		t.Fatal("cancellation ignored")
	}
}

// TestMinIOTimeout проверяет прерывание запроса при неотвечающем сервере.
func TestMinIOTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	client, err := NewMinIOClient(MinIOConfig{Endpoint: listener.Addr().String(), Bucket: "test-bucket", AccessKey: "fake-access", SecretKey: "fake-secret"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := PrepareBucket(ctx, client, "test-bucket"); err == nil || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
	select {
	case conn := <-accepted:
		conn.Close()
	case <-time.After(time.Second):
		t.Fatal("no connection")
	}
}

// TestMinIOIntegration проверяет подготовку выделенного bucket при явном включении.
func TestMinIOIntegration(t *testing.T) {
	if os.Getenv("MINIO_INTEGRATION_TEST") != "1" {
		t.Skip("real MinIO test not enabled")
	}
	config, enabled, err := LoadMinIOConfig()
	if err != nil || !enabled {
		t.Fatalf("configuration missing or invalid: %v", err)
	}
	client, err := NewMinIOClient(config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exists, err := client.BucketExists(ctx, config.Bucket)
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("test bucket already exists; provide a fresh dedicated bucket")
	}
	for i := 0; i < 2; i++ {
		if err := PrepareBucket(ctx, client, config.Bucket); err != nil {
			t.Fatal(err)
		}
	}
}
