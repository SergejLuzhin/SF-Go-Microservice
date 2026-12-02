package utils

import (
	"context"
	"fmt"
	"io"
	"sync"

	"example.com/go-project/services"
)

// AuditLogger записывает события аудита без персональных данных и синхронизирует писатель.
type AuditLogger struct {
	mu     sync.Mutex
	writer io.Writer
}

// NewAuditLogger создаёт обработчик аудита с заданным писателем.
func NewAuditLogger(writer io.Writer) *AuditLogger {
	return &AuditLogger{writer: writer}
}

// Handle записывает операцию и ID; ошибка записи возвращается наблюдателю очереди.
func (a *AuditLogger) Handle(ctx context.Context, event services.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := fmt.Fprintf(a.writer, "audit operation=%s user_id=%d\n", event.Operation, event.UserID)
	return err
}
