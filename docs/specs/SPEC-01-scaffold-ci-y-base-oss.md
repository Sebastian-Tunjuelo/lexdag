# SPEC-01 — Scaffold Go, CI y Base OSS

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 1 — Hito `v0.1` (Scaffold Go, CI y Base OSS) |
| Tareas | ENG-010, ENG-011, ENG-012, ENG-013 |
| Referencias | `.agents/CONTEXT.md` §2.1, §4, §9 (`D-01`, `D-02`, `D-15`), §11 · `docs/ARQUITECTURA.md` §2 · `planning/pbp-development.md` §2, §3 |
| Aprobada por / fecha | Sebastián Tunjuelo / 2026-12-19 |

## 1. Contexto y objetivo

Antes de implementar el núcleo determinístico de `lexdag` (`SPEC-02..05`), el repositorio necesita una base reproducible en Windows y Linux: módulo Go con herramientas fijadas sin `@latest`, tareas portables en `justfile`, reglas automáticas de aislamiento del dominio (`depguard`), compuerta `check-spec` para validar especificaciones SDD y pipeline de CI en GitHub Actions.

Esta especificación cierra la infraestructura mínima del repositorio para el hito `v0.1` sin introducir todavía lógica de negocio, PostgreSQL ni servidor HTTP.

## 2. Alcance

- **Incluye:**
  - Inicialización de Git, `go.mod` (`go 1.27`) limpio, **`tools.mod`** aislado con bloque `tool` (versiones exactas) y su **`tools.sum`** versionado, `.gitattributes` y `.gitignore`.
  - `justfile` portable para Windows y Linux (`test`, `lint`, `check-spec`, `vuln`, `ci`).
  - `.golangci.yml` v2 con regla `depguard` que protege la pureza de `internal/domain/...`.
  - CLI mínimo `cmd/guardrails` implementando `check-spec` (leyendo `docs/specs/` en vivo).
  - Workflow `.github/workflows/ci.yml` en Ubuntu.
  - `README.md` mínimo inicial con disclaimer y verificación de archivos OSS existentes (`LICENSE`, `NOTICE`, `SECURITY.md`, `.github/pull_request_template.md`).
  - Aislamiento explícito de `spike/` respecto al módulo raíz.
- **No incluye (y dónde se cubre):**
  - Parser `goldmark`, normalización y `fmt` → `SPEC-02`.
  - `cmd/guardrails check-guardrails` (reglas SQL/HTTP/RLS) y skill `lexdag-guardrails` → se añaden progresivamente cuando existan capas SQL/HTTP (`SPEC-06`+).
  - `docker-compose.yml` (Postgres 17 + MinIO) y `sqlc.yaml` → `SPEC-06`.
  - `Dockerfile` y despliegue cloud → `SPEC-17`.

## 3. Requisitos funcionales

**RF-1 — Inicialización del módulo Go, herramientas fijadas y archivos de repositorio.**

- **Dado** un workspace con `docs/` y `spike/` sin `go.mod` raíz
  **Cuando** se completa `ENG-010` y se inspeccionan `go.mod`, `tools.mod`, `tools.sum`, `.gitattributes` y `.gitignore`
  **Entonces** `go.mod` declara `module github.com/Sebastian-Tunjuelo/lexdag` y `go 1.27` sin dependencias de herramientas de desarrollo, `tools.mod` fija versiones exactas (sin `@latest`) en su bloque `tool` para `golang.org/x/vuln/cmd/govulncheck` y `golang.org/x/tools/cmd/deadcode` acompañado de `tools.sum` versionado, `.gitattributes` contiene `* text=auto eol=lf` y `.gitignore` excluye binarios compilados, `dist/`, `.env*` y cualquier subcarpeta de `.agents/skills/` distinta de `lexdag-spec/` y `lexdag-guardrails/`.

- **Dado** un entorno con Git inicializado
  **Cuando** se ejecuta `git status`
  **Entonces** no se versionan binarios temporales, archivos `.env*` ni skills de terceros.

**RF-2 — Recetas portables en `justfile`.**

- **Dado** un `justfile` en la raíz del proyecto
  **Cuando** se ejecutan `just --list` y `just check-spec` / `just test` / `just lint` / `just vuln` en Windows (PowerShell 5.1 o `pwsh`) o Linux (`sh`)
  **Entonces** las recetas usan invocaciones directas portables (o bloques `[windows]` / `[unix]`) sin exigir `pwsh.exe` ni utilidades POSIX exclusivas, y `just ci` encadena `check-spec`, `lint`, `test` y `vuln`.

**RF-3 — Aislamiento estático del dominio mediante `golangci-lint` v2 (`depguard`).**

- **Dado** un archivo `.golangci.yml` con `version: "2"` que configura `depguard` para archivos de producción en `internal/domain/**` (prohibiendo explícitamente paquetes impuros de la librería estándar como `os`, `os/exec`, `net`, `net/http`, `database/sql`, `io/fs`, `syscall` y `path/filepath` además de frameworks de infra, y excluyendo `*_test.go` o mediante una regla separada de tests que permite `pgregory.net/rapid`, `os`, `path/filepath` y `embed` para fixtures)
  **Cuando** un archivo de producción dentro de `internal/domain/` intenta importar un paquete prohibido (p. ej., `net/http`, `database/sql`, `os`, `github.com/jackc/pgx/v5`, `github.com/spf13/cobra`)
  **Entonces** `golangci-lint run` termina con código distinto de `0` señalando la regla `depguard` violada.

- **Dado** paquetes de producción en `internal/domain/` que solo importan librería estándar pura y dependencias permitidas (`goldmark`, `x/text`, `yaml.v3`) y archivos `*_test.go` que usan `pgregory.net/rapid` y `testdata/`
  **Cuando** se ejecuta `golangci-lint run`
  **Entonces** termina con código `0` y `0` problemas.

**RF-4 — Compuerta automatizada `cmd/guardrails check-spec`.**

- **Dado** los archivos `docs/specs/SPEC-*.md` existentes
  **Cuando** se ejecuta `go run ./cmd/guardrails check-spec`
  **Entonces** ignora bloques de código cercados (```` ``` ````) al analizar encabezados/requisitos y verifica: (1) presencia de tabla de cabecera con `Estado`, `Etapa`, `Tareas`, `Referencias`, `Aprobada por / fecha`; (2) existencia de las 12 secciones numeradas `## 1.` a `## 12.`; (3) presencia de `**Dado**`, `**Cuando**` y `**Entonces**` en cada `**RF-n —**`; (4) cita individual de cada `RF-n` dentro de `## 9. Pruebas` (rechaza rangos como `RF-1 a RF-5` o `RF-1..RF-5` evaluados únicamente dentro de `## 9.`); y (5) ausencia de filas bloqueantes en `## 11. Preguntas abiertas` cuando el estado es `Aprobada` (toda fila de tabla cuya columna `Bloquea` sea distinta de `No`, `-`, `—` o vacío se considera bloqueante). Termina con código `0` si todas pasan.

- **Dado** un archivo fixture de spec al que le falta una sección obligatoria, omite un `RF-n` en §9 o usa un rango `RF-1 a RF-3`
  **Cuando** se ejecuta `check-spec` sobre ese fixture
  **Entonces** termina con código distinto de `0` e imprime en stderr el archivo y la regla incumplida.

**RF-5 — Workflow de CI en GitHub Actions.**

- **Dado** el archivo `.github/workflows/ci.yml`
  **Cuando** se dispara en `push` o `pull_request` sobre `main`
  **Entonces** ejecuta en `ubuntu-latest` usando `go-version-file: go.mod` en `actions/setup-go`: `go run ./cmd/guardrails check-spec`, `golangci-lint-action` (v2), `go test -race ./...` y `go tool -modfile=tools.mod govulncheck ./...`.

**RF-6 — Base OSS mínima y disclaimer.**

- **Dado** la raíz del repositorio
  **Cuando** se inspeccionan los archivos públicos
  **Entonces** existen `LICENSE` (Apache-2.0 íntegro), `NOTICE` (atribución CC BY 4.0 con advertencia de uso demostrativo), `SECURITY.md`, `.github/pull_request_template.md` y un `README.md` inicial en español que enlaza a esos archivos e incluye la advertencia de que `lexdag` no constituye asesoría legal.

**RF-7 — Aislamiento de `spike/` respecto al módulo raíz.**

- **Dado** que `spike/` posee su propio `go.mod` (`module lexdag-spike`)
  **Cuando** se ejecuta `go list ./...` desde la raíz
  **Entonces** ningún paquete de `spike/` es compilado ni importado por el módulo raíz `lexdag`.

## 4. Reglas de negocio

- Ninguna herramienta de desarrollo se instala con `go install ...@latest`; las herramientas Go viven aisladas en `tools.mod` (`go get -modfile=tools.mod -tool`, ejecutadas con `go tool -modfile=tools.mod`) para no contaminar `go.mod` raíz, y `golangci-lint` v2 se instala vía binario/Scoop en local y `golangci-lint-action` en CI (`.agents/CONTEXT.md` §11).
- `spike/` permanece como referencia histórica aislada hasta que `SPEC-04` cubra su funcionalidad con tests equivalentes en `internal/domain/`.

## 5. Contrato de API / Interfaces

- **CLI interna (`cmd/guardrails`):**
  - `guardrails check-spec [--dir docs/specs]` → código de salida `0` si todas las specs cumplen estructura; `1` si hay una o más violaciones (reportadas línea por línea en `stderr` con formato `<archivo>: <regla>: <detalle>`).
- **Recetas `justfile`:** `test`, `lint`, `check-spec`, `vuln`, `ci`.

## 6. Modelo de datos

No aplica — esta spec no introduce base de datos ni migraciones (comienzan en `SPEC-06`).

## 7. Interfaz

No aplica — no incluye interfaz web (`web/` inicia en `SPEC-12`). La salida de `cmd/guardrails` es texto claro en español por `stdout`/`stderr`.

## 8. Seguridad y privacidad

- Sin secretos ni tokens en repositorio o CI.
- `go tool -modfile=tools.mod govulncheck ./...` se ejecuta en CI desde el día 1.
- `.gitignore` impide subir binarios locales, archivos `.env` y skills de terceros con licencias externas.

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | CLI / Inspección | `RF-1: go.mod declara Go 1.27 limpio, tools.mod fija herramientas sin @latest, .gitattributes y .gitignore` |
| RF-2 | CLI | `RF-2: just --list y just check-spec ejecutan sin sintaxis exclusiva de shell` |
| RF-3 | Integración (linter) | `RF-3: depguard rechaza import prohibido en internal/domain y acepta paquetes puros` |
| RF-4 | Unitaria + CLI | `RF-4: check-spec aprueba specs validas y rechaza seccion faltante, RF sin citar y rangos` |
| RF-5 | Inspección / CI | `RF-5: ci.yml ejecuta check-spec, golangci-lint v2, go test -race y govulncheck vía tools.mod` |
| RF-6 | Inspección | `RF-6: LICENSE Apache-2.0, NOTICE CC BY 4.0, SECURITY.md y README.md con disclaimer existen` |
| RF-7 | CLI | `RF-7: go list ./... desde la raiz excluye spike/` |

## 10. Fuera de alcance y decisiones diferidas

- `sqlc`, `goose` y `dlv` se agregarán a `tools.mod` cuando se necesiten (`SPEC-06` y depuración) para evitar dependencias sin uso en `v0.1`.
- `check-guardrails` (reglas G-A/G-B/G-C de BD/HTTP/RAG) y la skill propia `lexdag-guardrails` se implementan progresivamente al añadir esas capas (`SPEC-06`+).
- Prerrequisitos locales antes de ejecutar `ENG-011` (ver [`planning/pbp-development.md`](../../planning/pbp-development.md) §3): `golangci-lint` v2 y `gcc` (para `-race` en Windows), más la skill JIT `trailofbits/skills@property-based-testing` al aprobar `SPEC-01`. En CI Ubuntu ambos funcionan nativamente.

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-19 | Creación en estado `En revisión` | Bootstrap SDD (`SPEC-01`) |
| 2026-12-19 | Ajustes de auditoría (`docs/research/` en `.gitignore`, regla `depguard` para `*_test.go`, `go-version-file`, bloques cercados en `check-spec`, referencia a prerrequisitos Scoop/JIT) | Correcciones previas a aprobación humana |
| 2026-12-19 | Saneamiento estructural: herramientas Go aisladas en `tools.mod`, corrección de referencias `SPEC-17` (Docker/Cloud) y `SPEC-12` (`web/`), retiro de `docs/research/` y alineación de referencias a `CONTEXT.md` | Auditoría integral previa a aprobación humana |
| 2026-12-19 | Micro-ajustes finales (`tools.sum`, denegación explícita de stdlib impura en `depguard`, criterio determinístico de `Bloquea` y alcance de rangos solo en §9) y cambio de estado a `Aprobada` | Aprobación del líder humano |
| 2026-12-19 | Implementación completa (`ENG-010..013`) verificada localmente con `just ci` y prueba empírica `depguard` (`list-mode: original`) | Cierre de implementación (`Implementada`; pasa a `Verificada` tras CI en GitHub) |
