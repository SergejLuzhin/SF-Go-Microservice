package handlers

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/go-project/models"
	"example.com/go-project/services"
	"github.com/gorilla/mux"
)

// failingQueue возвращает заданную ошибку и учитывает попытки постановки.
type failingQueue struct {
	err   error
	calls int
}

// Enqueue фиксирует одну попытку и возвращает заданную ошибку.
func (q *failingQueue) Enqueue(services.Event) error { q.calls++; return q.err }

// failingAuditService имитирует ошибки всех операций изменения и отсутствие пользователя.
type failingAuditService struct {
	err   error
	calls int
}

// Create возвращает искусственную ошибку создания.
func (s *failingAuditService) Create(models.User) (models.User, error) {
	s.calls++
	return models.User{}, s.err
}

// Update возвращает искусственную ошибку обновления.
func (s *failingAuditService) Update(int, models.User) (models.User, error) {
	s.calls++
	return models.User{}, s.err
}

// Delete возвращает искусственную ошибку удаления.
func (s *failingAuditService) Delete(int) error {
	s.calls++
	return s.err
}

// Get возвращает признак отсутствия пользователя.
func (s *failingAuditService) Get(int) (models.User, bool) {
	s.calls++
	return models.User{}, false
}

// List возвращает пустой снимок пользователей.
func (s *failingAuditService) List() []models.User { return nil }

// TestAuditServiceFailures проверяет отсутствие постановки событий при ошибках сервиса.
func TestAuditServiceFailures(t *testing.T) {
	service := &failingAuditService{err: errors.New("artificial service failure")}
	queue := &failingQueue{}
	h := &UserHandler{service: service, audit: queue}
	body := `{"name":"Name","email":"a@b.co"}`
	for _, tc := range []struct {
		method string
		status int
		call   func(*UserHandler, *httptest.ResponseRecorder)
	}{
		{"POST", 400, func(h *UserHandler, w *httptest.ResponseRecorder) {
			h.Create(w, httptest.NewRequest("POST", "/", strings.NewReader(body)))
		}},
		{"PUT", 400, func(h *UserHandler, w *httptest.ResponseRecorder) {
			h.Update(w, mux.SetURLVars(httptest.NewRequest("PUT", "/", strings.NewReader(body)), map[string]string{"id": "1"}))
		}},
		{"DELETE", 500, func(h *UserHandler, w *httptest.ResponseRecorder) {
			h.Delete(w, mux.SetURLVars(httptest.NewRequest("DELETE", "/", nil), map[string]string{"id": "1"}))
		}},
		{"GET", 404, func(h *UserHandler, w *httptest.ResponseRecorder) {
			h.Get(w, mux.SetURLVars(httptest.NewRequest("GET", "/", nil), map[string]string{"id": "1"}))
		}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			before := service.calls
			w := httptest.NewRecorder()
			tc.call(h, w)
			if w.Code != tc.status || service.calls != before+1 || queue.calls != 0 {
				t.Fatalf("status=%d service calls=%d enqueue calls=%d", w.Code, service.calls, queue.calls)
			}
		})
	}
}

// TestAuditQueueFailures проверяет best-effort поведение при переполнении, закрытии и иных отказах.
func TestAuditQueueFailures(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var startOnce sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	q, err := services.NewEventQueue(1, 1, func(context.Context, services.Event) error {
		startOnce.Do(func() { close(started) })
		<-release
		return nil
	}, func(context.Context, services.Event, error) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unblock(); q.Stop(context.Background()) })
	q.Enqueue(services.Event{Operation: services.EventCreate, UserID: 1})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("worker not started")
	}
	q.Enqueue(services.Event{Operation: services.EventCreate, UserID: 2})
	// Буфер заполнен, поэтому второй обработчик не будет выполняться до освобождения.
	for _, tc := range []struct {
		queue interface{ Enqueue(services.Event) error }
		want  error
	}{{q, services.ErrQueueFull}, {&failingQueue{err: errors.New("artificial")}, nil}} {
		service := services.NewUserService()
		h := NewUserHandler(service)
		var got error
		var event services.Event
		h.SetAudit(tc.queue, func(e services.Event, err error) { event, got = e, err })
		w := httptest.NewRecorder()
		h.Create(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"Name","email":"a@b.co"}`)))
		control := httptest.NewRecorder()
		NewUserHandler(services.NewUserService()).Create(control, httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"Name","email":"a@b.co"}`)))
		if w.Code != 201 || len(service.List()) != 1 || got == nil || (tc.want != nil && !errors.Is(got, tc.want)) || event.UserID <= 0 {
			t.Fatalf("status=%d event=%v err=%v", w.Code, event, got)
		}
		if w.Body.String() != control.Body.String() {
			t.Fatal("response changed")
		}
		if fake, ok := tc.queue.(*failingQueue); ok && fake.calls != 1 {
			t.Fatalf("calls %d", fake.calls)
		}
	}
	unblock()
	if err := q.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	service := services.NewUserService()
	h := NewUserHandler(service)
	var got error
	h.SetAudit(q, func(_ services.Event, err error) { got = err })
	w := httptest.NewRecorder()
	h.Create(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"Name","email":"a@b.co"}`)))
	if w.Code != 201 || len(service.List()) != 1 || !errors.Is(got, services.ErrQueueClosed) {
		t.Fatalf("status=%d err=%v", w.Code, got)
	}
	control := httptest.NewRecorder()
	NewUserHandler(services.NewUserService()).Create(control, httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"Name","email":"a@b.co"}`)))
	if w.Body.String() != control.Body.String() {
		t.Fatal("response changed")
	}
}
