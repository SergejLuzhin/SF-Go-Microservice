package utils

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/go-project/services"
)

// brokenWriter имитирует ошибку записи аудита.
type brokenWriter struct{}

// Write возвращает диагностическую ошибку без записи.
func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

// TestAuditLogger проверяет формат, конкурентную запись и ошибки писателя.
func TestAuditLogger(t *testing.T) {
	var output bytes.Buffer
	logger := NewAuditLogger(&output)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := logger.Handle(context.Background(), services.Event{Operation: services.EventCreate, UserID: 5}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if strings.Count(output.String(), "audit operation=CREATE user_id=5\n") != 20 {
		t.Fatalf("output %q", output.String())
	}
	if err := NewAuditLogger(brokenWriter{}).Handle(context.Background(), services.Event{Operation: services.EventCreate, UserID: 5}); err == nil {
		t.Fatal("write error ignored")
	}
}

// TestAuditQueueWriteFailure проверяет передачу ошибки записи наблюдателю очереди.
func TestAuditQueueWriteFailure(t *testing.T) {
	report := make(chan error, 1)
	q, err := services.NewEventQueue(2, 2, NewAuditLogger(brokenWriter{}).Handle, func(_ context.Context, _ services.Event, err error) { report <- err })
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(services.Event{Operation: services.EventCreate, UserID: 1}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := q.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-report:
		if err == nil {
			t.Fatal("nil error")
		}
	default:
		t.Fatal("missing error report")
	}
}
