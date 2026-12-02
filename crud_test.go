package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/go-project/models"
)

// TestRouterCRUD проверяет полный цикл, конфликт и повторное использование адресов.
func TestRouterCRUD(t *testing.T) {
	router := newRouter()
	send := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	create := func(email string) models.User {
		w := send("POST", "/api/users", fmt.Sprintf(`{"name":"Name","email":%q}`, email))
		var user models.User
		if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &user) != nil {
			t.Fatalf("create: %d %s", w.Code, w.Body.String())
		}
		return user
	}
	first := create("first@example.com")
	second := create("second@example.com")
	path := fmt.Sprintf("/api/users/%d", first.ID)
	if w := send("GET", path, ""); w.Code != 200 {
		t.Fatalf("get: %d", w.Code)
	}
	if w := send("PUT", path, `{"name":"Same","email":" FIRST@example.com "}`); w.Code != 200 {
		t.Fatalf("same email: %d", w.Code)
	}
	if w := send("PUT", path, `{"name":"Conflict","email":" SECOND@EXAMPLE.COM "}`); w.Code != 409 {
		t.Fatalf("conflict: %d", w.Code)
	}
	w := send("PUT", path, `{"id":999,"name":" Changed ","email":" NEW@example.com "}`)
	var updated models.User
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &updated) != nil || updated.ID != first.ID || updated.Name != "Changed" || updated.Email != "new@example.com" {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	for _, item := range []struct {
		path string
		want models.User
	}{{path, updated}, {fmt.Sprintf("/api/users/%d", second.ID), second}} {
		response := send("GET", item.path, "")
		var got models.User
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &got) != nil || got != item.want {
			t.Fatalf("get %s: %d %s", item.path, response.Code, response.Body.String())
		}
	}
	list := send("GET", "/api/users", "")
	var users []models.User
	if list.Code != 200 || json.Unmarshal(list.Body.Bytes(), &users) != nil || len(users) != 2 {
		t.Fatalf("list: %d %s", list.Code, list.Body.String())
	}
	create("first@example.com")
	if w := send("DELETE", path, ""); w.Code != 204 || w.Body.Len() != 0 {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	for _, method := range []string{"GET", "DELETE"} {
		if w := send(method, path, ""); w.Code != 404 {
			t.Fatalf("%s after delete: %d", method, w.Code)
		}
	}
	create("new@example.com")
}

// TestRouterMutationErrors проверяет неверные ID, тела, методы и ограничение размера PUT.
func TestRouterMutationErrors(t *testing.T) {
	router := newRouter()
	send := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, io.NopCloser(strings.NewReader(body)))
		req.ContentLength = -1
		router.ServeHTTP(w, req)
		return w
	}
	valid := `{"name":"Name","email":"a@b.co"}`
	if w := send("POST", "/api/users", valid); w.Code != 201 {
		t.Fatal(w.Code)
	}
	for _, method := range []string{"PUT", "DELETE"} {
		for _, id := range []string{"0", "-1", "abc", "%2B1", "%201", "9999999999999999999999999"} {
			if w := send(method, "/api/users/"+id, valid); w.Code != 400 {
				t.Errorf("%s %s: %d", method, id, w.Code)
			}
		}
		if w := send(method, "/api/users/999", valid); w.Code != 404 {
			t.Errorf("%s missing: %d", method, w.Code)
		}
		if w := send(method, "/api/users/", valid); w.Code != 404 {
			t.Errorf("%s empty: %d", method, w.Code)
		}
	}
	for _, body := range []string{"", "null", "[]", "{", valid + "{}", valid + " garbage", `{"name":123}`, `{"name":"Name"}`, `{"email":"a@b.co"}`, `{"name":"","email":"a@b.co"}`, `{"name":"Name","email":"bad"}`} {
		if w := send("PUT", "/api/users/1", body); w.Code != 400 {
			t.Errorf("body %q: %d", body, w.Code)
		}
	}
	if w := send("PUT", "/api/users/999", "{}"); w.Code != 400 {
		t.Errorf("invalid missing: %d", w.Code)
	}
	const limit = 1 << 20
	for _, extra := range []int{0, 1} {
		body := valid + strings.Repeat(" ", limit-len(valid)+extra)
		want := 200
		if extra == 1 {
			want = 400
		}
		if w := send("PUT", "/api/users/0001", body); w.Code != want {
			t.Errorf("boundary %d: %d", extra, w.Code)
		}
	}
	for _, path := range []string{"/api/users", "/api/users/1"} {
		if w := send("PATCH", path, ""); w.Code != 405 {
			t.Errorf("PATCH %s: %d", path, w.Code)
		}
	}
	if w := send("PATCH", "/unknown", ""); w.Code != 404 {
		t.Errorf("unknown: %d", w.Code)
	}
	if w := send("DELETE", "/api/users/0001", ""); w.Code != 204 {
		t.Errorf("leading zero delete: %d", w.Code)
	}
}
