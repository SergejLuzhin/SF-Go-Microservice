package services

import (
	"errors"
	"math"
	"sync"

	"example.com/go-project/models"
)

// ErrEmailConflict обозначает занятый нормализованный адрес электронной почты.
var ErrEmailConflict = errors.New("email already exists")

// ErrIDExhausted обозначает исчерпание положительных идентификаторов.
var ErrIDExhausted = errors.New("user IDs exhausted")

// UserService хранит пользователей в памяти; после первого использования его нельзя копировать.
type UserService struct {
	mu     sync.RWMutex
	users  map[int]models.User
	emails map[string]int
	lastID int
}

// NewUserService создаёт пустое хранилище пользователей.
func NewUserService() *UserService {
	return &UserService{users: make(map[int]models.User), emails: make(map[string]int)}
}

// Create проверяет данные и атомарно сохраняет пользователя с новым ID, игнорируя входной ID.
func (s *UserService) Create(user models.User) (models.User, error) {
	normalized, err := user.NormalizeAndValidate()
	if err != nil {
		return models.User{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.emails[normalized.Email]; exists {
		return models.User{}, ErrEmailConflict
	}
	if s.lastID == math.MaxInt {
		return models.User{}, ErrIDExhausted
	}
	s.lastID++
	normalized.ID = s.lastID
	s.users[normalized.ID] = normalized
	s.emails[normalized.Email] = normalized.ID
	return normalized, nil
}

// Get возвращает копию пользователя по ID и признак его наличия.
func (s *UserService) Get(id int) (models.User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	user, ok := s.users[id]
	return user, ok
}

// List возвращает независимый снимок пользователей в неопределённом порядке.
func (s *UserService) List() []models.User {
	s.mu.RLock()
	defer s.mu.RUnlock()
	users := make([]models.User, 0, len(s.users))
	for _, user := range s.users {
		users = append(users, user)
	}
	return users
}
