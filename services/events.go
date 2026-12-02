package services

import (
	"context"
	"errors"
	"sync"
)

// EventOperation обозначает операцию над пользователем.
type EventOperation string

const (
	// EventCreate обозначает создание пользователя.
	EventCreate EventOperation = "CREATE"
	// EventUpdate обозначает обновление пользователя.
	EventUpdate EventOperation = "UPDATE"
	// EventDelete обозначает удаление пользователя.
	EventDelete EventOperation = "DELETE"
	// EventRead обозначает чтение пользователя.
	EventRead EventOperation = "READ"
)

// Event содержит операцию и положительный идентификатор пользователя без персональных данных.
type Event struct {
	Operation EventOperation
	UserID    int
}

// ErrQueueFull обозначает отказ из-за заполненного буфера.
var ErrQueueFull = errors.New("event queue full")

// ErrQueueClosed обозначает отказ после начала остановки очереди.
var ErrQueueClosed = errors.New("event queue closed")

// ErrInvalidEvent обозначает неизвестную операцию или неположительный ID.
var ErrInvalidEvent = errors.New("invalid event")

// EventHandler обрабатывает событие и должен своевременно учитывать отмену контекста.
type EventHandler func(context.Context, Event) error

// EventErrorHandler наблюдает ошибку и должен своевременно возвращать управление с учётом контекста.
type EventErrorHandler func(context.Context, Event, error)

// EventQueue хранит ограниченный буфер и управляет фиксированным числом работников.
// Успешная постановка не гарантирует доставку при сбое или принудительной остановке.
type EventQueue struct {
	mu     sync.Mutex
	closed bool
	events chan Event
	done   chan struct{}
	cancel context.CancelFunc
}

// NewEventQueue запускает работников; вместимость и число работников должны быть положительными.
func NewEventQueue(capacity, workers int, handler EventHandler, onError EventErrorHandler) (*EventQueue, error) {
	if capacity <= 0 || workers <= 0 || handler == nil || onError == nil {
		return nil, errors.New("invalid event queue configuration")
	}
	ctx, cancel := context.WithCancel(context.Background())
	q := &EventQueue{events: make(chan Event, capacity), done: make(chan struct{}), cancel: cancel}
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for event := range q.events {
				if ctx.Err() != nil {
					continue
				}
				if err := handler(ctx, event); err != nil {
					onError(ctx, event, err)
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		cancel()
		close(q.done)
	}()
	return q, nil
}

// Enqueue неблокирующе принимает корректное событие либо возвращает ошибку.
func (q *EventQueue) Enqueue(event Event) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return ErrQueueClosed
	}
	if event.UserID <= 0 || (event.Operation != EventCreate && event.Operation != EventUpdate && event.Operation != EventDelete && event.Operation != EventRead) {
		return ErrInvalidEvent
	}
	select {
	case q.events <- event:
		return nil
	default:
		return ErrQueueFull
	}
}

// Stop прекращает приём и ожидает обработки принятых событий до отмены ctx.
// При отмене контекст работников отменяется, незавершённые события могут потеряться;
// некооперативный обработчик нельзя принудительно завершить. Повторный вызов безопасен.
func (q *EventQueue) Stop(ctx context.Context) error {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.events)
	}
	q.mu.Unlock()
	select {
	case <-q.done:
		return nil
	case <-ctx.Done():
		q.cancel()
		return ctx.Err()
	}
}
