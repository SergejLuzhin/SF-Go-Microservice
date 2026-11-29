package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRouterMetrics проверяет счётчики маршрутов, ошибок и ограничение меток.
func TestRouterMetrics(t *testing.T) {
	router := newRouter()
	send := func(method, path, body string) {
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, path, strings.NewReader(body)))
	}
	send("GET", "/api/users", "")
	send("POST", "/api/users", `{"name":"Name","email":"a@b.co"}`)
	send("POST", "/api/users", `{"name":"Dup","email":"a@b.co"}`)
	send("POST", "/api/users", "{")
	send("GET", "/api/users/111", "")
	send("GET", "/api/users/222", "")
	send("GET", "/missing/secret1", "")
	send("GET", "/missing/secret2", "")
	send("CUSTOM1", "/unknown", "")
	send("CUSTOM2", "/unknown", "")
	send("PATCH", "/api/users", "")
	send("DELETE", "/api/users/1", "")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	output := w.Body.String()
	if w.Code != 200 {
		t.Fatalf("scrape %d", w.Code)
	}
	for _, line := range []string{
		`http_requests_total{endpoint="/api/users",method="GET",status="200"} 1`,
		`http_requests_total{endpoint="/api/users",method="POST",status="201"} 1`,
		`http_requests_total{endpoint="/api/users",method="POST",status="400"} 1`,
		`http_requests_total{endpoint="/api/users",method="POST",status="409"} 1`,
		`http_requests_total{endpoint="/api/users/{id}",method="GET",status="404"} 2`,
		`http_requests_total{endpoint="/api/users/{id}",method="DELETE",status="204"} 1`,
		`http_requests_total{endpoint="unmatched",method="GET",status="404"} 2`,
		`http_requests_total{endpoint="unmatched",method="OTHER",status="404"} 2`,
		`http_requests_total{endpoint="unmatched",method="PATCH",status="405"} 1`,
		`http_request_duration_seconds_count{endpoint="/api/users/{id}",method="GET"} 2`,
		`http_request_duration_seconds_count{endpoint="unmatched",method="GET"} 2`,
		`http_request_duration_seconds_count{endpoint="unmatched",method="OTHER"} 2`,
		`http_request_duration_seconds_count{endpoint="unmatched",method="PATCH"} 1`,
	} {
		if !strings.Contains(output, line) {
			t.Errorf("missing %q in %s", line, output)
		}
	}
	if strings.Contains(output, "secret") || strings.Contains(output, "/api/users/111") {
		t.Fatal("unbounded endpoint labels")
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), `http_requests_total{endpoint="/metrics",method="GET",status="200"} 1`) {
		t.Fatalf("second scrape %s", w.Body.String())
	}
}
