# Trader (Dzengi triangular arb) — Go learning project

MVP:
- Realtime мониторинг (через REST polling) лучших bid/ask по выбранным символам
- Расчёт треугольных возможностей (net после fee/slippage)
- Paper execution (симуляция 3‑шага)
- Веб‑панель (SSR) + SSE обновления
- История в PostgreSQL

## Разработка

### Линтеры и инструменты

Используем [golangci-lint](https://golangci-lint.run/) для комплексной проверки кода:

```bash
# Установка инструментов разработки (один раз)
make install-tools

# Или вручную:
go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest
go install golang.org/x/tools/cmd/goimports@latest

# Запуск линтеров
make lint

# Автоисправление (где возможно)
make lint-fix

# Форматирование кода
make fmt

# Проверка типов
make vet
```

       Конфигурация линтеров в `.golangci.yml`. Включает ~40 линтеров:
       - **Безопасность**: `gosec`, `errcheck`, `bodyclose`
       - **Качество**: `govet`, `staticcheck`, `unused`, `errorlint`
       - **Стиль**: `goimports`, `gofmt`, `whitespace`, `revive`, `godot`
       - **Производительность**: `ineffassign`, `gocritic`, `prealloc`
       - **Анализ**: `gocognit`, `gocyclo`, `mnd`, `durationcheck`

## Быстрый старт

### 1) Поднять PostgreSQL

Используйте docker compose:

```bash
docker compose up -d
```

### 2) Настроить конфиг

Скопируйте пример:

```bash
cp configs/config.example.yaml configs/config.yaml
```

Отредактируйте `configs/config.yaml` под себя.

### 3) Запуск

Используйте Makefile для удобства:

```bash
# Показать доступные команды
make help

# Запуск с PostgreSQL
make run-demo

# Только приложение (PostgreSQL должен быть запущен отдельно)
make run

# Или вручную:
go run ./cmd/trader
```

Откройте:
- `http://localhost:8080/`

### 4) Разработка

```bash
# Форматирование кода
make fmt

# Проверка линтерами
make lint

# Автоисправление линтеров
make lint-fix

# Проверка типов
make vet

# Сборка
make build
```

## Примечания по API Dzengi
- Общая информация по REST (base URLs, подпись, timestamp): `https://dzengi.com/ru/general-rest-api-information`
- Swagger: `https://apitradedoc.dzengi.com/swagger-ui.html#/`

