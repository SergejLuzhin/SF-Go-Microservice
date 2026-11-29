package metrics

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TestMiddlewareStatus проверяет неявный и повторный статусы, заголовки и тело.
func TestMiddlewareStatus(t *testing.T) {
	m := New()
	h := m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Test", "yes")
		w.WriteHeader(201)
		w.WriteHeader(500)
		fmt.Fprint(w, "body")
	}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 201 || w.Body.String() != "body" || w.Header().Get("X-Test") != "yes" {
		t.Fatalf("response %#v", w)
	}
	w = httptest.NewRecorder()
	m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") })).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 {
		t.Fatalf("implicit status %d", w.Code)
	}
	if value := scrape(t, m); !strings.Contains(value, `status="201"`) || !strings.Contains(value, `status="200"`) {
		t.Fatalf("metrics %s", value)
	}
}

// scrape читает экспорт зарегистрированных метрик.
func scrape(t *testing.T, m *Metrics) string {
	t.Helper()
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if w.Code != 200 {
		t.Fatalf("scrape status %d", w.Code)
	}
	return w.Body.String()
}

// TestMiddlewareConcurrent проверяет отсутствие потерь счётчика при параллельных запросах.
func TestMiddlewareConcurrent(t *testing.T) {
	m := New()
	h := m.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("CUSTOM", "/", nil)) }()
	}
	wg.Wait()
	if value := scrape(t, m); !strings.Contains(value, `http_requests_total{endpoint="unmatched",method="OTHER",status="200"} 100`) {
		t.Fatalf("metrics %s", value)
	}
}

// TestInformationalResponse проверяет информационный ответ перед конечным статусом.
func TestInformationalResponse(t *testing.T) {
	m := New()
	recorder := httptest.NewRecorder()
	m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(103)
		w.WriteHeader(204)
	})).ServeHTTP(recorder, httptest.NewRequest("GET", "/", nil))
	if value := scrape(t, m); !strings.Contains(value, `status="204"`) {
		t.Fatalf("metrics %s", value)
	}
}
