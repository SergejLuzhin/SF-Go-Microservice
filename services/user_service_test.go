package services

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"

	"example.com/go-project/models"
)

// TestUserServiceCreateAndRead проверяет создание, поиск, снимки и ошибки данных.
func TestUserServiceCreateAndRead(t *testing.T) {
	s := NewUserService()
	if list := s.List(); len(list) != 0 {
		t.Fatalf("initial list: %v", list)
	}
	input := models.User{ID: 99, Name: " Name ", Email: " A@Example.COM "}
	first, err := s.Create(input)
	if err != nil || first.ID <= 0 || first.ID == input.ID || first.Name != "Name" || first.Email != "a@example.com" {
		t.Fatalf("created %#v: %v", first, err)
	}
	if input.Name != " Name " || input.ID != 99 {
		t.Fatal("input was modified")
	}
	snapshot := s.List()
	snapshot[0].Name = "changed"
	second, err := s.Create(models.User{Name: "Two", Email: "b@example.com"})
	if err != nil || second.ID == first.ID || second.ID <= 0 {
		t.Fatalf("created %#v: %v", second, err)
	}
	if len(snapshot) != 1 {
		t.Fatal("snapshot changed")
	}
	if got, ok := s.Get(first.ID); !ok || got != first {
		t.Fatalf("get = %#v, %v", got, ok)
	}
	for _, id := range []int{0, -1, 999} {
		if _, ok := s.Get(id); ok {
			t.Fatalf("unexpected ID %d", id)
		}
	}
	if len(s.List()) != 2 {
		t.Fatal("unexpected list length")
	}
	if _, err := s.Create(models.User{Name: "Duplicate", Email: " a@EXAMPLE.com "}); !errors.Is(err, ErrEmailConflict) {
		t.Fatalf("conflict = %v", err)
	}
	for _, user := range []models.User{{Name: " ", Email: "c@example.com"}, {Name: "Name", Email: "invalid"}} {
		if _, err := s.Create(user); err == nil || errors.Is(err, ErrEmailConflict) {
			t.Fatalf("validation error = %v", err)
		}
	}
	if len(s.List()) != 2 {
		t.Fatal("failed creates changed list")
	}
	if _, err := s.Create(models.User{Name: "Three", Email: "c@example.com"}); err != nil {
		t.Fatal(err)
	}
}

// TestUserServiceConcurrentCreate проверяет уникальные ID и согласованность конкурентных чтений.
func TestUserServiceConcurrentCreate(t *testing.T) {
	s := NewUserService()
	const count = 100
	start := make(chan struct{})
	results := make(chan models.User, count)
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			user, err := s.Create(models.User{Name: "User", Email: fmt.Sprintf("u%d@example.com", i)})
			if err != nil {
				errs <- err
				return
			}
			s.List()
			s.Get(user.ID)
			results <- user
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	seen := make(map[int]bool)
	for user := range results {
		if user.ID <= 0 || seen[user.ID] {
			t.Fatalf("duplicate ID %d", user.ID)
		}
		seen[user.ID] = true
		if got, ok := s.Get(user.ID); !ok || got != user {
			t.Fatalf("missing user %#v", user)
		}
	}
	if len(seen) != count || len(s.List()) != count {
		t.Fatalf("created %d users", len(seen))
	}
}

// TestUserServiceConcurrentDuplicate проверяет атомарность проверки нормализованного email.
func TestUserServiceConcurrentDuplicate(t *testing.T) {
	s := NewUserService()
	const count = 100
	start := make(chan struct{})
	results := make(chan error, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			email := " SAME@example.com "
			if i%2 == 0 {
				email = "same@EXAMPLE.COM"
			}
			_, err := s.Create(models.User{Name: "User", Email: email})
			results <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !errors.Is(err, ErrEmailConflict) {
			t.Fatal(err)
		}
	}
	if success != 1 || len(s.List()) != 1 {
		t.Fatalf("successes = %d, users = %d", success, len(s.List()))
	}
}

// TestUserServiceIDExhaustion проверяет отсутствие переполнения и побочных записей.
func TestUserServiceIDExhaustion(t *testing.T) {
	s := NewUserService()
	s.lastID = math.MaxInt - 1
	user, err := s.Create(models.User{Name: "Last", Email: "last@example.com"})
	if err != nil || user.ID != math.MaxInt {
		t.Fatalf("last user = %#v, error = %v", user, err)
	}
	if _, err := s.Create(models.User{Name: "Next", Email: "next@example.com"}); !errors.Is(err, ErrIDExhausted) {
		t.Fatalf("exhaustion = %v", err)
	}
	if len(s.List()) != 1 || len(s.emails) != 1 {
		t.Fatal("exhaustion changed storage")
	}
}

// TestUserServiceUpdateDelete проверяет изменения, конфликты и освобождение email.
func TestUserServiceUpdateDelete(t *testing.T) {
	s := NewUserService()
	first, _ := s.Create(models.User{Name: "First", Email: "first@example.com"})
	second, _ := s.Create(models.User{Name: "Second", Email: "second@example.com"})
	updated, err := s.Update(first.ID, models.User{ID: 999, Name: " New ", Email: " FIRST@EXAMPLE.COM "})
	if err != nil || updated.ID != first.ID || updated.Name != "New" || updated.Email != first.Email {
		t.Fatalf("update = %#v, %v", updated, err)
	}
	if _, err := s.Create(models.User{Name: "Duplicate", Email: first.Email}); !errors.Is(err, ErrEmailConflict) {
		t.Fatalf("same email index lost: %v", err)
	}
	if _, err := s.Update(first.ID, models.User{Name: "Conflict", Email: " SECOND@EXAMPLE.COM "}); !errors.Is(err, ErrEmailConflict) {
		t.Fatalf("conflict = %v", err)
	}
	if got, _ := s.Get(first.ID); got != updated {
		t.Fatal("conflict changed first user")
	}
	if got, _ := s.Get(second.ID); got != second {
		t.Fatal("conflict changed second user")
	}
	if len(s.List()) != 2 {
		t.Fatal("update changed list size")
	}
	found := false
	for _, user := range s.List() {
		if user == updated {
			found = true
		}
	}
	if !found {
		t.Fatal("updated user missing from list")
	}
	for _, user := range []models.User{{Name: "", Email: "free@example.com"}, {Name: "Name", Email: "bad"}} {
		if _, err := s.Update(first.ID, user); err == nil || errors.Is(err, ErrEmailConflict) {
			t.Fatalf("validation = %v", err)
		}
	}
	if got, ok := s.Get(first.ID); !ok || got != updated {
		t.Fatal("validation changed user")
	}
	if len(s.List()) != 2 {
		t.Fatal("validation changed list")
	}
	if _, err := s.Create(models.User{Name: "Free", Email: "free@example.com"}); err != nil {
		t.Fatalf("validation reserved email: %v", err)
	}
	assertUserIndexes(t, s)
	changed, err := s.Update(first.ID, models.User{Name: "Changed", Email: "new@example.com"})
	if err != nil || changed.ID != first.ID {
		t.Fatalf("change = %#v, %v", changed, err)
	}
	reused, err := s.Create(models.User{Name: "Reuse", Email: first.Email})
	if err != nil || reused.ID == first.ID {
		t.Fatalf("reuse = %#v, %v", reused, err)
	}
	if err := s.Delete(first.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get(first.ID); ok {
		t.Fatal("deleted user still exists")
	}
	for _, user := range s.List() {
		if user.ID == first.ID {
			t.Fatal("deleted user remains in list")
		}
	}
	if _, err := s.Create(models.User{Name: "Reuse", Email: changed.Email}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{first.ID, 0, -1, 999} {
		if err := s.Delete(id); !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("delete %d: %v", id, err)
		}
		if _, err := s.Update(id, models.User{Name: "Name", Email: "free@example.com"}); !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("update %d: %v", id, err)
		}
	}
	assertUserIndexes(t, s)
}

// assertUserIndexes проверяет взаимное соответствие пользователей и индекса email.
func assertUserIndexes(t *testing.T, s *UserService) {
	t.Helper()
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.users) != len(s.emails) {
		t.Fatalf("users = %d, emails = %d", len(s.users), len(s.emails))
	}
	for id, user := range s.users {
		if owner, ok := s.emails[user.Email]; !ok || owner != id || user.ID != id {
			t.Fatalf("inconsistent user: %#v", user)
		}
	}
}

// TestConcurrentUpdateConflict проверяет атомарность конкурирующих обновлений одного email.
func TestConcurrentUpdateConflict(t *testing.T) {
	s := NewUserService()
	const count = 50
	users := make([]models.User, count)
	for i := range users {
		users[i], _ = s.Create(models.User{Name: "User", Email: fmt.Sprintf("old%d@example.com", i)})
	}
	start := make(chan struct{})
	results := make(chan error, count)
	var wg sync.WaitGroup
	for _, user := range users {
		wg.Add(1)
		go func(user models.User) {
			defer wg.Done()
			<-start
			_, err := s.Update(user.ID, models.User{Name: "User", Email: " SHARED@EXAMPLE.COM "})
			results <- err
		}(user)
	}
	close(start)
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !errors.Is(err, ErrEmailConflict) {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatalf("successes = %d", success)
	}
	for _, user := range users {
		current, ok := s.Get(user.ID)
		if !ok {
			t.Fatal("user disappeared")
		}
		if current.Email == user.Email {
			if _, err := s.Create(models.User{Name: "Duplicate", Email: user.Email}); !errors.Is(err, ErrEmailConflict) {
				t.Fatalf("loser email not reserved: %v", err)
			}
		}
	}
	assertUserIndexes(t, s)
}

// TestConcurrentMixedOperations проверяет согласованность индексов при смешанных операциях.
func TestConcurrentMixedOperations(t *testing.T) {
	s := NewUserService()
	const count = 100
	users := make([]models.User, count)
	for i := range users {
		users[i], _ = s.Create(models.User{Name: "User", Email: fmt.Sprintf("u%d@example.com", i)})
	}
	start := make(chan struct{})
	// outcomes собирает ошибки конкурентных операций одного пользователя.
	type outcomes struct {
		deleteErr error
		updateErr error
		createErr error
	}
	results := make([]outcomes, count)
	var wg sync.WaitGroup
	for i, user := range users {
		wg.Add(3)
		go func(i int, user models.User) {
			defer wg.Done()
			<-start
			results[i].deleteErr = s.Delete(user.ID)
		}(i, user)
		go func(i int, user models.User) {
			defer wg.Done()
			<-start
			_, results[i].updateErr = s.Update(user.ID, models.User{Name: "Updated", Email: fmt.Sprintf("new%d@example.com", i)})
		}(i, user)
		go func(i int, user models.User) {
			defer wg.Done()
			<-start
			_, results[i].createErr = s.Create(models.User{Name: "Other", Email: user.Email})
			s.Get(user.ID)
			s.List()
		}(i, user)
	}
	close(start)
	wg.Wait()
	for i, result := range results {
		if result.deleteErr != nil || (result.updateErr != nil && !errors.Is(result.updateErr, ErrUserNotFound)) ||
			(result.createErr != nil && !errors.Is(result.createErr, ErrEmailConflict)) {
			t.Fatalf("operation %d: %#v", i, result)
		}
	}
	assertUserIndexes(t, s)
}
