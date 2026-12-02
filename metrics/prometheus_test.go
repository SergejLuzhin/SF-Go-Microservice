package metrics

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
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
	w = httptest.NewRecorder()
	m.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 || w.Body.Len() != 0 {
		t.Fatalf("empty response %d %q", w.Code, w.Body.String())
	}
	if value := scrape(t, m); !strings.Contains(value, `http_requests_total{endpoint="unmatched",method="GET",status="201"} 1`) || !strings.Contains(value, `http_requests_total{endpoint="unmatched",method="GET",status="200"} 2`) {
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
	server := httptest.NewServer(m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(103)
		w.WriteHeader(204)
	})))
	defer server.Close()
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 204 {
		t.Fatalf("final status %d", response.StatusCode)
	}
	if value := scrape(t, m); !strings.Contains(value, `http_requests_total{endpoint="unmatched",method="GET",status="204"} 1`) {
		t.Fatalf("metrics %s", value)
	}
}

// TestDurationHistogram проверяет число наблюдений, измерение задержки и buckets.
func TestDurationHistogram(t *testing.T) {
	m := New()
	h := m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(20 * time.Millisecond)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	families, err := m.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, family := range families {
		if family.GetName() != "http_request_duration_seconds" {
			continue
		}
		found = true
		if len(family.Metric) != 1 {
			t.Fatalf("histograms: %d", len(family.Metric))
		}
		histogram := family.Metric[0].GetHistogram()
		if histogram.GetSampleCount() != 1 || histogram.GetSampleSum() < 0.02 || len(histogram.Bucket) == 0 {
			t.Fatalf("histogram: %v", histogram)
		}
	}
	if !found {
		t.Fatal("missing histogram")
	}
	output := scrape(t, m)
	for _, part := range []string{"http_request_duration_seconds_count", "http_request_duration_seconds_sum", "http_request_duration_seconds_bucket", `http_requests_total{endpoint="unmatched",method="GET",status="500"} 1`} {
		if !strings.Contains(output, part) {
			t.Errorf("missing %s", part)
		}
	}
}

// TestHistogramConcurrentIsolation проверяет количество наблюдений и независимость реестров.
func TestHistogramConcurrentIsolation(t *testing.T) {
	first, second := New(), New()
	h := first.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("CUSTOM", "/", nil)) }()
	}
	wg.Wait()
	if output := scrape(t, first); !strings.Contains(output, `http_request_duration_seconds_count{endpoint="unmatched",method="OTHER"} 100`) {
		t.Fatalf("metrics %s", output)
	}
	if output := scrape(t, second); strings.Contains(output, "http_request_duration_seconds_count") {
		t.Fatalf("independent registry %s", output)
	}
}
