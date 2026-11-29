package main

import (
	"context"
	"net"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/go-project/utils"
)

// TestRouterRateLimit проверяет общий лимит, исключение metrics и учёт отказов.
func TestRouterRateLimit(t *testing.T) {
	router := newRouterWithRate(nil, utils.RateConfig{RPS: 0.000001, Burst: 1})
	send := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	if w := send("GET", "/api/users", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, item := range []struct{ method, path, body string }{
		{"POST", "/api/users", `{"name":"Name","email":"a@b.co"}`},
		{"GET", "/api/users/123", ""}, {"GET", "/unknown", ""}, {"PATCH", "/api/users", ""}, {"POST", "/metrics", ""},
	} {
		if w := send(item.method, item.path, item.body); w.Code != 429 {
			t.Errorf("%s %s: %d", item.method, item.path, w.Code)
		}
	}
	for i := 0; i < 2; i++ {
		w := send("GET", "/metrics", "")
		if w.Code != 200 {
			t.Fatalf("metrics %d", w.Code)
		}
		if !strings.Contains(w.Body.String(), `http_requests_total{endpoint="/api/users/{id}",method="GET",status="429"} 1`) ||
			!strings.Contains(w.Body.String(), `http_requests_total{endpoint="unmatched",method="GET",status="429"} 1`) ||
			!strings.Contains(w.Body.String(), `http_request_duration_seconds_count{endpoint="unmatched",method="PATCH"} 1`) {
			t.Fatalf("metrics %s", w.Body.String())
		}
	}
	other := newRouterWithRate(nil, utils.RateConfig{RPS: 0.000001, Burst: 1})
	w := httptest.NewRecorder()
	other.ServeHTTP(w, httptest.NewRequest("GET", "/api/users", nil))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("independent state %d %s", w.Code, w.Body.String())
	}
}

// TestInvalidRateConfigBeforeListen проверяет отказ запуска до открытия listener.
func TestInvalidRateConfigBeforeListen(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	t.Setenv("RATE_LIMIT_RPS", "NaN")
	if err := run(context.Background(), addr); err == nil {
		t.Fatal("invalid configuration accepted")
	}
	listener, err = net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	listener.Close()
}
