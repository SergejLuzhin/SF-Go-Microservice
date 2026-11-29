package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/go-project/models"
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

// TestRouterCreateUser проверяет общий сервис маршрутизатора и назначение разных ID.
func TestRouterCreateUser(t *testing.T) {
	router := newRouter()
	var ids []int
	for _, body := range []string{`{"name":"One","email":"one@example.com"}`, `{"name":"Two","email":"two@example.com"}`, `{"name":"Dup","email":"ONE@example.com"}`} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(body)))
		if len(ids) == 2 {
			if response.Code != http.StatusConflict {
				t.Fatalf("conflict status %d", response.Code)
			}
			continue
		}
		var user models.User
		if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &user) != nil || user.ID <= 0 {
			t.Fatalf("status %d, body %s", response.Code, response.Body.String())
		}
		ids = append(ids, user.ID)
	}
	if ids[0] == ids[1] {
		t.Fatal("IDs are equal")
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
