package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"example.com/go-project/models"
	"example.com/go-project/services"
	"github.com/minio/minio-go/v7"
)

// TestMinIOAuditHTTP проверяет объекты аудита после реальных HTTP-операций.
func TestMinIOAuditHTTP(t *testing.T) {
	if os.Getenv("MINIO_INTEGRATION_TEST") != "1" {
		t.Skip("real MinIO test not enabled")
	}
	config, enabled, err := services.LoadMinIOConfig()
	if err != nil || !enabled {
		t.Fatalf("config: %v", err)
	}
	client, err := services.NewMinIOClient(config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := services.PrepareBucket(ctx, client, config.Bucket); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	runCtx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(runCtx, addr) }()
	waited := false
	t.Cleanup(func() {
		stop()
		if waited {
			return
		}
		select {
		case <-done:
		case <-time.After(7 * time.Second):
			t.Error("server did not stop")
		}
	})
	var response *http.Response
	for {
		response, err = http.Post("http://"+addr+"/api/users", "application/json", strings.NewReader(`{"name":"Name","email":"a@b.co"}`))
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var user models.User
	if response.StatusCode != 201 || json.NewDecoder(response.Body).Decode(&user) != nil || user.ID <= 0 {
		t.Fatalf("create status %d", response.StatusCode)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	for _, path := range []string{"/api/users", "/api/users/99999"} {
		resp, err := http.Get("http://" + addr + path)
		if err != nil {
			t.Fatal(err)
		}
		want := 200
		if strings.HasSuffix(path, "99999") {
			want = 404
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("GET %s: %d", path, resp.StatusCode)
		}
	}
	path := fmt.Sprintf("http://%s/api/users/%d", addr, user.ID)
	for _, request := range []struct {
		method, body string
		status       int
	}{{"GET", "", 200}, {"PUT", `{"name":"Next","email":"c@b.co"}`, 200}, {"DELETE", "", 204}} {
		req, _ := http.NewRequest(request.method, path, strings.NewReader(request.body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != request.status {
			t.Fatalf("%s status %d", request.method, resp.StatusCode)
		}
	}
	stop()
	select {
	case err := <-done:
		waited = true
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("server shutdown timeout")
	}
	seen := map[string]bool{}
	for object := range client.ListObjects(ctx, config.Bucket, minio.ListObjectsOptions{Prefix: "audit/", Recursive: true}) {
		if object.Err != nil {
			t.Fatal(object.Err)
		}
		obj, err := client.GetObject(ctx, config.Bucket, object.Key, minio.GetObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		info, err := obj.Stat()
		if err != nil || info.ContentType != "application/json" {
			t.Fatalf("stat %v content type %s", err, info.ContentType)
		}
		var event map[string]any
		if err := json.NewDecoder(obj).Decode(&event); err != nil {
			t.Fatal(err)
		}
		obj.Close()
		operation, ok := event["operation"].(string)
		if !ok || len(event) != 2 || event["user_id"] != float64(user.ID) || seen[operation] {
			t.Fatalf("event %#v", event)
		}
		seen[operation] = true
	}
	for _, op := range []string{"CREATE", "READ", "UPDATE", "DELETE"} {
		if !seen[op] {
			t.Fatalf("missing %s: %v", op, seen)
		}
	}
	if len(seen) != 4 {
		t.Fatalf("unexpected events: %v", seen)
	}
}
