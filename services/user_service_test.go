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
