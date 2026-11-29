package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestNewRouterNotFound проверяет ответы неизвестных маршрутов.
func TestNewRouterNotFound(t *testing.T) {
	router := newRouter()
	for _, path := range []string{"/unknown", "/another"} {
		t.Run(path, func(t *testing.T) {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
			if response.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
			}
		})
	}
}

// TestHTTPAddress проверяет адрес по умолчанию и настройку через окружение.
func TestHTTPAddress(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  string
	}{
		{"", ":8080"},
		{"127.0.0.1:18080", "127.0.0.1:18080"},
	} {
		t.Setenv("HTTP_ADDR", tc.value)
		if got := httpAddress(); got != tc.want {
			t.Errorf("httpAddress() = %q, want %q", got, tc.want)
		}
	}
}
