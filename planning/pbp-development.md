# `lexdag` — Desarrollo etapa por etapa (PBP Development)

> **Propósito.** Fuente única del roadmap en **20 SPECs atómicas** agrupadas en **4 hitos publicables**, requisitos de herramientas/skills JIT y Definición de Hecho, siguiendo [`.agents/CONTEXT.md`](../.agents/CONTEXT.md), [`docs/ARQUITECTURA.md`](../docs/ARQUITECTURA.md) y [`planning/sdd-process.md`](./sdd-process.md). Estado vivo del hito activo en [`planning/taskboard.md`](./taskboard.md).

---

## 1. Mapa de hitos y dependencias

```mermaid
flowchart LR
  P0["Paso 0: Spike empírico"] --> V01["v0.1: SPEC-01..05 (CLI + Git merge driver)"]
  V01 -- "Pausa publicable" --> V02["v0.2: SPEC-06..12 (Backend RLS + Merge Gates + CLI + UI Gobernanza)"]
  V02 -- "Pausa publicable" --> V03["v0.3: SPEC-13..16 (Outbox + RAG eval + MCP)"]
  V03 -- "Pausa publicable" --> V10["v1.0: SPEC-17..20 (OTel + Cloud + Editor/Grafo Web)"]
```

Cada hito es un **punto limpio de pausa y publicación operable de extremo a extremo**. Las SPECs de `v1.0` (y Groq / `k6` local) son opcionales.

---

## 2. Hitos y SPECs atómicas (1–2 sesiones c/u)

### Paso 0 — Spike empírico (`spike/`) — *Completado (2026-12-19)*
- Validó `yuin/goldmark` (`WithAttribute()` + `extension.Table`), normalización LF/BOM/NFC/trim, numeración fuera del hash, banderas ortogonales, referencias cruzadas y escenario estrella de 3-way merge. Benchmark inicial: 18.8 ms/op (2 docs × 1,000 cláusulas + diff). Las correcciones posteriores de auditoría viven en `ADR-0001..0002` y `SPEC-02..04`.

### Hito `v0.1` — Núcleo Determinístico + CLI Local + *Git Merge Driver* *(Publicable sin servidor)*
| Spec | Capacidad atómica | Criterio clave de salida |
|---|---|---|
| `SPEC-01` | Scaffold Go, CI y Base OSS | `go.mod` limpio + **`tools.mod`** aislado, `.gitattributes`, `.gitignore`, `justfile` portable, `.golangci.yml` v2 (`depguard` + excepción `*_test.go`), `cmd/guardrails` (`check-spec`), CI GitHub Actions en verde |
| `SPEC-02` | Normalización, Parser Estricto `goldmark`, `fmt` y Referencias | `internal/domain/clause` con TDD + `rapid` + `Fuzz*`, `RawTerm` con `UnmarshalYAML` estricto, `StripOrdinalPrefix` seguro ante cardinales, `PreambleLinks`/`#preambulo`, `CheckDanglingRefs` y `FormatIDs` idempotente |
| `SPEC-03` | `terms:` Tipado Exacto, Hashing `v1` y Ed25519 | Unidades exactas (`days` vs. calendario `months`/`years`), `.lexdag/rules.yaml`, `lexdag-*-v1` (incl. `level` en `doc-v1`), `key_id`/`revoked_at`, `verify` compatible con `v*` |
| `SPEC-04` | Diff LIS $O(n \log n)$, LCA Defensivo, 3-Way Merge, `RenderDocument` y Benchmarks | `Moved` vía LIS $O(n \log n)$ + `Modified` ortogonales, `MetadataChanged`/`PreambleChanged`/`RulesChanged`, orden en todos los niveles, conflicto `delete-parent vs edit-child`, `RenderDocument` con delta relativo de niveles, LCA defensivo y `benchstat` (1k y 10k cláusulas) |
| `SPEC-05` | CLI Local + *Git Merge Driver* | `fmt`, `diff`, `check`, `keygen`, `verify`, `merge-driver` probados sobre escenario estrella Common Paper. **ADRs 0001..0002 → `Accepted`.** |

### Hito `v0.2` — Backend Multi-Tenant, Gobernanza, Merge Gates y UI Mínima HITL *(Core Backend Operable)*
| Spec | Capacidad atómica | Criterio clave de salida |
|---|---|---|
| `SPEC-06` | Postgres, Migraciones `goose`, RLS (`memberships`) y `sqlc` | `docker-compose.yml`, 2 roles (sin `BYPASSRLS`), migraciones incrementales del núcleo (`organizations`, `users`, `memberships`, `sessions`, `personal_access_tokens`, `invitations`, `server_keys`, `audit_logs`), `FORCE RLS`, `set_config` + `NULLIF`, `audit_logs` serializado (`pg_advisory_xact_lock` con namespace) y firmado Ed25519 (`key_id` en `server_keys`), `server_keys`/lookups pre-tenant fuera de RLS, tests cross-tenant `404`, arranque de `check-guardrails` y skill `lexdag-guardrails`. **Cierra `P-1`.** *(Las tablas de repos, PRs, outbox y embeddings se añaden incrementalmente en `SPEC-08`, `SPEC-10`, `SPEC-13` y `SPEC-14`.)* |
| `SPEC-07` | Auth (Sesiones Opacas), PATs, RBAC, CSRF y Huma v2 | Argon2id (semáforo), sesiones por usuario + `memberships`, PATs `personal\|agent` por org, `rol ∩ scopes`, CSRF, hardening HTTP y `/docs` |
| `SPEC-08` | API de Repos, Ramas, Commits Firmados y `/parse` | CRUD repos/ramas (bloqueo de escritura directa en `main`), `GET .../tree` manifest (incl. `head_commit_hash` y `rules_hash`), recepción de commits CLI (recomputo + Ed25519 + `--delete` + `server_received_at` + `server_keys` + CAS), `POST /parse` y `POST /format` autenticados con rate limit. **Cierra `P-2`.** |
| `SPEC-09` | Evidencias S3/MinIO y Dataset Seed | `BlobStore` (`org_id/`, SHA-256 en servidor, descarga binaria directo en `chi` con `attachment`) y `just seed` (CC BY 4.0 + `editor`/`approver`) |
| `SPEC-10` | PRs, Conflictos `sync` y 4 Merge Gates CAS | `409 Conflict` `(base, ours, theirs)`, checks determinísticos (`terms:`, refs), Gate 1 incl. `#preambulo` y `.lexdag/rules.yaml`, aprobación siempre atada al `head` vigente (`sync` puro no inhabilita al aprobador, pero sí exige nueva aprobación sobre el nuevo `head`), `POST /merge` CAS + `gate_attestation_hash` |
| `SPEC-11` | CLI Remota (`lexdag` ↔ `lexdagd`) | `auth`, `repo`, `branch`, `commit --sign` (vía `GET .../tree`, con `--delete`), `blame`, `evidence`, `pr`, `verify` remoto (sin `approve`/`merge`; `search` remoto se añade en `v0.3` junto al motor de búsqueda de `SPEC-14`) |
| `SPEC-12` | UI Web Mínima de Gobernanza (*Warm Paper* base + HITL local) | Bootstrap mínimo `web/` (React 19 + Vite con `server.proxy` local + Tailwind v4 + `shadcn/ui` + TanStack Query + `openapi-typescript`), login, vista de PR (diff accesible, citas, checks) y botones web-only `Aprobar`/`Fusionar`. *(Routing completo y Pages Functions pasan a `v1.0` para mantener la caja de 1–2 sesiones.)* **ADRs 0003..0004 → `Accepted`.** |

### Hito `v0.3` — IA Evaluada, Outbox Resiliente y MCP HITL *(Diferenciador IA)*
| Spec | Capacidad atómica | Criterio clave de salida |
|---|---|---|
| `SPEC-13` | Outbox Transaccional y Worker Pool *(redactar `ADR-0005`)* | Rol mínimo, `SKIP LOCKED`, `notifyCh`, drenado al arrancar, despertar diferido en memoria para backoff (`run_after`, 0 timers en reposo), fencing simple con `attempt_count`, liberación `SIGTERM`, `dead_letter`, `POST .../checks/retry` |
| `SPEC-14` | Motor RAG Híbrido + Validación LLM *(redactar `ADR-0006`)* | `pgvector` 768d (scan exacto v1, clave única con `chunk_index`, `SEMANTIC_SIMILARITY`) + FTS `'spanish'`/`unaccent` + RRF + Gemini/Fake + anti-*prompt injection* + validación normalizada de IDs/extractos |
| `SPEC-15` | Suite de Evaluación RAG | *Full-Context baseline* vs. FTS vs. Vector vs. RRF (calidad, tokens, costo y latencia); `Recall@K`/`MRR` separados de `Precision`/`Recall`/`FPR`; negativos difíciles, split retenido y corpus de estrés (20–50 docs) |
| `SPEC-16` | Servidor MCP Dual | `lexdag mcp serve` (`stdio` + ping inicial) + `/mcp` montado en `chi` (`Stateless: true`), 6 tools, Inspector y test real `403 Forbidden` en `approve`/`merge` para PAT `kind=agent`. **Cierra `P-3`.** |

### Hito `v1.0` — Observabilidad, Cloud y Workspace Editorial Completo *(Opcional / Pulido)*
| Spec | Capacidad atómica | Criterio clave de salida |
|---|---|---|
| `SPEC-17` | Observabilidad y Despliegue Cloud | `slog` + OTel (`grafana/otel-lgtm`), `Dockerfile` multi-stage, Render Free + Neon Free + Cloudflare R2 (verificando PgBouncer, rate limit proxy Render/CF y *cold start*) |
| `SPEC-18` | Visor Editorial Completo *Warm Paper* e Historial (`web/`) | TanStack Router, navegación de repos/documentos/ramas, lectura editorial completa y vista de historial/blame por cláusula |
| `SPEC-19` | Editor CodeMirror 6 y Resolución Visual de Conflictos (`web/`) | Editor conectado a `POST /parse` y `POST /format` (debounce), creación de PRs/evidencias desde web y resolución visual de conflictos `sync` |
| `SPEC-20` | Grafo `@xyflow/react`, Cloudflare Pages (+ Functions) y E2E Playwright | Grafo interactivo Merkle DAG, despliegue Cloudflare Pages con Pages Functions `/api/*` (cookies *first-party*) y E2E con `check-e2e-quality` |

---

## 3. Requisitos de herramientas y skills JIT

Ninguna herramienta ni skill de fase posterior se añade por adelantado (regla JIT: evitar *context bloat* y dependencias muertas).

### 3.1 Herramientas de desarrollo (Go y sistema)

| Herramienta | Cuándo se introduce | Mecanismo reproducible |
|---|---|---|
| `go 1.27+`, `just`, `golangci-lint` v2, `gcc` (para `-race` en Windows) | `SPEC-01` | Binarios del sistema / gestor de paquetes (en CI: `actions/setup-go` + `golangci-lint-action` v2) |
| `govulncheck`, `deadcode` | `SPEC-01` | Fijadas en **`tools.mod`** (`go get -modfile=tools.mod -tool ...`, ejecutadas vía `go tool -modfile=tools.mod`) |
| `docker` + `compose`, `sqlc`, `goose`, `dlv` | `SPEC-06` | `sqlc`, `goose` y `dlv` fijadas en **`tools.mod`** con versión exacta (sin `@latest`) |

### 3.2 Skills externas instaladas

> Todas las skills externas auditadas del proyecto ya están instaladas (`skills-lock.json`) y excluidas de Git vía `.gitignore` (solo se versionan las skills propias `lexdag-spec` y `lexdag-guardrails`). Ninguna skill externa anula `.agents/CONTEXT.md`, `docs/ARQUITECTURA.md` ni los ADRs. Para APIs recientes de librerías se consulta **`Context7 MCP`**.

- **Global (`-g`):** `mattpocock/skills@tdd`.
- **Núcleo Go y pruebas (`v0.1`–`v0.2`):** `trailofbits/skills@property-based-testing`, `samber/cc-skills-golang@{golang-project-layout,golang-testing,golang-error-handling,golang-spf13-cobra,golang-database,golang-security,golang-concurrency}`, `supabase/agent-skills@supabase-postgres-best-practices`.
- **IA, MCP, Cloud y Obs (`v0.3`–`v1.0`):** `wshobson/agents@llm-evaluation`, `github/awesome-copilot@{go-mcp-server-generator,multi-stage-dockerfile}`, `grafana/skills@{opentelemetry,k6}`, `neondatabase/agent-skills@neon-postgres`.
- **Frontend (`web/`):** `anthropics/skills@frontend-design`, `vercel-labs/agent-skills@{vercel-react-best-practices,web-design-guidelines}`, `shadcn-ui/ui@shadcn`.

---

## 4. Definición de Hecho (DoD)

- [ ] La `SPEC-NN` estaba `Aprobada` antes de escribir código y el cambio respeta su alcance.
- [ ] Revisión en dos ejes (`Standards` + `Spec`).
- [ ] Pruebas nombradas por `RF-n` en verde en CI (`go test -race ./...`; integración en Postgres real cuando aplica).
- [ ] `just check-spec`, `golangci-lint run` y `just vuln` (`go tool -modfile=tools.mod govulncheck ./...`, más `check-e2e-quality` en `web/`) en `0` errores.
- [ ] Migraciones `goose` versionadas y verificadas (cuando aplica).
- [ ] `planning/taskboard.md`, `docs/specs/README.md` y `.agents/CONTEXT.md` (si aplica) actualizados en el mismo cambio.
