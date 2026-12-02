package utils

import (
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestRateConfig проверяет значения по умолчанию и ошибочные параметры окружения.
func TestRateConfig(t *testing.T) {
	for _, key := range []string{"RATE_LIMIT_RPS", "RATE_LIMIT_BURST"} {
		old, ok := os.LookupEnv(key)
		os.Unsetenv(key)
		t.Cleanup(func() {
			if ok {
				os.Setenv(key, old)
			} else {
				os.Unsetenv(key)
			}
		})
	}
	config, err := LoadRateConfig()
	if err != nil || config.RPS != 1000 || config.Burst != 5000 {
		t.Fatalf("default %#v %v", config, err)
	}
	for _, tc := range []struct{ key, value string }{
		{"RATE_LIMIT_RPS", ""}, {"RATE_LIMIT_RPS", "NaN"}, {"RATE_LIMIT_RPS", "Inf"}, {"RATE_LIMIT_RPS", "0"}, {"RATE_LIMIT_RPS", "-1"}, {"RATE_LIMIT_RPS", "x"}, {"RATE_LIMIT_RPS", "1e999"},
		{"RATE_LIMIT_BURST", ""}, {"RATE_LIMIT_BURST", "0"}, {"RATE_LIMIT_BURST", "-1"}, {"RATE_LIMIT_BURST", "1.5"}, {"RATE_LIMIT_BURST", "999999999999999999999999"},
	} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if _, err := LoadRateConfig(); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
	t.Setenv("RATE_LIMIT_RPS", "2.5")
	t.Setenv("RATE_LIMIT_BURST", "3")
	config, err = LoadRateConfig()
	if err != nil || config.RPS != 2.5 || config.Burst != 3 {
		t.Fatalf("configured %#v %v", config, err)
	}
}

// TestRateLimiterRecovery проверяет исчерпание, отсутствие вызова и пополнение токенов.
func TestRateLimiterRecovery(t *testing.T) {
	var calls atomic.Int32
	h := NewRateLimiter(RateConfig{RPS: 20, Burst: 1}).Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(204) }))
	request := func() int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		return w.Code
	}
	if request() != 204 || request() != 429 || calls.Load() != 1 {
		t.Fatal("unexpected initial limit")
	}
	deadline := time.Now().Add(time.Second)
	for request() != 204 {
		if time.Now().After(deadline) {
			t.Fatal("token did not recover")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestRateLimiterConcurrent проверяет общий запас при конкурентных запросах.
func TestRateLimiterConcurrent(t *testing.T) {
	h := NewRateLimiter(RateConfig{RPS: 0.000001, Burst: 7}).Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	var success atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
			if w.Code == 204 {
				success.Add(1)
			} else if w.Code != 429 {
				t.Errorf("status %d", w.Code)
			}
		}()
	}
	wg.Wait()
	if success.Load() != 7 {
		t.Fatalf("successes %d", success.Load())
	}
}
