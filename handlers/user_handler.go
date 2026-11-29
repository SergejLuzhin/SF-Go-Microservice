package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"example.com/go-project/models"
	"example.com/go-project/services"
)

const maxUserBody = 1 << 20

// userCreator описывает создание пользователя, необходимое обработчику.
type userCreator interface {
	Create(models.User) (models.User, error)
}

// UserHandler обрабатывает запросы пользователей через переданный сервис.
type UserHandler struct {
	service userCreator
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
