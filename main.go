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
	"example.com/go-project/services"
	"github.com/gorilla/mux"
)

// newRouter подключает операции пользователей к общему сервису маршрутизатора.
func newRouter() *mux.Router {
	router := mux.NewRouter()
	handler := handlers.NewUserHandler(services.NewUserService())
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
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	return serve(ctx, &http.Server{Handler: newRouter()}, listener, 5*time.Second)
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
