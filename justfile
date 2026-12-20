set windows-shell := ["powershell.exe", "-NoLogo", "-NoProfile", "-Command"]

# Lista las recetas disponibles
default:
    @just --list

# Valida estructura SDD de todas las especificaciones en docs/specs/
check-spec:
    go run ./cmd/guardrails check-spec

# Ejecuta linters y compuertas estáticas (golangci-lint v2 + depguard)
lint:
    golangci-lint run

# Ejecuta la suite de pruebas con detector de carreras
test:
    go test -race ./...

# Verifica vulnerabilidades conocidas usando tools.mod aislado
vuln:
    go tool -modfile tools.mod govulncheck ./...

# Ejecuta el pipeline local completo equivalente a CI
ci: check-spec lint test vuln

# Ejecuta benchmarks del núcleo (1k y 10k cláusulas) en formato compatible con benchstat
bench:
    go test -run='^$' -bench=Benchmark -benchmem -count=3 ./internal/domain/dag/...
