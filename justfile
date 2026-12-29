set windows-shell := ["powershell.exe", "-NoLogo", "-NoProfile", "-Command"]

migrations_dir := "internal/storage/postgres/migrations"
migrator_dsn := env_var_or_default("LEXDAG_MIGRATOR_DSN", "postgres://lexdag_migrator:lexdag_dev_migrator_password@localhost:5432/lexdag?sslmode=disable")
app_dsn := env_var_or_default("LEXDAG_APP_DSN", "postgres://lexdag_app:lexdag_dev_app_password@localhost:5432/lexdag?sslmode=disable")
worker_dsn := env_var_or_default("LEXDAG_WORKER_DSN", "postgres://lexdag_worker:lexdag_dev_worker_password@localhost:5432/lexdag?sslmode=disable")
superuser_dsn := env_var_or_default("LEXDAG_SUPERUSER_DSN", "postgres://postgres:lexdag_dev_postgres_password@localhost:5432/lexdag?sslmode=disable")
s3_endpoint := env_var_or_default("LEXDAG_S3_ENDPOINT", "http://localhost:9000")
s3_region := env_var_or_default("LEXDAG_S3_REGION", "us-east-1")
s3_bucket := env_var_or_default("LEXDAG_S3_BUCKET", "lexdag-evidence-test")
s3_dev_bucket := env_var_or_default("LEXDAG_S3_BUCKET", "lexdag-evidence-dev")
s3_access_key := env_var_or_default("LEXDAG_S3_ACCESS_KEY_ID", "lexdag_dev_minio")
s3_secret_key := env_var_or_default("LEXDAG_S3_SECRET_ACCESS_KEY", "lexdag_dev_minio_password")

# Lista las recetas disponibles
default:
    @just --list

# Valida estructura SDD de todas las especificaciones en docs/specs/
check-spec:
    go run ./cmd/guardrails check-spec

# Ejecuta las compuertas de arquitectura, RLS, inmutabilidad y CLI
check-guardrails:
    go run ./cmd/guardrails check-guardrails

# Valida reglas de calidad y anti-flakiness de la suite Playwright en web/e2e/
check-e2e-quality:
    go run ./cmd/guardrails check-e2e-quality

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

# Levanta MinIO local compatible con S3 y espera a que esté saludable
minio-up:
    docker compose up -d --wait minio

# Levanta PostgreSQL 17 y MinIO locales
infra-up:
    docker compose up -d --wait postgres minio

# Levanta grafana/otel-lgtm local (perfil Compose observability) para trazas, métricas y logs
obs-up:
    docker compose --profile observability up -d --wait otel-lgtm

# Detiene el stack local de observabilidad grafana/otel-lgtm
obs-down:
    docker compose --profile observability stop otel-lgtm

# Construye la imagen Docker multi-stage no-root de lexdagd
docker-build:
    docker build -t lexdagd:local .

# Siembra de forma idempotente el dataset demostrativo CC BY 4.0 (solo desarrollo local)
[windows]
seed:
    $env:LEXDAG_ALLOW_DEMO_SEED = "true"; $env:LEXDAG_APP_DSN = "{{app_dsn}}"; $env:LEXDAG_S3_ENDPOINT = "{{s3_endpoint}}"; $env:LEXDAG_S3_REGION = "{{s3_region}}"; $env:LEXDAG_S3_BUCKET = "{{s3_dev_bucket}}"; $env:LEXDAG_S3_ACCESS_KEY_ID = "{{s3_access_key}}"; $env:LEXDAG_S3_SECRET_ACCESS_KEY = "{{s3_secret_key}}"; go run ./cmd/lexdagd seed

[unix]
seed:
    LEXDAG_ALLOW_DEMO_SEED=true LEXDAG_APP_DSN="{{app_dsn}}" LEXDAG_S3_ENDPOINT="{{s3_endpoint}}" LEXDAG_S3_REGION="{{s3_region}}" LEXDAG_S3_BUCKET="{{s3_dev_bucket}}" LEXDAG_S3_ACCESS_KEY_ID="{{s3_access_key}}" LEXDAG_S3_SECRET_ACCESS_KEY="{{s3_secret_key}}" go run ./cmd/lexdagd seed

# Ejecuta la suite de evaluación comparativa RAG (full_context vs fts vs vector vs rrf) con proveedor fake y compuertas CI
[windows]
eval-rag:
    $env:LEXDAG_ALLOW_EVAL = "true"; $env:LEXDAG_APP_DSN = "{{app_dsn}}"; go run ./cmd/lexdagd eval-rag --provider fake --check-thresholds

[unix]
eval-rag:
    LEXDAG_ALLOW_EVAL=true LEXDAG_APP_DSN="{{app_dsn}}" go run ./cmd/lexdagd eval-rag --provider fake --check-thresholds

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

# Ejecuta pruebas de integración contra PostgreSQL 17 y MinIO reales
[windows]
test-integration:
    $env:LEXDAG_REQUIRE_DB_TESTS = "1"; $env:LEXDAG_REQUIRE_S3_TESTS = "1"; $env:LEXDAG_TEST_APP_DSN = "{{app_dsn}}"; $env:LEXDAG_TEST_WORKER_DSN = "{{worker_dsn}}"; $env:LEXDAG_TEST_MIGRATOR_DSN = "{{migrator_dsn}}"; $env:LEXDAG_TEST_SUPERUSER_DSN = "{{superuser_dsn}}"; $env:LEXDAG_TEST_S3_ENDPOINT = "{{s3_endpoint}}"; $env:LEXDAG_TEST_S3_REGION = "{{s3_region}}"; $env:LEXDAG_TEST_S3_BUCKET = "{{s3_bucket}}"; $env:LEXDAG_TEST_S3_ACCESS_KEY_ID = "{{s3_access_key}}"; $env:LEXDAG_TEST_S3_SECRET_ACCESS_KEY = "{{s3_secret_key}}"; go test -p 1 -race -v ./internal/storage/postgres/... ./internal/storage/blobs/... ./internal/outbox/... ./internal/ai/... ./internal/rag/... ./internal/auth/... ./internal/repo/... ./internal/evidence/... ./internal/pr/... ./internal/httpapi/... ./internal/mcpserver/... ./internal/cli/... ./internal/seed/... ./cmd/lexdagd/...

[unix]
test-integration:
    LEXDAG_REQUIRE_DB_TESTS=1 LEXDAG_REQUIRE_S3_TESTS=1 LEXDAG_TEST_APP_DSN="{{app_dsn}}" LEXDAG_TEST_WORKER_DSN="{{worker_dsn}}" LEXDAG_TEST_MIGRATOR_DSN="{{migrator_dsn}}" LEXDAG_TEST_SUPERUSER_DSN="{{superuser_dsn}}" LEXDAG_TEST_S3_ENDPOINT="{{s3_endpoint}}" LEXDAG_TEST_S3_REGION="{{s3_region}}" LEXDAG_TEST_S3_BUCKET="{{s3_bucket}}" LEXDAG_TEST_S3_ACCESS_KEY_ID="{{s3_access_key}}" LEXDAG_TEST_S3_SECRET_ACCESS_KEY="{{s3_secret_key}}" go test -p 1 -race -v ./internal/storage/postgres/... ./internal/storage/blobs/... ./internal/outbox/... ./internal/ai/... ./internal/rag/... ./internal/auth/... ./internal/repo/... ./internal/evidence/... ./internal/pr/... ./internal/httpapi/... ./internal/mcpserver/... ./internal/cli/... ./internal/seed/... ./cmd/lexdagd/...

# Ejecuta el pipeline local completo equivalente a CI
ci: check-spec check-guardrails sqlc-vet lint test vuln

# Instala dependencias de la UI web con lockfile determinístico
web-install:
    npm --prefix web ci

# Regenera el esquema OpenAPI 3.1 offline y los tipos TypeScript de web/
web-gen-api:
    go run ./cmd/lexdagd openapi --out web/src/lib/api/openapi.json
    npm --prefix web run gen:api

# Verifica que web/src/lib/api/openapi.json no tenga drift respecto a lexdagd
[windows]
web-check-api-drift:
    $tmp = [System.IO.Path]::GetTempFileName(); try { go run ./cmd/lexdagd openapi --out $tmp; $a = Get-Content -Raw $tmp; $b = Get-Content -Raw "web/src/lib/api/openapi.json"; if ($a -ne $b) { Write-Error "openapi.json tiene drift; ejecuta: just web-gen-api"; exit 1 } } finally { Remove-Item -Force -ErrorAction SilentlyContinue $tmp }

[unix]
web-check-api-drift:
    tmp="$(mktemp)"; trap 'rm -f "$tmp"' EXIT; go run ./cmd/lexdagd openapi --out "$tmp"; diff -u web/src/lib/api/openapi.json "$tmp"

# Levanta el servidor de desarrollo Vite con proxy local hacia lexdagd
web-dev:
    npm --prefix web run dev

# Ejecuta pruebas unitarias y de componentes de web/ (Vitest)
web-test:
    npm --prefix web test

# Compila la aplicación web en web/dist/
web-build:
    npm --prefix web run build

# Ejecuta la suite E2E Playwright real en Chromium (requiere lexdagd + Vite activos)
web-e2e:
    npm --prefix web run test:e2e

# Ejecuta todas las compuertas CI del frontend web/
web-ci: web-check-api-drift check-e2e-quality
    npm --prefix web run typecheck
    npm --prefix web test
    npm --prefix web run build

# Ejecuta benchmarks del núcleo (1k y 10k cláusulas) en formato compatible con benchstat
bench:
    go test -run='^$' -bench=Benchmark -benchmem -count=3 ./internal/domain/dag/...
