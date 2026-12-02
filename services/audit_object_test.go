package services

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
)

// fakeObjectWriter сохраняет вызовы записи и позволяет имитировать ошибки.
type fakeObjectWriter struct {
	mu      sync.Mutex
	objects map[string][]byte
	err     error
	wait    bool
}

// TestAuditObjectNetworkTimeout проверяет таймаут записи в неотвечающий S3 endpoint.
func TestAuditObjectNetworkTimeout(t *testing.T) {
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
	writer := NewAuditObjectWriter(client, "test-bucket")
	writer.timeout = 200 * time.Millisecond
	err = writer.Handle(context.Background(), Event{Operation: EventCreate, UserID: 1})
	if err == nil {
		t.Fatal("unresponsive S3 write succeeded")
	}
	select {
	case conn := <-accepted:
		conn.Close()
	case <-time.After(time.Second):
		t.Fatal("connection not accepted")
	}
}

// PutObject проверяет параметры и сохраняет содержимое либо возвращает ошибку.
func (f *fakeObjectWriter) PutObject(ctx context.Context, bucket, key string, reader io.Reader, size int64, opts minio.PutObjectOptions) (minio.UploadInfo, error) {
	if f.wait {
		<-ctx.Done()
		return minio.UploadInfo{}, ctx.Err()
	}
	if f.err != nil {
		return minio.UploadInfo{}, f.err
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return minio.UploadInfo{}, err
	}
	if bucket != "test-bucket" || !strings.HasPrefix(key, "audit/") || !strings.HasSuffix(key, ".json") || int64(len(data)) != size || opts.ContentType != "application/json" {
		return minio.UploadInfo{}, errors.New("invalid object parameters")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = data
	return minio.UploadInfo{}, nil
}

// TestAuditObjectWriter проверяет JSON, уникальность ключей и конкурентную запись.
func TestAuditObjectWriter(t *testing.T) {
	fake := &fakeObjectWriter{objects: make(map[string][]byte)}
	writer := &AuditObjectWriter{client: fake, bucket: "test-bucket", random: safeRandomReader{}, timeout: time.Second}
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := writer.Handle(context.Background(), Event{Operation: EventCreate, UserID: 7}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(fake.objects) != 100 {
		t.Fatalf("objects: %d", len(fake.objects))
	}
	for _, data := range fake.objects {
		var body map[string]any
		if json.Unmarshal(data, &body) != nil || len(body) != 2 || body["operation"] != "CREATE" || body["user_id"] != float64(7) {
			t.Fatalf("body %s", data)
		}
	}
}

// safeRandomReader возвращает независимые случайные байты для тестовых ключей.
type safeRandomReader struct{}

// Read получает случайные байты из системного генератора.
func (safeRandomReader) Read(p []byte) (int, error) { return rand.Read(p) }

// TestAuditObjectErrors проверяет отказ генератора, S3 и ограничение времени.
func TestAuditObjectErrors(t *testing.T) {
	fake := &fakeObjectWriter{objects: make(map[string][]byte)}
	writer := &AuditObjectWriter{client: fake, bucket: "test-bucket", random: bytes.NewReader(nil), timeout: 20 * time.Millisecond}
	if err := writer.Handle(context.Background(), Event{EventCreate, 1}); err == nil {
		t.Fatal("random failure ignored")
	}
	writer.random = safeRandomReader{}
	fake.err = errors.New("put failed")
	if err := writer.Handle(context.Background(), Event{EventCreate, 1}); err == nil {
		t.Fatal("put failure ignored")
	}
	fake.err = nil
	fake.wait = true
	if err := writer.Handle(context.Background(), Event{EventCreate, 1}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := writer.Handle(ctx, Event{EventCreate, 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel %v", err)
	}
}

// TestAuditObjectQueueStop проверяет отмену зависшей записи и повторное завершение очереди.
func TestAuditObjectQueueStop(t *testing.T) {
	started := make(chan struct{})
	client := &blockingObjectWriter{started: started}
	writer := &AuditObjectWriter{client: client, bucket: "test-bucket", random: safeRandomReader{}, timeout: time.Second}
	q, err := NewEventQueue(2, 1, writer.Handle, func(context.Context, Event, error) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.Stop(context.Background()) })
	if err := q.Enqueue(Event{EventCreate, 1}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("write did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := q.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stop: %v", err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if err := q.Stop(ctx2); err != nil {
		t.Fatal(err)
	}
}

// blockingObjectWriter ожидает отмены контекста записи.
type blockingObjectWriter struct{ started chan struct{} }

// PutObject сообщает о начале записи и ожидает отмены.
func (w *blockingObjectWriter) PutObject(ctx context.Context, _ string, _ string, _ io.Reader, _ int64, _ minio.PutObjectOptions) (minio.UploadInfo, error) {
	close(w.started)
	<-ctx.Done()
	return minio.UploadInfo{}, ctx.Err()
}
