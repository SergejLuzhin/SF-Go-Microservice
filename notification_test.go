package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/go-project/models"
	"example.com/go-project/services"
	"example.com/go-project/utils"
)

// TestNotificationHTTP проверяет уведомления и аудит полного HTTP-цикла через очередь.
func TestNotificationHTTP(t *testing.T) {
	var audit, notifications bytes.Buffer
	handler := combineEventHandlers(utils.NewAuditLogger(&audit).Handle, services.NewNotificationService(&notifications).Handle)
	queue, err := services.NewEventQueue(32, 1, handler, func(context.Context, services.Event, error) {})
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
	created := send("POST", "/api/users", `{"id":999,"name":"Name","email":"a@b.co"}`)
	var user models.User
	if created.Code != 201 || json.Unmarshal(created.Body.Bytes(), &user) != nil || user.ID <= 0 || user.ID == 999 {
		t.Fatalf("create %d %s", created.Code, created.Body.String())
	}
	path := fmt.Sprintf("/api/users/%d", user.ID)
	for _, req := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", path, "", 200}, {"GET", "/api/users", "", 200},
		{"PUT", path, `{"name":"Next","email":"c@b.co"}`, 200},
		{"POST", "/api/users", `{"name":"Dup","email":"c@b.co"}`, 409},
		{"PUT", path, "{}", 400}, {"DELETE", path, "", 204}, {"DELETE", path, "", 404},
	} {
		if w := send(req.method, req.path, req.body); w.Code != req.want {
			t.Fatalf("%s %s: %d", req.method, req.path, w.Code)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := queue.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"CREATE", "READ", "UPDATE", "DELETE"} {
		if !strings.Contains(audit.String(), fmt.Sprintf("audit operation=%s user_id=%d\n", op, user.ID)) {
			t.Fatalf("audit %q", audit.String())
		}
	}
	for _, op := range []string{"CREATE", "UPDATE", "DELETE"} {
		if !strings.Contains(notifications.String(), fmt.Sprintf("notification operation=%s user_id=%d\n", op, user.ID)) {
			t.Fatalf("notifications %q", notifications.String())
		}
	}
	if strings.Count(notifications.String(), "\n") != 3 || strings.Contains(notifications.String(), "READ") || strings.Count(audit.String(), "\n") != 4 {
		t.Fatalf("audit %q notifications %q", audit.String(), notifications.String())
	}
}

// TestNotificationQueueErrorReport проверяет независимую диагностику ошибки writer через очередь.
func TestNotificationQueueErrorReport(t *testing.T) {
	var audit bytes.Buffer
	reports := make(chan error, 2)
	handler := combineEventHandlers(utils.NewAuditLogger(&audit).Handle, services.NewNotificationService(failedNotificationWriter{}).Handle)
	queue, err := services.NewEventQueue(2, 1, handler, func(_ context.Context, event services.Event, err error) {
		if event.Operation != services.EventCreate || event.UserID != 42 {
			t.Errorf("event %#v", event)
		}
		reports <- err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := queue.Enqueue(services.Event{Operation: services.EventCreate, UserID: 42}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := queue.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-reports:
		if !strings.Contains(err.Error(), "notification:") {
			t.Fatalf("error %v", err)
		}
	default:
		t.Fatal("error not reported")
	}
	if !strings.Contains(audit.String(), "audit operation=CREATE user_id=42") {
		t.Fatalf("audit %q", audit.String())
	}
}

// failedNotificationWriter имитирует неисправный поток уведомлений.
type failedNotificationWriter struct{}

// Write возвращает ошибку записи.
func (failedNotificationWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// TestCombinedErrors проверяет независимые попытки и сохранение обеих ошибок.
func TestCombinedErrors(t *testing.T) {
	auditErr, notificationErr := errors.New("audit failed"), errors.New("notification failed")
	var auditCalls, notificationCalls int
	handler := combineEventHandlers(func(context.Context, services.Event) error { auditCalls++; return auditErr }, func(context.Context, services.Event) error { notificationCalls++; return notificationErr })
	err := handler(context.Background(), services.Event{Operation: services.EventCreate, UserID: 1})
	if !errors.Is(err, auditErr) || !errors.Is(err, notificationErr) || auditCalls != 1 || notificationCalls != 1 || !strings.Contains(err.Error(), "audit:") || !strings.Contains(err.Error(), "notification:") {
		t.Fatalf("error %v calls %d %d", err, auditCalls, notificationCalls)
	}
}

// TestAuditSinkFailures проверяет независимость аудита, S3 и уведомлений через очередь.
func TestAuditSinkFailures(t *testing.T) {
	for _, failAudit := range []bool{false, true} {
		t.Run(fmt.Sprintf("audit=%v", failAudit), func(t *testing.T) {
			failure := errors.New("sink failure")
			var auditCalls, s3Calls, notificationCalls int
			audit := func(context.Context, services.Event) error {
				auditCalls++
				if failAudit {
					return failure
				}
				return nil
			}
			s3 := func(context.Context, services.Event) error {
				s3Calls++
				if !failAudit {
					return failure
				}
				return nil
			}
			notify := func(context.Context, services.Event) error { notificationCalls++; return nil }
			reports := make(chan error, 2)
			queue, err := services.NewEventQueue(2, 1, combineEventHandlers(combineEventHandlers(audit, s3), notify), func(_ context.Context, _ services.Event, err error) { reports <- err })
			if err != nil {
				t.Fatal(err)
			}
			for i := 1; i <= 2; i++ {
				if err := queue.Enqueue(services.Event{Operation: services.EventCreate, UserID: i}); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := queue.Stop(ctx); err != nil {
				t.Fatal(err)
			}
			if auditCalls != 2 || s3Calls != 2 || notificationCalls != 2 || len(reports) != 2 {
				t.Fatalf("calls: %d %d %d reports %d", auditCalls, s3Calls, notificationCalls, len(reports))
			}
			for i := 0; i < 2; i++ {
				if !errors.Is(<-reports, failure) {
					t.Fatal("missing failure")
				}
			}
		})
	}
}

// TestAuditHTTPWithS3Failure проверяет CRUD и обработку следующих событий при отказе реальной записи S3.
func TestAuditHTTPWithS3Failure(t *testing.T) {
	var writes atomic.Int32
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Query().Has("location") {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/">us-east-1</LocationConstraint>`)
			return
		}
		if r.Method == http.MethodPut {
			writes.Add(1)
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `<Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>`)
	}))
	defer s3.Close()
	client, err := services.NewMinIOClient(services.MinIOConfig{
		Endpoint: strings.TrimPrefix(s3.URL, "http://"), Bucket: "test-bucket",
		AccessKey: "fake-access", SecretKey: "fake-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	var audit, notifications bytes.Buffer
	reports := make(chan struct {
		event services.Event
		err   error
	}, 2)
	auditHandler := combineEventHandlers(utils.NewAuditLogger(&audit).Handle, services.NewAuditObjectWriter(client, "test-bucket").Handle)
	queue, err := services.NewEventQueue(4, 1, combineEventHandlers(auditHandler, services.NewNotificationService(&notifications).Handle),
		func(_ context.Context, event services.Event, err error) {
			reports <- struct {
				event services.Event
				err   error
			}{event, err}
		})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = queue.Stop(ctx)
	})
	router := newRouterWithAudit(queue)
	var ids []int
	for _, email := range []string{"first@example.com", "second@example.com"} {
		w := httptest.NewRecorder()
		body := fmt.Sprintf(`{"name":"Name","email":%q}`, email)
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(body)))
		var user models.User
		if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &user) != nil || user.ID <= 0 {
			t.Fatalf("create: %d %s", w.Code, w.Body.String())
		}
		ids = append(ids, user.ID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := queue.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if writes.Load() != 2 || len(reports) != 2 || ids[0] == ids[1] {
		t.Fatalf("writes=%d reports=%d ids=%v", writes.Load(), len(reports), ids)
	}
	for _, id := range ids {
		report := <-reports
		if report.event != (services.Event{Operation: services.EventCreate, UserID: id}) ||
			!strings.Contains(report.err.Error(), "write audit object") {
			t.Fatalf("report: %#v %v", report.event, report.err)
		}
		for _, entry := range []struct {
			output, prefix string
		}{{audit.String(), "audit"}, {notifications.String(), "notification"}} {
			if !strings.Contains(entry.output, fmt.Sprintf("%s operation=CREATE user_id=%d\n", entry.prefix, id)) {
				t.Fatalf("missing %s for user %d: %q", entry.prefix, id, entry.output)
			}
		}
	}
}
