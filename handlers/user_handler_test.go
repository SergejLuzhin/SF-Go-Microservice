package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/go-project/models"
	"example.com/go-project/services"
)

// failingCreator имитирует ошибку создания пользователя.
type failingCreator struct{ err error }

// Create возвращает заранее заданную ошибку сервиса.
func (f failingCreator) Create(models.User) (models.User, error) {
	return models.User{}, f.err
}

// Get возвращает отсутствие пользователя в тестовой заглушке.
func (f failingCreator) Get(int) (models.User, bool) { return models.User{}, false }

// List возвращает пустой список в тестовой заглушке.
func (f failingCreator) List() []models.User { return nil }

// Update возвращает заданную ошибку тестовой заглушки.
func (f failingCreator) Update(int, models.User) (models.User, error) {
	return models.User{}, f.err
}

// Delete возвращает заданную ошибку тестовой заглушки.
func (f failingCreator) Delete(int) error { return f.err }

// TestListNil проверяет представление пустого списка даже при nil от сервиса.
func TestListNil(t *testing.T) {
	response := httptest.NewRecorder()
	(&UserHandler{service: failingCreator{}}).List(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != "[]" {
		t.Fatalf("status %d, body %q", response.Code, response.Body.String())
	}
}

// TestCreate проверяет нормализацию, назначение ID и конфликт email.
func TestCreate(t *testing.T) {
	service := services.NewUserService()
	handler := NewUserHandler(service)
	request := httptest.NewRequest(http.MethodPost, "/api/users", strings.NewReader(`{"id":999,"name":" Name ","email":" A@Example.com "}`))
	response := httptest.NewRecorder()
	handler.Create(response, request)
	if response.Code != http.StatusCreated || response.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d headers %v", response.Code, response.Header())
	}
	var user models.User
	if err := json.Unmarshal(response.Body.Bytes(), &user); err != nil || user.ID <= 0 || user.ID == 999 || user.Name != "Name" || user.Email != "a@example.com" {
		t.Fatalf("user %#v, error %v", user, err)
	}
	if saved, ok := service.Get(user.ID); !ok || saved != user {
		t.Fatal("saved user differs")
	}
	response = httptest.NewRecorder()
	handler.Create(response, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"Other","email":"a@EXAMPLE.COM"}`)))
	if response.Code != http.StatusConflict || len(service.List()) != 1 {
		t.Fatalf("conflict status %d", response.Code)
	}
}

// TestCreateInvalid проверяет неверные данные и отсутствие побочных записей.
func TestCreateInvalid(t *testing.T) {
	for _, body := range []string{"", "null", "[]", "{", `{"name":123}`, `{"name":"","email":"a@b.co"}`, `{"name":"Name","email":"bad"}`, `{"name":"Name"}`, `{"name":"Name","email":"a@b.co"}{}`, `{"name":"Name","email":"a@b.co"} garbage`} {
		t.Run(body, func(t *testing.T) {
			service := services.NewUserService()
			response := httptest.NewRecorder()
			NewUserHandler(service).Create(response, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
			if response.Code != http.StatusBadRequest || len(service.List()) != 0 {
				t.Fatalf("status %d, users %v", response.Code, service.List())
			}
		})
	}
}

// TestCreateBodyLimit проверяет точную границу тела и превышение без Content-Length.
func TestCreateBodyLimit(t *testing.T) {
	base := `{"name":"Name","email":"a@b.co"}`
	for _, extra := range []int{0, 1} {
		service := services.NewUserService()
		body := base + strings.Repeat(" ", maxUserBody-len(base)+extra)
		request := httptest.NewRequest(http.MethodPost, "/", io.NopCloser(strings.NewReader(body)))
		request.ContentLength = -1
		response := httptest.NewRecorder()
		NewUserHandler(service).Create(response, request)
		want := http.StatusCreated
		if extra != 0 {
			want = http.StatusBadRequest
		}
		if response.Code != want || len(service.List()) != 1-extra {
			t.Fatalf("extra %d: status %d", extra, response.Code)
		}
	}
}

// TestCreateInternalError проверяет отображение исчерпания ID как внутренней ошибки.
func TestCreateInternalError(t *testing.T) {
	h := &UserHandler{service: failingCreator{err: errors.Join(services.ErrIDExhausted, errors.New("detail"))}}
	response := httptest.NewRecorder()
	h.Create(response, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"Name","email":"a@b.co"}`)))
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", response.Code)
	}
}
