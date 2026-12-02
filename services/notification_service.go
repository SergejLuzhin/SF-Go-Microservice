package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
)

// NotificationService имитирует уведомления записью в поток без персональных данных.
type NotificationService struct {
	mu     sync.Mutex
	writer io.Writer
}

// NewNotificationService создаёт обработчик с заданным писателем.
func NewNotificationService(writer io.Writer) *NotificationService {
	return &NotificationService{writer: writer}
}

// Handle записывает уведомления CREATE, UPDATE и DELETE; READ не порождает запись.
func (n *NotificationService) Handle(ctx context.Context, event Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if event.UserID <= 0 || (event.Operation != EventCreate && event.Operation != EventUpdate && event.Operation != EventDelete && event.Operation != EventRead) {
		return ErrInvalidEvent
	}
	if event.Operation == EventRead {
		return nil
	}
	if n.writer == nil {
		return errors.New("notification writer is nil")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	_, err := fmt.Fprintf(n.writer, "notification operation=%s user_id=%d\n", event.Operation, event.UserID)
	return err
}
