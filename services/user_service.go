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

// ErrUserNotFound обозначает отсутствие пользователя с указанным идентификатором.
var ErrUserNotFound = errors.New("user not found")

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

// Update заменяет данные пользователя; валидация выполняется до проверки существования ID.
// Идентификатор берётся из аргумента id, а не из входной структуры.
func (s *UserService) Update(id int, user models.User) (models.User, error) {
	normalized, err := user.NormalizeAndValidate()
	if err != nil {
		return models.User{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	existing, ok := s.users[id]
	if !ok {
		return models.User{}, ErrUserNotFound
	}
	if owner, exists := s.emails[normalized.Email]; exists && owner != id {
		return models.User{}, ErrEmailConflict
	}
	if existing.Email != normalized.Email {
		delete(s.emails, existing.Email)
	}
	normalized.ID = id
	s.users[id] = normalized
	s.emails[normalized.Email] = id
	return normalized, nil
}

// Delete удаляет пользователя и освобождает его адрес; идентификаторы не переиспользуются.
func (s *UserService) Delete(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.users[id]
	if !ok {
		return ErrUserNotFound
	}
	delete(s.users, id)
	delete(s.emails, user.Email)
	return nil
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
