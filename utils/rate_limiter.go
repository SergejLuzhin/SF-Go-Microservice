package utils

import (
	"errors"
	"math"
	"net/http"
	"os"
	"strconv"

	"golang.org/x/time/rate"
)

// RateConfig задаёт скорость пополнения и максимальный запас токенов экземпляра.
type RateConfig struct {
	RPS   float64
	Burst int
}

// LoadRateConfig читает RATE_LIMIT_RPS и RATE_LIMIT_BURST или применяет стандартные значения.
func LoadRateConfig() (RateConfig, error) {
	config := RateConfig{RPS: 1000, Burst: 5000}
	if value, ok := os.LookupEnv("RATE_LIMIT_RPS"); ok {
		parsed, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed <= 0 {
			return RateConfig{}, errors.New("invalid RATE_LIMIT_RPS")
		}
		config.RPS = parsed
	}
	if value, ok := os.LookupEnv("RATE_LIMIT_BURST"); ok {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed <= 0 {
			return RateConfig{}, errors.New("invalid RATE_LIMIT_BURST")
		}
		config.Burst = parsed
	}
	return config, nil
}

// RateLimiter ограничивает общий поток запросов одного экземпляра приложения.
type RateLimiter struct{ limiter *rate.Limiter }

// NewRateLimiter создаёт ограничитель с заданным запасом и скоростью пополнения.
func NewRateLimiter(config RateConfig) *RateLimiter {
	return &RateLimiter{limiter: rate.NewLimiter(rate.Limit(config.RPS), config.Burst)}
}

// Middleware отклоняет запрос без токена, не вызывая следующий обработчик.
func (l *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/metrics" {
			next.ServeHTTP(w, r)
			return
		}
		if !l.limiter.Allow() {
			http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}
