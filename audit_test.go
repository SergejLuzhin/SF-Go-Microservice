package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/go-project/models"
	"example.com/go-project/services"
)

// TestAuditHTTP проверяет события успешного CRUD и отсутствие событий ошибок и списка.
func TestAuditHTTP(t *testing.T) {
	var mu sync.Mutex
	var events []services.Event
	queue, err := services.NewEventQueue(32, 2, func(_ context.Context, event services.Event) error {
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		return nil
	}, func(context.Context, services.Event, error) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { queue.Stop(context.Background()) })
	router := newRouterWithAudit(queue)
	send := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	w := send("POST", "/api/users", `{"id":999,"name":"Name","email":"a@b.co"}`)
	var user models.User
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &user) != nil || user.ID == 999 || user.ID <= 0 {
		t.Fatalf("create %d %s", w.Code, w.Body.String())
	}
	path := fmt.Sprintf("/api/users/%d", user.ID)
	for _, request := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/api/users", "", 200}, {"GET", path, "", 200},
		{"PUT", path, `{"name":"Next","email":"c@b.co"}`, 200},
		{"POST", "/api/users", `{"name":"Bad","email":"c@b.co"}`, 409},
		{"PUT", path, "{}", 400}, {"GET", "/api/users/999", "", 404},
		{"GET", "/api/users/invalid", "", 400}, {"PUT", "/api/users/999", `{"name":"Name","email":"z@b.co"}`, 404},
		{"DELETE", path, "", 204}, {"DELETE", path, "", 404},
		{"POST", "/api/users", "{", 400}, {"PATCH", path, "", 405},
	} {
		if response := send(request.method, request.path, request.body); response.Code != request.status {
			t.Fatalf("%s %s: %d", request.method, request.path, response.Code)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := queue.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	counts := make(map[services.EventOperation]int)
	for _, event := range events {
		if event.UserID != user.ID {
			t.Fatalf("event %#v", event)
		}
		counts[event.Operation]++
	}
	for _, op := range []services.EventOperation{services.EventCreate, services.EventRead, services.EventUpdate, services.EventDelete} {
		if counts[op] != 1 {
			t.Fatalf("events %#v", events)
		}
	}
	if len(events) != 4 {
		t.Fatalf("events %#v", events)
	}
}

// TestAuditShutdownTimeoutAndServeError проверяет совместное сохранение ошибок и закрытие очереди.
func TestAuditShutdownTimeoutAndServeError(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	q, err := services.NewEventQueue(2, 1, func(context.Context, services.Event) error {
		close(started)
		<-release
		return nil
	}, func(context.Context, services.Event, error) {})
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(func() { unblock(); q.Stop(context.Background()) })
	if err := q.Enqueue(services.Event{Operation: services.EventCreate, UserID: 1}); err != nil {
		t.Fatal(err)
	}
	<-started
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener.Close()
	err = serveWithAudit(context.Background(), &http.Server{}, listener, q, 20*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, net.ErrClosed) {
		t.Fatalf("combined error: %v", err)
	}
	if err := q.Enqueue(services.Event{Operation: services.EventCreate, UserID: 2}); !errors.Is(err, services.ErrQueueClosed) {
		t.Fatalf("enqueue after shutdown: %v", err)
	}
	unblock()
	if err := q.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// TestAuditConcurrentStop проверяет HTTP-запросы одновременно с остановкой очереди.
func TestAuditConcurrentStop(t *testing.T) {
	q, err := services.NewEventQueue(100, 2, func(context.Context, services.Event) error { return nil }, func(context.Context, services.Event, error) {})
	if err != nil {
		t.Fatal(err)
	}
	router := newRouterWithAudit(q)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			w := httptest.NewRecorder()
			body := fmt.Sprintf(`{"name":"Name","email":"u%d@b.co"}`, i)
			router.ServeHTTP(w, httptest.NewRequest("POST", "/api/users", strings.NewReader(body)))
			if w.Code != 201 {
				t.Errorf("status %d", w.Code)
			}
		}(i)
	}
	wg.Add(1)
	go func() { defer wg.Done(); <-start; q.Stop(context.Background()) }()
	close(start)
	wg.Wait()
}

// TestAuditConcurrentCRUDStop проверяет полные параллельные CRUD-циклы при остановке очереди.
func TestAuditConcurrentCRUDStop(t *testing.T) {
	const count = 12
	var diagnostics bytes.Buffer
	previousOutput := log.Writer()
	log.SetOutput(&diagnostics)
	t.Cleanup(func() { log.SetOutput(previousOutput) })
	var mu sync.Mutex
	var processed []services.Event
	workerStarted := make(chan struct{})
	releaseWorker := make(chan struct{})
	var workerOnce sync.Once
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseWorker) }) }
	t.Cleanup(release)
	queue, err := services.NewEventQueue(256, 2, func(_ context.Context, event services.Event) error {
		workerOnce.Do(func() { close(workerStarted) })
		<-releaseWorker
		mu.Lock()
		processed = append(processed, event)
		mu.Unlock()
		return nil
	}, func(context.Context, services.Event, error) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		release()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = queue.Stop(ctx)
	})
	router := newRouterWithAudit(queue)
	ready := make(chan struct{}, count)
	userIDs := make(chan int, count)
	resume := make(chan struct{})
	var resumeOnce sync.Once
	unblock := func() { resumeOnce.Do(func() { close(resume) }) }
	t.Cleanup(unblock)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			send := func(method, path, body string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
				return w
			}
			body := fmt.Sprintf(`{"name":"Name","email":"parallel%d@example.com"}`, i)
			response := send("POST", "/api/users", body)
			var user models.User
			if response.Code != 201 || json.Unmarshal(response.Body.Bytes(), &user) != nil || user.ID <= 0 {
				t.Errorf("create: %d %s", response.Code, response.Body.String())
				ready <- struct{}{}
				return
			}
			path := fmt.Sprintf("/api/users/%d", user.ID)
			userIDs <- user.ID
			ready <- struct{}{}
			<-resume
			if response = send("GET", path, ""); response.Code != 200 {
				t.Errorf("get: %d", response.Code)
			}
			body = fmt.Sprintf(`{"name":"Updated","email":"updated%d@example.com"}`, i)
			response = send("PUT", path, body)
			var updated models.User
			if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &updated) != nil || updated.ID != user.ID {
				t.Errorf("update: %d %s", response.Code, response.Body.String())
			}
			if response = send("DELETE", path, ""); response.Code != 204 {
				t.Errorf("delete: %d", response.Code)
			}
			if response = send("GET", path, ""); response.Code != 404 {
				t.Errorf("deleted get: %d", response.Code)
			}
		}(i)
	}
	for i := 0; i < count; i++ {
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			t.Fatal("CRUD workers did not reach barrier")
		}
	}
	select {
	case <-workerStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("audit worker did not start")
	}
	stopDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		stopDone <- queue.Stop(ctx)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := queue.Enqueue(services.Event{Operation: "INVALID", UserID: 1})
		if errors.Is(err, services.ErrQueueClosed) {
			break
		}
		if !errors.Is(err, services.ErrInvalidEvent) || time.Now().After(deadline) {
			t.Fatalf("queue did not start stopping: %v", err)
		}
	}
	unblock()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("CRUD workers did not finish")
	}
	close(userIDs)
	for id := range userIDs {
		for _, operation := range []string{"READ", "UPDATE", "DELETE"} {
			message := fmt.Sprintf("audit enqueue operation=%s user_id=%d: %v", operation, id, services.ErrQueueClosed)
			if !strings.Contains(diagnostics.String(), message) {
				t.Errorf("missing diagnostic %q", message)
			}
		}
	}
	select {
	case err := <-stopDone:
		t.Fatalf("stop finished before workers released: %v", err)
	default:
	}
	release()
	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("queue did not stop")
	}
	mu.Lock()
	if len(processed) != count {
		t.Errorf("processed events = %d, want %d", len(processed), count)
	}
	mu.Unlock()
}

// TestServeWithAuditShutdown проверяет ожидание активного запроса и последующий drain аудита.
func TestServeWithAuditShutdown(t *testing.T) {
	started, release, processed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	q, err := services.NewEventQueue(2, 1, func(context.Context, services.Event) error { close(processed); return nil }, func(context.Context, services.Event, error) {})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_ = q.Enqueue(services.Event{Operation: services.EventCreate, UserID: 1})
		w.WriteHeader(204)
	})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveWithAudit(ctx, server, listener, q, time.Second) }()
	t.Cleanup(func() { unblock(); cancel(); server.Close(); q.Stop(context.Background()) })
	clientDone := make(chan struct{})
	go func() {
		resp, _ := http.Get("http://" + listener.Addr().String())
		if resp != nil {
			resp.Body.Close()
		}
		close(clientDone)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request not started")
	}
	cancel()
	// Закрытие listener подтверждает начало Shutdown при ещё занятом обработчике.
	deadline := time.Now().Add(time.Second)
	for {
		conn, err := net.DialTimeout("tcp", listener.Addr().String(), 20*time.Millisecond)
		if err != nil {
			break
		}
		conn.Close()
		if time.Now().After(deadline) {
			t.Fatal("shutdown did not start")
		}
	}
	select {
	case err := <-done:
		t.Fatalf("shutdown returned before request: %v", err)
	default:
	}
	unblock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown timeout")
	}
	select {
	case <-processed:
	default:
		t.Fatal("event not drained")
	}
	select {
	case <-clientDone:
	case <-time.After(time.Second):
		t.Fatal("client stuck")
	}
}
