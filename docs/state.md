# Текущее состояние

- Этап 16 завершён; следующий этап — 17, Docker-образ.
- Добавлен общий ограничитель `x/time/rate`: по умолчанию 1000 запросов/с и burst 5000, настройки через `RATE_LIMIT_RPS` и `RATE_LIMIT_BURST`. При исчерпании возвращается `429`, `GET /metrics` не ограничивается, отказы учитываются метриками.
- Изменены `main.go`, `go.mod`, `go.sum`, `utils/rate_limiter.go`, `utils/rate_limiter_test.go`, `rate_limit_test.go`, `stages/stage-16.md`, `docs/plan.md`, `docs/state.md`.
- Проверки: `gofmt` — PASS; `go build ./...` — PASS; `go test ./utils ./metrics` — PASS; `go test ./...` — PASS; `go test -race ./...` — PASS; `git diff --check` — PASS; проверки на реальном MinIO — PASS; независимая проверка — PASS.
- Нагрузочное тестирование и контейнерные сценарии — NOT_RUN, относятся к последующим этапам. Других проблем не выявлено.
- Следующий шаг — этап 17 после проверки изменений пользователем.
