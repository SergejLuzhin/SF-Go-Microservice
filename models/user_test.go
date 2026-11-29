package models

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestUserJSON проверяет точный состав JSON-полей и обратное декодирование.
func TestUserJSON(t *testing.T) {
	user := User{Name: "Имя", Email: "a@b.co"}
	data, err := json.Marshal(user)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fields, map[string]any{"id": float64(0), "name": "Имя", "email": "a@b.co"}) {
		t.Fatalf("fields: %#v", fields)
	}
	var decoded User
	if err := json.Unmarshal(data, &decoded); err != nil || decoded != user {
		t.Fatalf("decoded = %#v, error = %v", decoded, err)
	}
}

// TestNormalizeAndValidate проверяет нормализацию, неизменность входа и идемпотентность.
func TestNormalizeAndValidate(t *testing.T) {
	input := User{ID: 7, Name: "\u2003 Иван  Петров \t", Email: "  A.B+TAG@Example.COM "}
	got, err := input.NormalizeAndValidate()
	if err != nil {
		t.Fatal(err)
	}
	want := User{ID: 7, Name: "Иван  Петров", Email: "a.b+tag@example.com"}
	if got != want || input.Name != "\u2003 Иван  Петров \t" || input.Email != "  A.B+TAG@Example.COM " {
		t.Fatalf("got %#v, input %#v", got, input)
	}
	again, err := got.NormalizeAndValidate()
	if err != nil || again != got {
		t.Fatalf("again %#v, error %v", again, err)
	}
}

// TestInvalidUsers проверяет отклонение пустых имён и недопустимых адресов.
func TestInvalidUsers(t *testing.T) {
	for _, name := range []string{"", " \u2003\t"} {
		user := User{Name: name, Email: "a@b.co"}
		if _, err := user.NormalizeAndValidate(); err == nil {
			t.Errorf("accepted name %q", name)
		}
	}
	for _, email := range []string{"", "abc", "@b.co", "a@", "a@@b.co", "a b@c.co", "ю@b.co", "a\n@b.co", "Name <a@b.co>", `"a"@b.co`, "a(comment)@b.co", "a@b", "a@b..co", "a@-b.co", "a@b-.co", ".a@b.co", "a.@b.co", "a..b@b.co", "a@b.c_"} {
		t.Run(email, func(t *testing.T) {
			user := User{Name: " Name ", Email: email}
			before := user
			result, err := user.NormalizeAndValidate()
			if err == nil || user != before || result != (User{}) {
				t.Fatalf("result %#v, input %#v, error %v", result, user, err)
			}
		})
	}
}

// TestEmailBoundaries проверяет предельные длины локальной части, меток и адреса.
func TestEmailBoundaries(t *testing.T) {
	domain := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 61)
	for _, tc := range []struct {
		email string
		valid bool
	}{
		{"a@b.c", true},
		{strings.Repeat("a", 64) + "@b.co", true},
		{strings.Repeat("a", 65) + "@b.co", false},
		{"a@" + strings.Repeat("b", 63) + ".co", true},
		{"a@" + strings.Repeat("b", 64) + ".co", false},
		{strings.Repeat("a", 64) + "@" + domain, true},
		{strings.Repeat("a", 64) + "@" + domain + "c", false},
	} {
		_, err := (User{Name: "Name", Email: tc.email}).NormalizeAndValidate()
		if (err == nil) != tc.valid {
			t.Errorf("length %d, email %q: %v", len(tc.email), tc.email, err)
		}
	}
}
