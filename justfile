set windows-shell := ["powershell.exe", "-NoLogo", "-NoProfile", "-Command"]

migrations_dir := "internal/storage/postgres/migrations"
migrator_dsn := env_var_or_default("LEXDAG_MIGRATOR_DSN", "postgres://lexdag_migrator:lexdag_dev_migrator_password@localhost:5432/lexdag?sslmode=disable")
app_dsn := env_var_or_default("LEXDAG_APP_DSN", "postgres://lexdag_app:lexdag_dev_app_password@localhost:5432/lexdag?sslmode=disable")
superuser_dsn := env_var_or_default("LEXDAG_SUPERUSER_DSN", "postgres://postgres:lexdag_dev_postgres_password@localhost:5432/lexdag?sslmode=disable")

# Lista las recetas disponibles
default:
    @just --list

# Valida estructura SDD de todas las especificaciones en docs/specs/
check-spec:
    go run ./cmd/guardrails check-spec

# Ejecuta las compuertas de arquitectura, RLS, inmutabilidad y CLI
check-guardrails:
    go run ./cmd/guardrails check-guardrails

# Ejecuta linters y compuertas estáticas (golangci-lint v2 + depguard)
lint:
    golangci-lint run

# Ejecuta la suite de pruebas con detector de carreras
test:
    go test -race ./...

# Verifica vulnerabilidades conocidas usando tools.mod aislado
vuln:
    go tool -modfile tools.mod govulncheck ./...

# Levanta PostgreSQL 17 con pgvector y espera a que esté saludable
db-up:
    docker compose up -d --wait postgres

# Detiene y elimina el entorno PostgreSQL 17 local junto con su volumen de datos
db-down:
    docker compose down -v

# Aplica todas las migraciones goose pendientes usando lexdag_migrator
migrate-up:
    go tool -modfile tools.mod goose -dir {{migrations_dir}} postgres "{{migrator_dsn}}" up

# Revierte la última migración goose aplicada usando lexdag_migrator
migrate-down:
    go tool -modfile tools.mod goose -dir {{migrations_dir}} postgres "{{migrator_dsn}}" down

# Muestra el estado de las migraciones goose en PostgreSQL
migrate-status:
    go tool -modfile tools.mod goose -dir {{migrations_dir}} postgres "{{migrator_dsn}}" status

# Genera código tipado Go desde consultas SQL mediante sqlc v2 (tools.mod)
sqlc-gen:
    go tool -modfile tools.mod sqlc generate

# Valida consultas SQL con reglas CEL estáticas de sqlc vet sin requerir BD viva
sqlc-vet:
    go tool -modfile tools.mod sqlc vet

# Ejecuta pruebas de integración contra PostgreSQL 17 real (exige BD viva)
[windows]
test-integration:
    $env:LEXDAG_REQUIRE_DB_TESTS = "1"; $env:LEXDAG_TEST_APP_DSN = "{{app_dsn}}"; $env:LEXDAG_TEST_MIGRATOR_DSN = "{{migrator_dsn}}"; $env:LEXDAG_TEST_SUPERUSER_DSN = "{{superuser_dsn}}"; go test -p 1 -race -v ./internal/storage/postgres/... ./internal/auth/... ./internal/repo/... ./internal/httpapi/... ./cmd/lexdagd/...

[unix]
test-integration:
    LEXDAG_REQUIRE_DB_TESTS=1 LEXDAG_TEST_APP_DSN="{{app_dsn}}" LEXDAG_TEST_MIGRATOR_DSN="{{migrator_dsn}}" LEXDAG_TEST_SUPERUSER_DSN="{{superuser_dsn}}" go test -p 1 -race -v ./internal/storage/postgres/... ./internal/auth/... ./internal/repo/... ./internal/httpapi/... ./cmd/lexdagd/...

# Ejecuta el pipeline local completo equivalente a CI
ci: check-spec check-guardrails sqlc-vet lint test vuln

# Ejecuta benchmarks del núcleo (1k y 10k cláusulas) en formato compatible con benchstat
bench:
    go test -run='^$' -bench=Benchmark -benchmem -count=3 ./internal/domain/dag/...
