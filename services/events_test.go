package services

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// awaitEventSignal ожидает завершение операции с ограничением времени.
func awaitEventSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("operation timed out")
	}
}

// TestEventQueueDrainAndFull проверяет переполнение, обработку и штатное завершение.
func TestEventQueueDrainAndFull(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var mu sync.Mutex
	var received []Event
	q, err := NewEventQueue(1, 1, func(_ context.Context, event Event) error {
		if event.UserID == 1 {
			close(started)
			<-release
		}
		mu.Lock()
		received = append(received, event)
		mu.Unlock()
		return nil
	}, func(context.Context, Event, error) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unblock(); q.Stop(context.Background()) })
	first := Event{Operation: EventCreate, UserID: 1}
	second := Event{Operation: EventUpdate, UserID: 2}
	if err := q.Enqueue(first); err != nil {
		t.Fatal(err)
	}
	awaitEventSignal(t, started)
	if err := q.Enqueue(second); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(first); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("full = %v", err)
	}
	stopped := make(chan struct{})
	go func() { q.Stop(context.Background()); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("stop returned before handler")
	case <-time.After(20 * time.Millisecond):
	}
	unblock()
	awaitEventSignal(t, stopped)
	if err := q.Enqueue(first); !errors.Is(err, ErrQueueClosed) {
		t.Fatalf("closed = %v", err)
	}
	if len(received) != 2 || received[0] != first || received[1] != second {
		t.Fatalf("received = %#v", received)
	}
}

// TestEventQueueErrors проверяет конфигурацию, события и наблюдаемость ошибок обработчика.
func TestEventQueueErrors(t *testing.T) {
	handler := func(context.Context, Event) error { return errors.New("failure") }
	report := make(chan Event, 2)
	onError := func(_ context.Context, event Event, _ error) { report <- event }
	for _, cfg := range []struct{ capacity, workers int }{{0, 1}, {1, 0}} {
		if _, err := NewEventQueue(cfg.capacity, cfg.workers, handler, onError); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
	if _, err := NewEventQueue(1, 1, nil, onError); err == nil {
		t.Fatal("nil handler accepted")
	}
	if _, err := NewEventQueue(1, 1, handler, nil); err == nil {
		t.Fatal("nil error handler accepted")
	}
	q, err := NewEventQueue(2, 1, handler, onError)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.Stop(context.Background()) })
	for _, event := range []Event{{Operation: EventCreate}, {Operation: "UNKNOWN", UserID: 1}} {
		if err := q.Enqueue(event); !errors.Is(err, ErrInvalidEvent) {
			t.Fatalf("invalid = %v", err)
		}
	}
	for _, event := range []Event{{EventCreate, 1}, {EventDelete, 2}} {
		if err := q.Enqueue(event); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(report)
	count := 0
	for event := range report {
		count++
		if event.UserID != count {
			t.Fatalf("event = %#v", event)
		}
	}
	if count != 2 {
		t.Fatalf("reports = %d", count)
	}
}

// TestEventQueueTimeout проверяет отмену обработчика и повторное ожидание завершения.
func TestEventQueueTimeout(t *testing.T) {
	started, cancelled := make(chan struct{}), make(chan struct{})
	q, err := NewEventQueue(1, 1, func(ctx context.Context, _ Event) error {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return nil
	}, func(context.Context, Event, error) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.cancel(); q.Stop(context.Background()) })
	if err := q.Enqueue(Event{EventCreate, 1}); err != nil {
		t.Fatal(err)
	}
	awaitEventSignal(t, started)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := q.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stop = %v", err)
	}
	awaitEventSignal(t, cancelled)
	if err := q.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// TestEventQueueConcurrentStop проверяет конкурентную постановку и повторные остановки.
func TestEventQueueConcurrentStop(t *testing.T) {
	var mu sync.Mutex
	processed := make(map[int]bool)
	q, err := NewEventQueue(256, 4, func(_ context.Context, event Event) error {
		mu.Lock()
		processed[event.UserID] = true
		mu.Unlock()
		return nil
	}, func(context.Context, Event, error) {})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	accepted := make(chan int, 100)
	var wg sync.WaitGroup
	for i := 1; i <= 100; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			err := q.Enqueue(Event{EventCreate, id})
			if err == nil {
				accepted <- id
			} else if !errors.Is(err, ErrQueueClosed) && !errors.Is(err, ErrQueueFull) {
				t.Errorf("enqueue: %v", err)
			}
		}(i)
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; q.Stop(context.Background()) }()
	}
	close(start)
	wg.Wait()
	close(accepted)
	for id := range accepted {
		if !processed[id] {
			t.Errorf("accepted %d not processed", id)
		}
	}
}
