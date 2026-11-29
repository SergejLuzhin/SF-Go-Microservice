package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/go-project/models"
)

// TestRouterReadUsers проверяет создание и получение пользователей через общий маршрутизатор.
func TestRouterReadUsers(t *testing.T) {
	router := newRouter()
	get := func(path string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		return response
	}
	empty := get("/api/users")
	if empty.Code != http.StatusOK || empty.Header().Get("Content-Type") != "application/json" || strings.TrimSpace(empty.Body.String()) != "[]" {
		t.Fatalf("empty status %d, body %q", empty.Code, empty.Body.String())
	}
	created := make(map[int]models.User)
	for _, body := range []string{`{"name":" One ","email":"ONE@example.com"}`, `{"name":"Two","email":"two@example.com"}`} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(body)))
		var user models.User
		if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &user) != nil || user.ID <= 0 {
			t.Fatalf("create status %d, body %s", response.Code, response.Body.String())
		}
		created[user.ID] = user
	}
	list := get("/api/users")
	var users []models.User
	if list.Code != http.StatusOK || json.Unmarshal(list.Body.Bytes(), &users) != nil || len(users) != len(created) {
		t.Fatalf("list status %d, body %s", list.Code, list.Body.String())
	}
	for _, user := range users {
		if created[user.ID] != user {
			t.Fatalf("unexpected user %#v", user)
		}
		delete(created, user.ID)
		response := get(fmt.Sprintf("/api/users/%d", user.ID))
		var fetched models.User
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/json" || json.Unmarshal(response.Body.Bytes(), &fetched) != nil || fetched != user {
			t.Fatalf("get status %d, body %s", response.Code, response.Body.String())
		}
	}
	if len(created) != 0 {
		t.Fatalf("missing users: %v", created)
	}
	if response := get("/api/users/0001"); response.Code != http.StatusOK {
		t.Fatalf("leading zero status %d", response.Code)
	}
	for _, path := range []string{"/api/users/abc", "/api/users/1a", "/api/users/0", "/api/users/-1", "/api/users/%2B1", "/api/users/%201", "/api/users/999999999999999999999999999"} {
		if response := get(path); response.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", path, response.Code)
		}
	}
	for _, path := range []string{"/api/users/99999", fmt.Sprintf("/api/users/%d", math.MaxInt), "/api/users/", "/unknown"} {
		if response := get(path); response.Code != http.StatusNotFound {
			t.Errorf("%s: status %d", path, response.Code)
		}
	}
	response := get("/api/users")
	var after []models.User
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &after) != nil || len(after) != len(users) {
		t.Fatalf("list changed: status %d, body %s", response.Code, response.Body.String())
	}
	expected := make(map[int]models.User, len(users))
	for _, user := range users {
		expected[user.ID] = user
	}
	for _, user := range after {
		if want, ok := expected[user.ID]; !ok || want != user {
			t.Fatalf("unexpected user after invalid requests: %#v", user)
		}
		delete(expected, user.ID)
	}
	if len(expected) != 0 {
		t.Fatalf("missing users after invalid requests: %v", expected)
	}
}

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
