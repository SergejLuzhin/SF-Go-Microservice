package models

import (
	"errors"
	"strings"
)

// User описывает пользователя с идентификатором, именем и адресом электронной почты.
type User struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// NormalizeAndValidate возвращает проверенную копию: краевые пробелы удаляются,
// ASCII-email приводится к нижнему регистру целиком и служит ключом уникальности.
// Поддерживаются только обычные ASCII-адреса с доменом минимум из двух меток;
// идентификатор и существование почтового ящика не проверяются.
func (u User) NormalizeAndValidate() (User, error) {
	normalized := u
	normalized.Name = strings.TrimSpace(u.Name)
	if normalized.Name == "" {
		return User{}, errors.New("name must not be empty")
	}
	email := strings.TrimSpace(u.Email)
	for i := 0; i < len(email); i++ {
		if email[i] >= 128 {
			return User{}, errors.New("invalid email")
		}
	}
	normalized.Email = strings.ToLower(email)
	if !validEmail(normalized.Email) {
		return User{}, errors.New("invalid email")
	}
	return normalized, nil
}

// validEmail проверяет ограниченный ASCII-формат адреса и длины его частей.
func validEmail(email string) bool {
	if len(email) > 254 || strings.Count(email, "@") != 1 {
		return false
	}
	parts := strings.SplitN(email, "@", 2)
	local, domain := parts[0], parts[1]
	if len(local) == 0 || len(local) > 64 || local[0] == '.' || local[len(local)-1] == '.' || strings.Contains(local, "..") {
		return false
	}
	for i := 0; i < len(local); i++ {
		c := local[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("!#$%&'*+-/=?^_`{|}~.", rune(c))) {
			return false
		}
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
