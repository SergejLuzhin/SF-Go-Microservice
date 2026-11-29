package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// withoutMinIOEnv исключает внешние настройки MinIO из окружения дочернего процесса.
func withoutMinIOEnv() []string {
	var env []string
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "MINIO_") {
			env = append(env, item)
		}
	}
	return env
}

// waitSignal ограничивает время ожидания завершения тестовой операции.
func waitSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("operation timed out")
	}
}

// errorListener возвращает заданную ошибку при попытке принять соединение.
type errorListener struct{ net.Listener }

// Accept сообщает об искусственной ошибке обслуживания.
func (l errorListener) Accept() (net.Conn, error) { return nil, errors.New("accept failure") }

// TestRunErrors проверяет ошибки открытия и обслуживания адреса.
func TestRunErrors(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := run(context.Background(), listener.Addr().String()); err == nil {
		t.Fatal("occupied address accepted")
	}
	if err := run(context.Background(), "invalid-address"); err == nil {
		t.Fatal("invalid address accepted")
	}
	if err := serve(context.Background(), &http.Server{}, errorListener{listener}, time.Second); err == nil {
		t.Fatal("accept error ignored")
	}
}

// TestServeShutdown проверяет ожидание активного запроса и освобождение порта.
func TestServeShutdown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	started, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})}
	t.Cleanup(func() { unblock(); server.Close(); listener.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- serve(ctx, server, listener, 2*time.Second) }()
	request := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + addr)
		if err == nil {
			resp.Body.Close()
		}
		request <- err
	}()
	waitSignal(t, started)
	cancel()
	select {
	case err := <-result:
		t.Fatalf("shutdown did not wait: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	unblock()
	var requestErr error
	select {
	case requestErr = <-request:
	case <-time.After(5 * time.Second):
		t.Fatal("request timed out")
	}
	if err := requestErr; err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown timed out")
	}
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	reopened.Close()
}

// TestServeShutdownTimeout проверяет принудительное закрытие по таймауту.
func TestServeShutdownTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	server := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(started)
		<-release
	})}
	t.Cleanup(func() { unblock(); server.Close(); listener.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- serve(ctx, server, listener, 50*time.Millisecond) }()
	request := make(chan struct{})
	go func() {
		resp, _ := http.Get("http://" + listener.Addr().String())
		if resp != nil {
			resp.Body.Close()
		}
		close(request)
	}()
	waitSignal(t, started)
	cancel()
	select {
	case err = <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown timed out")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown error = %v", err)
	}
	waitSignal(t, request)
	unblock()
}

// TestProcessSignals проверяет остановку отдельного процесса по системным сигналам.
func TestProcessSignals(t *testing.T) {
	if os.Getenv("SERVER_TEST_CHILD") == "1" {
		main()
		return
	}
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := listener.Addr().String()
			listener.Close()
			cmd := exec.Command(os.Args[0], "-test.run=^TestProcessSignals$")
			cmd.Env = append(withoutMinIOEnv(), "SERVER_TEST_CHILD=1", "HTTP_ADDR="+addr)
			var output bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &output
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			t.Cleanup(func() { _ = cmd.Process.Kill() })
			deadline := time.After(5 * time.Second)
			for {
				resp, err := http.Get("http://" + addr + "/unknown")
				if err == nil {
					resp.Body.Close()
					if resp.StatusCode != http.StatusNotFound {
						t.Fatalf("status = %d", resp.StatusCode)
					}
					select {
					case err := <-done:
						t.Fatalf("process exited early: %v, output: %s", err, output.String())
					default:
					}
					break
				}
				select {
				case err := <-done:
					t.Fatalf("process exited early: %v, output: %s", err, output.String())
				case <-deadline:
					t.Fatal("server did not start")
				case <-time.After(10 * time.Millisecond):
				}
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("process exit: %v, output: %s", err, output.String())
				}
			case <-time.After(5 * time.Second):
				t.Fatal("server did not stop")
			}
			reopened, err := net.Listen("tcp", addr)
			if err != nil {
				t.Fatal(err)
			}
			reopened.Close()
		})
	}
}

// TestProcessOccupiedAddress проверяет диагностику и код выхода при занятом порте.
func TestProcessOccupiedAddress(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProcessSignals$")
	cmd.Env = append(withoutMinIOEnv(), "SERVER_TEST_CHILD=1", "HTTP_ADDR="+listener.Addr().String())
	output, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() == 0 || !strings.Contains(string(output), "listen") {
		t.Fatalf("exit = %v, output = %s", err, output)
	}
}
