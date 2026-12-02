package services

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

// notificationErrorWriter имитирует ошибку записи уведомления.
type notificationErrorWriter struct{}

// Write возвращает ошибку записи.
func (notificationErrorWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

// TestNotificationService проверяет события, отмену и ошибки прямого вызова.
func TestNotificationService(t *testing.T) {
	var output bytes.Buffer
	n := NewNotificationService(&output)
	for _, op := range []EventOperation{EventCreate, EventUpdate, EventDelete, EventRead} {
		if err := n.Handle(context.Background(), Event{Operation: op, UserID: 7}); err != nil {
			t.Fatal(err)
		}
	}
	for _, op := range []string{"CREATE", "UPDATE", "DELETE"} {
		if !strings.Contains(output.String(), "notification operation="+op+" user_id=7\n") {
			t.Fatalf("output %q", output.String())
		}
	}
	if strings.Contains(output.String(), "READ") || strings.Count(output.String(), "\n") != 3 {
		t.Fatalf("output %q", output.String())
	}
	for _, event := range []Event{{Operation: EventCreate}, {Operation: "UNKNOWN", UserID: 1}} {
		if err := n.Handle(context.Background(), event); !errors.Is(err, ErrInvalidEvent) {
			t.Fatalf("invalid event: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := n.Handle(ctx, Event{Operation: EventCreate, UserID: 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if err := NewNotificationService(notificationErrorWriter{}).Handle(context.Background(), Event{Operation: EventCreate, UserID: 1}); err == nil {
		t.Fatal("write error ignored")
	}
	if err := NewNotificationService(nil).Handle(context.Background(), Event{Operation: EventCreate, UserID: 1}); err == nil {
		t.Fatal("nil writer accepted")
	}
}

// TestNotificationConcurrent проверяет синхронизацию общего писателя.
func TestNotificationConcurrent(t *testing.T) {
	var output bytes.Buffer
	n := NewNotificationService(&output)
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := n.Handle(context.Background(), Event{Operation: EventUpdate, UserID: 3}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if strings.Count(output.String(), "notification operation=UPDATE user_id=3\n") != 100 {
		t.Fatal("lost or corrupted notifications")
	}
}
