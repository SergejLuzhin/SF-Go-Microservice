package metrics

import (
	"net/http"
	"strconv"

	"github.com/gorilla/mux"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics содержит независимый registry и счётчик завершённых HTTP-запросов.
type Metrics struct {
	registry *prometheus.Registry
	requests *prometheus.CounterVec
}

// New создаёт отдельный набор метрик без глобальной регистрации.
func New() *Metrics {
	registry := prometheus.NewRegistry()
	counter := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "http_requests_total", Help: "Total number of HTTP requests."}, []string{"method", "endpoint", "status"})
	registry.MustRegister(counter)
	return &Metrics{registry: registry, requests: counter}
}

// Handler возвращает обработчик экспорта метрик Prometheus.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// Middleware учитывает фактический статус и шаблон совпавшего маршрута.
func (m *Metrics) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		endpoint := "unmatched"
		if route := mux.CurrentRoute(r); route != nil {
			if template, err := route.GetPathTemplate(); err == nil {
				endpoint = template
			}
		}
		writer := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(writer, r)
		status := writer.status
		if status == 0 {
			status = http.StatusOK
		}
		m.requests.WithLabelValues(normalizeMethod(r.Method), endpoint, strconv.Itoa(status)).Inc()
	})
}

// normalizeMethod ограничивает множество меток HTTP-метода.
func normalizeMethod(method string) string {
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "CONNECT", "OPTIONS", "TRACE":
		return method
	default:
		return "OTHER"
	}
}

// statusWriter фиксирует первый окончательный HTTP-статус без изменения ответа.
type statusWriter struct {
	http.ResponseWriter
	status int
}

// WriteHeader передаёт информационные ответы и фиксирует первый конечный статус.
func (w *statusWriter) WriteHeader(status int) {
	if status >= 100 && status < 200 && status != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// Write записывает тело и учитывает неявный статус 200.
func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

// Unwrap предоставляет доступ к исходному ResponseWriter для ResponseController.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
