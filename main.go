package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"example.com/go-project/handlers"
	"example.com/go-project/metrics"
	"example.com/go-project/services"
	"example.com/go-project/utils"
	"github.com/gorilla/mux"
	"github.com/minio/minio-go/v7"
)

// newRouter подключает операции пользователей к общему сервису маршрутизатора.
func newRouter() *mux.Router {
	return newRouterWithAudit(nil)
}

// newRouterWithAudit подключает очередь аудита к обработчику при её наличии.
func newRouterWithAudit(queue *services.EventQueue) *mux.Router {
	return newRouterWithRate(queue, utils.RateConfig{RPS: 1000, Burst: 5000})
}

// newRouterWithRate подключает общий ограничитель и метрики к маршрутам приложения.
func newRouterWithRate(queue *services.EventQueue, config utils.RateConfig) *mux.Router {
	router := mux.NewRouter()
	instrumentation := metrics.New()
	limiter := utils.NewRateLimiter(config)
	router.Use(instrumentation.Middleware)
	router.Use(limiter.Middleware)
	router.NotFoundHandler = instrumentation.Middleware(limiter.Middleware(http.NotFoundHandler()))
	router.MethodNotAllowedHandler = instrumentation.Middleware(limiter.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusMethodNotAllowed)
	})))
	router.Handle("/metrics", instrumentation.Handler()).Methods(http.MethodGet)
	handler := handlers.NewUserHandler(services.NewUserService())
	if queue != nil {
		handler.SetAudit(queue, func(event services.Event, err error) {
			log.Printf("audit enqueue operation=%s user_id=%d: %v", event.Operation, event.UserID, err)
		})
	}
	router.HandleFunc("/api/users", handler.Create).Methods(http.MethodPost)
	router.HandleFunc("/api/users", handler.List).Methods(http.MethodGet)
	router.HandleFunc("/api/users/{id}", handler.Get).Methods(http.MethodGet)
	router.HandleFunc("/api/users/{id}", handler.Update).Methods(http.MethodPut)
	router.HandleFunc("/api/users/{id}", handler.Delete).Methods(http.MethodDelete)
	return router
}

// httpAddress возвращает настроенный адрес сервера или адрес по умолчанию.
func httpAddress() string {
	if addr := os.Getenv("HTTP_ADDR"); addr != "" {
		return addr
	}
	return ":8080"
}

// serve управляет сервером до ошибки обслуживания или отмены контекста.
func serve(ctx context.Context, server *http.Server, listener net.Listener, timeout time.Duration) error {
	defer listener.Close()
	result := make(chan error, 1)
	go func() {
		result <- server.Serve(listener)
	}()

	select {
	case err := <-result:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		shutdownErr := server.Shutdown(shutdownCtx)
		if shutdownErr != nil {
			_ = server.Close()
		}
		serveErr := <-result
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		return errors.Join(shutdownErr, serveErr)
	}
}

// run открывает адрес и запускает сервер до отмены контекста.
func run(ctx context.Context, addr string) error {
	rateConfig, err := utils.LoadRateConfig()
	if err != nil {
		return err
	}
	config, enabled, err := services.LoadMinIOConfig()
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	var client *minio.Client
	if enabled {
		client, err = services.NewMinIOClient(config)
		if err != nil {
			listener.Close()
			return err
		}
		initCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = services.PrepareBucket(initCtx, client, config.Bucket)
		cancel()
		if err != nil {
			listener.Close()
			return fmt.Errorf("MinIO initialization failed: %w", err)
		}
	}
	audit := utils.NewAuditLogger(os.Stdout)
	auditHandler := services.EventHandler(audit.Handle)
	if client != nil {
		auditHandler = combineEventHandlers(auditHandler, services.NewAuditObjectWriter(client, config.Bucket).Handle)
	}
	notification := services.NewNotificationService(os.Stdout)
	queue, err := services.NewEventQueue(1024, 1, combineEventHandlers(auditHandler, notification.Handle), func(_ context.Context, event services.Event, err error) {
		log.Printf("audit processing operation=%s user_id=%d: %v", event.Operation, event.UserID, err)
	})
	if err != nil {
		listener.Close()
		return err
	}
	return serveWithAudit(ctx, &http.Server{Handler: newRouterWithRate(queue, rateConfig)}, listener, queue, 5*time.Second)
}

// combineEventHandlers вызывает аудит и уведомление независимо и сохраняет ошибки обоих.
func combineEventHandlers(audit, notification services.EventHandler) services.EventHandler {
	return func(ctx context.Context, event services.Event) error {
		auditErr := audit(ctx, event)
		notificationErr := notification(ctx, event)
		if auditErr != nil {
			auditErr = fmt.Errorf("audit: %w", auditErr)
		}
		if notificationErr != nil {
			notificationErr = fmt.Errorf("notification: %w", notificationErr)
		}
		return errors.Join(auditErr, notificationErr)
	}
}

// serveWithAudit завершает HTTP-сервер перед остановкой очереди и сохраняет обе ошибки.
func serveWithAudit(ctx context.Context, server *http.Server, listener net.Listener, queue *services.EventQueue, timeout time.Duration) error {
	serveErr := serve(ctx, server, listener, timeout)
	stopCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return errors.Join(serveErr, queue.Stop(stopCtx))
}

// main запускает сервер и обрабатывает сигналы завершения процесса.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, httpAddress()); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
