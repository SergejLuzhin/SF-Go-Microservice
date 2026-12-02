package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"

	"example.com/go-project/models"
	"example.com/go-project/services"
	"github.com/gorilla/mux"
)

const maxUserBody = 1 << 20

// userService описывает операции управления пользователями для обработчика.
type userService interface {
	Create(models.User) (models.User, error)
	Get(int) (models.User, bool)
	List() []models.User
	Update(int, models.User) (models.User, error)
	Delete(int) error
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
	id, ok := parseUserID(w, r)
	if !ok {
		return
	}
	user, ok := h.service.Get(id)
	if !ok {
		http.Error(w, "user not found", http.StatusNotFound)
		return
	}
	h.auditEvent(services.EventRead, user.ID)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(user)
}

// parseUserID проверяет положительный десятичный идентификатор из маршрута.
func parseUserID(w http.ResponseWriter, r *http.Request) (int, bool) {
	raw := mux.Vars(r)["id"]
	if raw == "" {
		http.Error(w, "invalid user ID", http.StatusBadRequest)
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			http.Error(w, "invalid user ID", http.StatusBadRequest)
			return 0, false
		}
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		http.Error(w, "invalid user ID", http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

// UserHandler обрабатывает запросы пользователей через переданный сервис.
type UserHandler struct {
	service userService
	audit   interface{ Enqueue(services.Event) error }
	report  func(services.Event, error)
}

// NewUserHandler создаёт обработчик с общим сервисом пользователей.
func NewUserHandler(service *services.UserService) *UserHandler {
	return &UserHandler{service: service}
}

// SetAudit подключает очередь и диагностику отказов; настройка выполняется до обработки запросов.
func (h *UserHandler) SetAudit(queue interface{ Enqueue(services.Event) error }, report func(services.Event, error)) {
	h.audit = queue
	h.report = report
}

// auditEvent ставит событие без отката успешной операции при отказе очереди.
func (h *UserHandler) auditEvent(operation services.EventOperation, id int) {
	if h.audit == nil {
		return
	}
	event := services.Event{Operation: operation, UserID: id}
	if err := h.audit.Enqueue(event); err != nil {
		if h.report != nil {
			h.report(event, err)
		} else {
			log.Printf("audit enqueue operation=%s user_id=%d: %v", operation, id, err)
		}
	}
}

// Create принимает один JSON-объект и возвращает созданного пользователя.
func (h *UserHandler) Create(w http.ResponseWriter, r *http.Request) {
	user, ok := readUser(w, r)
	if !ok {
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
	h.auditEvent(services.EventCreate, saved.ID)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(saved)
}

// readUser читает один JSON-объект пользователя с ограничением размера тела.
func readUser(w http.ResponseWriter, r *http.Request) (models.User, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxUserBody))
	if err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return models.User{}, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || raw == nil {
		http.Error(w, "invalid JSON object", http.StatusBadRequest)
		return models.User{}, false
	}
	var user models.User
	if err := json.Unmarshal(body, &user); err != nil {
		http.Error(w, "invalid user", http.StatusBadRequest)
		return models.User{}, false
	}
	return user, true
}

// Update полностью заменяет данные пользователя, сохраняя идентификатор маршрута.
func (h *UserHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUserID(w, r)
	if !ok {
		return
	}
	user, ok := readUser(w, r)
	if !ok {
		return
	}
	saved, err := h.service.Update(id, user)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrEmailConflict):
			http.Error(w, "email already exists", http.StatusConflict)
		case errors.Is(err, services.ErrUserNotFound):
			http.Error(w, "user not found", http.StatusNotFound)
		default:
			http.Error(w, "invalid user", http.StatusBadRequest)
		}
		return
	}
	h.auditEvent(services.EventUpdate, saved.ID)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(saved)
}

// Delete удаляет пользователя по идентификатору из маршрута.
func (h *UserHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, ok := parseUserID(w, r)
	if !ok {
		return
	}
	if err := h.service.Delete(id); err != nil {
		if errors.Is(err, services.ErrUserNotFound) {
			http.Error(w, "user not found", http.StatusNotFound)
		} else {
			http.Error(w, "internal server error", http.StatusInternalServerError)
		}
		return
	}
	h.auditEvent(services.EventDelete, id)
	w.WriteHeader(http.StatusNoContent)
}
