package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"example.com/go-project/models"
	"example.com/go-project/services"
	"github.com/gorilla/mux"
)

const maxUserBody = 1 << 20

// userService описывает операции создания и чтения пользователей для обработчика.
type userService interface {
	Create(models.User) (models.User, error)
	Get(int) (models.User, bool)
	List() []models.User
}

// List возвращает снимок пользователей в виде JSON-массива без гарантии порядка.
func (h *UserHandler) List(w http.ResponseWriter, r *http.Request) {
	users := h.service.List()
	if users == nil {
		users = []models.User{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(users)
}

// Get возвращает пользователя по положительному десятичному ID из маршрута.
func (h *UserHandler) Get(w http.ResponseWriter, r *http.Request) {
	raw := mux.Vars(r)["id"]
	if raw == "" {
		http.Error(w, "invalid user ID", http.StatusBadRequest)
		return
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			http.Error(w, "invalid user ID", http.StatusBadRequest)
			return
		}
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		http.Error(w, "invalid user ID", http.StatusBadRequest)
		return
	}
	user, ok := h.service.Get(id)
	if !ok {
		http.Error(w, "user not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(user)
}

// UserHandler обрабатывает запросы пользователей через переданный сервис.
type UserHandler struct {
	service userService
}

// NewUserHandler создаёт обработчик с общим сервисом пользователей.
func NewUserHandler(service *services.UserService) *UserHandler {
	return &UserHandler{service: service}
}

// Create принимает один JSON-объект и возвращает созданного пользователя.
func (h *UserHandler) Create(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxUserBody))
	if err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || raw == nil {
		http.Error(w, "invalid JSON object", http.StatusBadRequest)
		return
	}
	var user models.User
	if err := json.Unmarshal(body, &user); err != nil {
		http.Error(w, "invalid user", http.StatusBadRequest)
		return
	}
	saved, err := h.service.Create(user)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrEmailConflict):
			http.Error(w, "email already exists", http.StatusConflict)
		case errors.Is(err, services.ErrIDExhausted):
			http.Error(w, "internal server error", http.StatusInternalServerError)
		default:
			http.Error(w, "invalid user", http.StatusBadRequest)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(saved)
}
