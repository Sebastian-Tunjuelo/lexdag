# `lexdag` — Taskboard

**Corte del 2026-12-27.** **Hitos `v0.1` (`SPEC-01..SPEC-05`), `v0.2` (`SPEC-06..SPEC-12`), `v0.3` (`SPEC-13..SPEC-16`) y `v1.0` (`SPEC-17..SPEC-20` — Observabilidad OTel, despliegue cloud, visor editorial completo *Warm Paper*, editor CodeMirror 6, resolución visual de conflictos, Grafo Merkle DAG `@xyflow/react`, Cloudflare Pages + Functions, `data-testid` en todo `web/` y suite E2E Playwright real) completados.** `P-1` cerrado (`D-16`), `P-2` cerrado (`D-17`) y `P-3` cerrado (`D-18`) en `.agents/CONTEXT.md` (sin pendientes abiertos). **`ADR-0001..ADR-0006` en estado `accepted`.**

## Reglas del tablero

- **Estados:** `Por hacer` · `En curso` · `Bloqueado` · `Hecho` *(el roadmap completo de specs futuras vive en [`planning/pbp-development.md`](./pbp-development.md) §2 para no duplicarlo aquí).*
- **Límite WIP:** máximo **3 tareas `En curso`**.
- **Regla SDD:** ninguna tarea `ENG-nnn` pasa a `En curso` sin su `SPEC-NN` en estado `Aprobada`.
- **Definición de Hecho:** ver [`planning/pbp-development.md`](./pbp-development.md) §4.

---

## En curso (máximo 3)

| ID | Tarea | Depende de | Notas |
| -- | ----- | ---------- | ----- |
| *(vacío)* | — | — | Todas las tareas de `v0.1`..`v1.0` completadas (`SPEC-01..SPEC-20` implementadas) |

---

## Bloqueado — esperando decisión

Ninguna tarea bloqueada.

---

## Por hacer — Próximo hito (`v1.0`)

| ID | Tarea | Depende de | Notas |
| -- | ----- | ---------- | ----- |
| *(vacío)* | — | — | Sin tareas pendientes en el roadmap `v1.0` |

---

## Hecho

| ID | Tarea | Fecha |
| -- | ----- | ----- |
| DOC-00 | Spike empírico en Go (`spike/`, retirado tras `v1.0`): 8/8 tests PASS + benchmark 1,000 cláusulas (18.8 ms/op) | 2026-12-19 |
| DOC-01 | Bootstrap SDD + OSS (`LICENSE`, `NOTICE`, `SECURITY.md`, `GLOSSARY.md`, `AGENTS.md`, `.agents/CONTEXT.md`, `docs/ARQUITECTURA.md`, `planning/*`, `lexdag-spec`) | 2026-12-19 |
| DOC-02 | Redacción de `ADR-0001..0004` en estado `Proposed` respaldados por el Spike | 2026-12-19 |
| SPEC-00 | Creación de `docs/specs/_template.md` y `docs/specs/README.md` | 2026-12-19 |
| DOC-03 | Auditoría profunda y saneamiento integral (20 SPECs con UI HITL en `v0.2`, cierre de brechas en `ADR-0001..0004`, `ARQUITECTURA.md`, `SPEC-01`, `SPEC-02`) | 2026-12-19 |
| DOC-04 | Auditoría estructural y optimización final: retiro de `docs/research/`, `tools.mod` aislado, Ed25519 en `audit_logs`, aclaración `sync`/aprobación, limpieza de duplicaciones en `CONTEXT.md`/`taskboard.md`/`pbp-development.md`, recorte a 4 skills JIT y avisos de obsolescencia en `spike/` | 2026-12-19 |
| SPEC-01 | Revisión y aprobación humana de `SPEC-01` (con micro-ajustes finales) | 2026-12-19 |
| SPEC-02 | Revisión y aprobación humana de `SPEC-02` (con micro-ajustes finales) | 2026-12-19 |
| ENG-010 | Instalación local `golangci-lint` v2.16.0 + `mingw` (GCC 16.2.0); `git init -b main`, `go.mod` (`go 1.27`), `tools.mod` + `tools.sum`, `.gitattributes`, `.gitignore` | 2026-12-19 |
| ENG-011 | `justfile` portable (`check-spec`, `lint`, `test`, `vuln`, `ci`) y `.golangci.yml` v2 (`depguard` `list-mode: original` verificado empíricamente) | 2026-12-19 |
| ENG-012 | `cmd/guardrails` (`check-spec` + tests `RF-1..RF-7`) y `.github/workflows/ci.yml` | 2026-12-19 |
| ENG-013 | `README.md` inicial con disclaimer legal, verificación de base OSS y aislamiento de `spike/` | 2026-12-19 |
| ENG-020 | `Normalize` (BOM/CRLF/CR/NFC/trim) y frontmatter YAML estricto (`RawScalar` + `rawFrontmatter`/`rawTermInput` con `KnownFields(true)`) en `internal/domain/clause` | 2026-12-19 |
| ENG-021 | Parser estricto `goldmark` reutilizable (`WithAttribute`, `extension.Table`), preámbulo, cuerpo padre sin hijas y `StripOrdinalPrefix` seguro ante cardinales | 2026-12-19 |
| ENG-022 | Extracción de referencias cruzadas (`PreambleLinks`/`Clause.Links`, `#preambulo`, tablas/encabezados/formato anidado), `CheckDanglingRefs` y `FormatIDs` idempotente | 2026-12-19 |
| ENG-023 | Suite TDD `RF-1..RF-7`, propiedades `pgregory.net/rapid` y `FuzzParseDocument` (`RF-8`, 242k execs sin crashes) en `internal/domain/clause` | 2026-12-19 |
| SPEC-03 | Revisión y aprobación humana de `SPEC-03` (`INVALID_RULES_FILE` en `ARQUITECTURA.md` §7 y catálogo ISO-4217 v1) | 2026-12-20 |
| ENG-030 | `terms:` tipado exacto (`ParseTerm`, `NormalizeTerms`, `CompareTerms` sin `float64`, ISO-4217 v1) en `internal/domain/dag` | 2026-12-20 |
| ENG-031 | Parseo estricto, `HashRulesV1` y `EvaluateRules` para `.lexdag/rules.yaml` en `internal/domain/dag` | 2026-12-20 |
| ENG-032 | Hashing canónico `v1` (`HashPreambleV1`, `HashClauseV1`, `HashDocV1` incl. `level` y validación defensiva, `HashTreeV1`, `HashCommit`) | 2026-12-20 |
| ENG-033 | Ed25519 (`GenerateKeyPair`, `KeyID`, `SignCommit`, `VerifyCommit` `v*` + anti-*backdating* incl. rechazo `time.Time{}`), TDD `RF-1..RF-6`, `rapid` y fuzzing (`FuzzParseTerm` / `FuzzParseRules`) | 2026-12-20 |
| SPEC-04 | Revisión y aprobación humana de `SPEC-04` (`NO_COMMON_ANCESTOR` e `INVALID_COMMIT_GRAPH` en `ARQUITECTURA.md` §7 y `benchstat` en `tools.mod` + `just bench`) | 2026-12-20 |
| ENG-040 | `DiffDocuments` (LIS $O(n \log n)$ ortogonal, `LevelChanged`, `PreambleChanged`, `TermChanges`) y `DiffTrees` (`RulesChanged`) en `internal/domain/dag/diff.go` | 2026-12-20 |
| ENG-041 | `FindLCA` defensivo sobre `CommitGraph`/`MemoryCommitGraph` (DFS iterativo 3 colores: `MULTIPLE_LCA_DETECTED`, `NO_COMMON_ANCESTOR`, `INVALID_COMMIT_GRAPH`) en `internal/domain/dag/lca.go` | 2026-12-20 |
| ENG-042 | `RenderDocument` (`render.go`, escape YAML seguro e invariante ATX) y `ThreeWayMerge` (`merge.go`, todos los niveles, `delete-parent`, ciclos, orden y delta relativo `Level`) | 2026-12-20 |
| ENG-043 | Suite TDD `RF-1..RF-6`, propiedades `rapid` (`RF-7`) y benchmarks `testing.B` 1k/10k (`benchstat` en `tools.mod`) | 2026-12-20 |
| SPEC-05 | Revisión y aprobación humana de `SPEC-05` (PEM PKCS#8 `0600`, `DUPLICATE_DOC_KEY` en `ARQUITECTURA.md` §7 y `datasets/demo-v01/`) | 2026-12-20 |
| ENG-050 | Binario `cmd/lexdag` + `internal/cli` (`spf13/cobra`, `--json`, exit codes, exclusiones HITL) y subcomandos `fmt` y `diff` | 2026-12-20 |
| ENG-051 | Subcomandos `check` (`DUPLICATE_DOC_KEY`, refs, `.lexdag/rules.yaml`), `keygen` (PEM PKCS#8 `0600` / PKIX `0644`) y `verify` (hashes y Ed25519 `v*` + anti-*backdating*) | 2026-12-20 |
| ENG-052 | Subcomando `merge-driver` (protocolo Git `%O %A %B [%L] [%P]`, escritura atómica en `%A`, marcadores `(ours, base, theirs)` y modo *fail-closed*) | 2026-12-20 |
| ENG-053 | Fixtures CC BY 4.0 en `datasets/demo-v01/`, tests `RF-1..RF-7` incl. integración `git merge` real, docs en `README.md` y `ADR-0001..0002` → `accepted` | 2026-12-20 |
| SPEC-06 | Revisión y aprobación humana de `SPEC-06` (cierre de `P-1`, roles `lexdag_migrator`/`lexdag_app`, mapeo `uuid` → `github.com/google/uuid.UUID`) | 2026-12-20 |
| ENG-060 | `docker-compose.yml` (`pgvector/pgvector:pg17`), `docker/postgres/init/01-roles.sql`, `.env.example`, `sqlc v1.31.1`/`goose v3.30.2`/`dlv v1.28.0` en `tools.mod` y recetas `justfile` | 2026-12-20 |
| ENG-061 | Migraciones `goose` (`0001..0003`: 8 tablas núcleo, `FORCE RLS`, `audit_logs` inmutable con 3 triggers), `sqlc.yaml` v2 + reglas CEL `sqlc vet` y consultas SQL | 2026-12-20 |
| ENG-062 | Auditoría pura Ed25519 (`internal/domain/dag/audit.go`) + `internal/storage/postgres` (`pool`, `tx`, `pre_tenant`, `audit` con `::text::jsonb` para `SimpleProtocol`) | 2026-12-20 |
| ENG-063 | `cmd/guardrails check-guardrails` (incl. `select-star-prohibido`), skill `lexdag-guardrails`, tests `RF-1..RF-7` (Postgres 17 + `rapid`), CI Postgres 17 y cierre `P-1` → `D-16` | 2026-12-20 |
| SPEC-07 | Revisión y aprobación humana de `SPEC-07` (matriz rol→scopes, `Argon2id` + semáforo, CSRF/proxy, 6 consultas `sqlc` y 8 códigos HTTP en `ARQUITECTURA.md` §7) | 2026-12-23 |
| ENG-070 | Dominio puro RBAC/HITL (`internal/domain/governance`, `depguard` + `rapid`), `Argon2id` PHC con semáforo (`MaxConcurrent=2`) y tokens opacos/PATs `lxd_pat_`/`lxd_agt_` | 2026-12-23 |
| ENG-071 | 6 consultas `sqlc` en `pre_tenant.sql` (sin nuevas migraciones) + `auth.Service` completo (login anti-enumeración, sesiones/PATs con throttling, invitaciones bajo `FORCE RLS`, auditoría Ed25519) | 2026-12-23 |
| ENG-072 | `internal/httpapi` (`chi/v5` + `Huma v2`, RFC 9457, `/healthz` sin BD, `/openapi.json` 3.1, `/docs`, CSRF, `ResolveClientIP`, rate limiter perezoso, 10 endpoints `/api/v1/*`), `cmd/lexdagd` y `.env.example` | 2026-12-23 |
| ENG-073 | Pruebas unitarias, `rapid`, integración HTTP + Postgres 17 real (`RF-1..RF-8` en verde con `-race`), `justfile` + `.github/workflows/ci.yml`, `govulncheck` limpio y cierre atómico SDD | 2026-12-23 |
| SPEC-08 | Aprobación humana de `SPEC-08` y sus 5 concreciones (cierre de `P-2`, commit génesis `C0`, firmas duales, ramas de un solo segmento y límites `/parse`/`/format`) | 2026-12-23 |
| ENG-080 | Migraciones `goose` `0004..0005` (`user_keys`, `repositories`, `commits`, `commit_documents`, `branches`, `FORCE RLS`, append-only) y consultas `sqlc` (`::text::jsonb`) | 2026-12-23 |
| ENG-081 | Servicio `internal/repo` (`user_keys`/`server_keys`, commit génesis `C0`, ramas, `tree` manifest, commits firmados duales + CAS y verificación histórica) | 2026-12-23 |
| ENG-082 | Endpoints REST `internal/httpapi` (`Huma v2`, `MapError` dominio/parser, `/api/v1/parse`, `/api/v1/format` con `MaxParseBytes` y rate limit) y `lexdagd server-keys list\|revoke` | 2026-12-23 |
| ENG-083 | Pruebas `RF-1..RF-8` (`-race`, Postgres 17 real en `:5433`, concurrencia CAS, anti-*backdating*, cross-tenant `404`, `VerifyOrgAuditChain`), `justfile`/CI y cierre `P-2` → `D-17` | 2026-12-23 |
| SPEC-09 | Auditoría técnica, correcciones (multipart `+64 KiB`, MIME textual, `CHECK NOT NULL`, `MaxBodyBytes`/deadlines) y aprobación humana de `SPEC-09` | 2026-12-25 |
| ENG-090 | Servicio `minio` (`pgsty/minio:latest`) en `docker-compose.yml`, config `LEXDAG_S3_*`, migraciones `goose` `0006..0007` (`evidence_items`, `FORCE RLS`, append-only, `CHECK` excluyentes `NOT NULL`) y consultas `sqlc` | 2026-12-25 |
| ENG-091 | `internal/storage/blobs` (`BlobStore`, `S3Store` con checksums bajo demanda, `MemoryStore`) y servicio `internal/evidence` (MIME determinístico, SHA-256 en servidor, limpieza compensatoria y auditoría Ed25519) | 2026-12-25 |
| ENG-092 | Endpoints REST en `internal/httpapi` (`Huma v2` JSON + `multipart` y descarga `attachment` directas en `chi`, retiro de `MaxBodyBytes` raíz, margen `+64 KiB`, *deadlines* 60 s) y wiring S3 en `cmd/lexdagd` | 2026-12-25 |
| ENG-093 | Dataset CC BY 4.0 en `datasets/demo-v02/`, paquete `internal/seed`, `lexdagd seed` + `just seed`, CI MinIO y pruebas `RF-1..RF-7` (Postgres 17 `:5433` + MinIO `:9002` reales, `-race`) | 2026-12-25 |
| ENG-100 | Dominio puro `ThreeWayMergeTrees` (`internal/domain/dag`) y 4 Merge Gates + `ExtractSubstantiveChanges` + `ResolveApproverEligibility` + `HashGateAttestationV1` (`internal/domain/governance`) con TDD y `rapid` (`RF-1`) | 2026-12-25 |
| ENG-101 | Migraciones `goose` `0008..0009` (`commits.is_pure_sync`, `pull_requests`, `pr_citations`, `pr_reviews`, `pr_checks`, `FORCE RLS`, `pr_reviews` append-only) y consultas `sqlc` (`RF-2`) | 2026-12-25 |
| ENG-102 | Auditoría `auth.human_session_required` y servicio `internal/pr` (ciclo PR, diff, `sync` puro vs. `409 MERGE_CONFLICT`, citas Gate 1, checks determinísticos + `retry`, revisiones HITL, 4 Merge Gates y `Merge` CAS idempotente con `gate_attestation_hash`) | 2026-12-25 |
| ENG-103 | 15 endpoints REST `Huma v2` en `internal/httpapi` (extensiones RFC 9457 `conflicts`/`failed_gates`, rate limit `checks/retry`), wiring `cmd/lexdagd`, pruebas `RF-1..RF-8` (Postgres 17 real, `-race`, carrera CAS, cross-tenant `404`) y cierre atómico | 2026-12-25 |
| SPEC-11 | Aprobación humana implícita y cierre de `SPEC-11` (CLI Remota `lexdag` ↔ `lexdagd`) | 2026-12-25 |
| ENG-110 | Consultas `sqlc` de solo lectura (`ListCommitsMetaByRepo`, `ListCommitDocumentsByDocKey`), `internal/repo/blame.go`, `GET .../documents/{docKey}/blame` en `internal/httpapi` y paquete `internal/apiclient` (TLS, Bearer PAT sin cookies, RFC 9457, SHA-256 en descarga) | 2026-12-25 |
| ENG-111 | `SecretStore` (`go-keyring`), `config.json` `0600`, `cli.Deps`/`ExecuteWithDeps`, `unknownSubcommandRunE` en contenedores Cobra, guardrail `review` y subcomandos `auth`, `repo` y `branch` | 2026-12-25 |
| ENG-112 | Subcomandos `commit --sign` (vía `GET .../tree`, `--delete`, `--rules`), `blame`, `evidence`, `pr` (sin `approve`/`merge`/`review`) y `verify --remote-commit` (doble verificación servidor + Ed25519 cliente) | 2026-12-25 |
| ENG-113 | Suite `RF-1..RF-8` (unitaria + integración real CLI ↔ `lexdagd`, Postgres 17 `:5433` + MinIO `:9002`, `-race`), CI/`justfile`, `README.md`, `version = "0.2.0-dev"` y cierre atómico SDD | 2026-12-25 |
| SPEC-12 | Aprobación humana de `SPEC-12` (UI web mínima de gobernanza HITL *Warm Paper* Base) | 2026-12-25 |
| ENG-120 | `httpapi.BuildOpenAPIJSON()`, subcomando offline `lexdagd openapi [--out]`, guardrail `marked`/`markdown-it`/`showdown`/`micromark`, bootstrap `web/` (React 19 + Vite + Tailwind v4 + `shadcn/ui` + `@fontsource-variable/*`) y generación `openapi-typescript` (`RF-1`) | 2026-12-25 |
| ENG-121 | Cliente HTTP tipado `openapi-fetch` (`credentials: include`, `X-LexDAG-CSRF: 1`, RFC 9457, `onUnauthorized`), `url-state`, `LoginView`, `TopBar` y `PRListPanel` (`RF-2`, `RF-3`) | 2026-12-25 |
| ENG-122 | `MergeGatesBar` *fail-closed*, `PRDiffTab` (fuente única Go + `<del>`/`<ins>` + `/parse` solo en `preamble_changed`), `PRCitationsTab`, `PRChecksTab`, `PRGovernanceTab` (HITL + `AlertDialog` CAS) y `PRDetailView` con `sync` y polling condicional (`RF-4`, `RF-5`, `RF-6`) | 2026-12-25 |
| ENG-123 | Suite `Vitest` `RF-2..RF-6` (11/11 PASS), `justfile` (`web-*`), job CI `web`, verificación E2E HITL real en `http://localhost:5173` (PR #1 aprobado y fusionado en `main`), `ADR-0003`/`ADR-0004` → `accepted` y cierre atómico de `v0.2` (`RF-7`) | 2026-12-25 |
| SPEC-13 | Aprobación humana de `SPEC-13` (Outbox Transaccional y Worker Pool Resiliente, `ADR-0005` `proposed` y sus 4 concreciones) | 2026-12-25 |
| ENG-130 | Rol `lexdag_worker`, migraciones `0010..0011` (`outbox_jobs`, `CHECK` de estados, RLS/grants mínimos en 7 tablas) y 12 consultas `sqlc` (`::text::jsonb`) | 2026-12-25 |
| ENG-131 | Motor `internal/outbox` (`Enqueuer`, `WorkerPool`, `SKIP LOCKED`, `notifyCh`, 0 consultas/timers en reposo, `time.AfterFunc`, fencing monotónico, `dead_letter`, liberación `SIGTERM`) y pruebas `RF-2..RF-6` | 2026-12-25 |
| ENG-132 | Integración transaccional en `internal/pr` (`rag_contradictions`, `PRCheckRAGHandler`, `NoopRAGAnalyzer`) y wiring en `cmd/lexdagd` (`LEXDAG_WORKER_DSN`, `WorkerPool` + shutdown coordinado) | 2026-12-25 |
| ENG-133 | Suite `RF-7`/`RF-8` en `internal/httpapi` (Postgres 17 real, `-race`, cross-tenant y `VerifyOrgAuditChain` sin PII), `.env.example`/`justfile`/CI, OpenAPI sin drift y cierre atómico SDD | 2026-12-25 |
| SPEC-14 | Aprobación humana de `SPEC-14` (Motor RAG Híbrido y Detección Asistida de Contradicciones) y `ADR-0006` (`proposed`) | 2026-12-26 |
| ENG-140 | Extensiones `vector`/`unaccent` (`01-roles.sql`), migraciones `0012..0013` (`public.spanish_unaccent`, `embeddings`, `FORCE RLS` dual), 5 consultas `sqlc` (`SimpleProtocol`, `unnest ... WITH ORDINALITY`) y regla `pgvector-index-prohibido` en `check-guardrails` | 2026-12-26 |
| ENG-141 | Paquete `internal/ai` (`google.golang.org/genai v1.85.0`, `pgvector-go v0.4.1`, `grpc v1.85.0`): `L2Normalize`, delimitación anti-*prompt injection*, `GeminiClient` (`gemini-embedding-001` 768d + `gemini-2.5-flash` JSON), fakes determinísticos CI y pruebas `RF-2` | 2026-12-26 |
| ENG-142 | Paquete `internal/rag` (`ChunkClause`, indexación incremental idempotente fuera de TX, búsqueda `fts`/`vector`/RRF `k=60`, `ValidateAndNormalizeFindings` con `D-13` `warning` forzado, `PRAnalyzer`), extensión `pr.CheckFinding`/`TargetDocs` y pruebas `RF-3..RF-5` | 2026-12-26 |
| ENG-143 | Endpoint `POST .../search` (`searchLimiter`, OpenAPI sin drift), `apiclient.Search`, CLI `lexdag search`, wiring `cmd/lexdagd` (`LEXDAG_AI_*`, retiro de `NoopRAGAnalyzer`), suite `RF-6..RF-8` (`-race`, Postgres 17 real), `govulncheck`/`golangci-lint` limpios y cierre atómico SDD | 2026-12-26 |
| SPEC-15 | Aprobación humana de `SPEC-15` (Suite de Evaluación Comparativa RAG) | 2026-12-27 |
| ENG-150 | Dataset evaluativo CC BY 4.0 (`datasets/eval-rag/`: 5 docs + 22 casos en `dev`/`held_out` incl. negativos difíciles y *prompt injection*), `eval.LoadDataset`, `eval.BuildStressCorpus` (`20..50` docs, PRNG determinístico) y pruebas `RF-1`/`RF-2` | 2026-12-27 |
| ENG-151 | `rag.SnapshotRetriever` compartido (`PRAnalyzer` sin regresiones), `ai.FakeContradictionDetector` Usage determinístico, `eval.CountingEmbedder` y métricas puras (`Retrieval`/`Detection`/`Efficiency`, `rapid`) | 2026-12-27 |
| ENG-152 | Orquestador `eval.Runner` (`full_context` particionado + repos aislados por estrategia), reportes JSON/Markdown en español, `EvaluateThresholds`, `lexdagd eval-rag` (*fail-closed*), receta `just eval-rag` y pruebas `RF-6`/`RF-7` | 2026-12-27 |
| ENG-153 | Suite de integración PostgreSQL 17 real (`-race`, `FORCE RLS`, `SimpleProtocol`, aislamiento cross-tenant, `93.5%` ahorro tokens en `stress`, `0` críticos D-13, `0` PII en reportes), `just ci`/`test-integration`/`web-ci` limpios y cierre atómico SDD | 2026-12-27 |
| SPEC-16 | Aprobación humana directa de `SPEC-16` (Servidor MCP Dual `stdio` + `/mcp` Stateless y cierre de `P-3` → `D-18`) | 2026-12-27 |
| ENG-160 | Dependencia `modelcontextprotocol/go-sdk v1.9.1`, núcleo `internal/mcpserver` (`Backend`, `DirectBackend`, `RemoteBackend`, `WrapUntrustedContractData`) y regla AST `mcp-tool-prohibida` en `cmd/guardrails` | 2026-12-27 |
| ENG-161 | 6 herramientas MCP (`search_clauses`, `get_clause`, `get_pr_status`, `create_draft_commit`, `open_pull_request`, `attach_clause_citation`), 4 recursos/plantillas `lexdag://` y pruebas unitarias `RF-1..RF-4` | 2026-12-27 |
| ENG-162 | Extensiones `internal/apiclient` (`Healthz`, `GetBranchDocument`, `GetBranchRules`), `lexdag mcp serve` (`stdio` + warmup `/healthz`), `/mcp` Stateless en `chi` (`RequireMCPAgentAuth` + `MCPRateLimiter`) y `LEXDAG_MCP_ENABLED` en `cmd/lexdagd` | 2026-12-27 |
| ENG-163 | Integración Postgres 17 real (`-race`, `RF-5..RF-8`: `CommandTransport`, `401`/`403`/`405`/`413`/`429`/`404`, flujo borrador + `403 AGENT_ACTION_FORBIDDEN` en `approve`/`merge` + `VerifyOrgAuditChain`, degradación/revocación en vivo, cross-tenant `FORCE RLS`), docs MCP Inspector, `ADR-0005`/`ADR-0006` → `accepted` y cierre `P-3` → `D-18` | 2026-12-27 |
| ENG-170 | Paquete `internal/observability` (OTel v1.48.0 OTLP/HTTP, modo no-op, `Shutdown`, `slog.NewMultiHandler` correlacionado + redacción anti-PII) y `govulncheck` limpio | 2026-12-27 |
| ENG-171 | Instrumentación `otelhttp` (`chi`), `RequestLogger`, Outbox, RAG/IA, MCP, Merge Gates y `pgxpool.Stat()` (0 SQL) con tests unitarios `RF-3`/`RF-4` en verde | 2026-12-27 |
| ENG-172 | Endurecimiento cloud (`PORT`, `-pooler.` *fail-fast*, *cold start* `pingWithRetry`, `LEXDAG_TRUSTED_PROXY_HOPS`, `lexdagd healthcheck`, shutdown `HTTP→Worker→OTel→DB`), `Dockerfile` distroless `nonroot`, `.dockerignore`, `render.yaml`, `deploy/neon/roles-template.sql`, `otel-lgtm` y `docs/DESPLIEGUE.md` | 2026-12-27 |
| ENG-173 | Integración `RF-7` (Postgres 17 `:5434` + MinIO `:9002` perfil R2 `region=auto` + OTLP/HTTP sin PII/secretos + `SimpleProtocol`, `-race`), `docker build` `nonroot` + job CI `docker`, `.env.example`/`justfile`/`README.md`, `just ci`/`just test-integration`/`just web-ci` en verde y cierre atómico SDD | 2026-12-27 |
| SPEC-18 | Aprobación e implementación de `SPEC-18` (Visor Editorial Completo *Warm Paper* e Historial en `web/`) | 2026-12-27 |
| ENG-180 | `@tanstack/react-router` basado en código (10 rutas, redirección compatible `SPEC-12`, retiro de `url-state.ts`), cliente HTTP ampliado sobre `schema.d.ts` sin drift, etiquetas `utils.ts`, `workspace-context.tsx` y `TopBar` editorial | 2026-12-27 |
| ENG-181 | `ReposIndexPage` (filtro archivados), `EditorialSidebar` colapsable + `BranchWorkspaceLayout`, `DocumentViewerPage` (*Warm Paper*, `terms:`, `#preambulo` vía Go cacheado, refs cruzadas/rotas, `?clause=`) y `RulesViewerPage` | 2026-12-27 |
| ENG-182 | `DocumentBlamePanel` (modo documento y línea temporal estructural por cláusula), `CommitHistoryPage` (verificación Ed25519 solo bajo demanda) y `SearchClausesPage` (consulta local, submit explícito) | 2026-12-27 |
| ENG-183 | `PRWorkspacePage` preservando HITL `SPEC-12` (`rag_contradictions`), suite `Vitest` `RF-1..RF-7` (`18/18 PASS`), `just web-ci`/`check-spec`/`check-guardrails`/`sqlc vet`/`golangci-lint`/`go test -race ./...` en verde y cierre atómico SDD | 2026-12-27 |
| SPEC-19 | Aprobación e implementación de `SPEC-19` (Editor CodeMirror 6, mutaciones editoriales y resolución visual de conflictos en `web/`) | 2026-12-27 |
| ENG-190 | `dag.ThreeWayMergeTreesForResolution` (preservando `ThreeWayMergeTrees`), `pr.Service.ResolveSyncConflicts` (2 padres, `is_pure_sync=false`, CAS, cobertura total, `outbox`, `pr.conflicts_resolved` sin PII), `POST .../prs/{prId}/sync/resolve`, OpenAPI regenerado sin drift y `TestRF1_ResolveSyncConflictsEndpointAndGate2HITL` (`-race`, Postgres 17 `:5434` PASS) | 2026-12-27 |
| ENG-191 | CodeMirror 6 (`@codemirror/*`, tema *Warm Paper*), `client.ts` ampliado (`parseMarkdown` `fetch` + `AbortSignal`, `formatMarkdown`, `multipart` CSRF sin `Content-Type` manual), `MarkdownSplitEditor` (debounce 400 ms, pausa 429, `Formatear IDs`), `CreateBranchDialog`, `ReposIndexPage`, `EditorialSidebar`, `DocumentViewerPage` (`panel=edit`), `NewDocumentPage` y `RulesViewerPage` (`mode=edit`) | 2026-12-27 |
| ENG-192 | `TopBar` (`Evidencias`), `router.tsx` (13 rutas), `PRWorkspacePage` (`Nueva propuesta`), `PRDetailView` (`Cerrar propuesta` `AlertDialog`, desacoplado de `<RouterProvider>`), `EvidenceCreateForm`/`EvidencePage`, `PRCitationsTab` interactiva (Compuerta 1) y `PRConflictsPage` (`(Base, ours, theirs)` + CodeMirror 6 + `POST .../sync/resolve`) | 2026-12-27 |
| ENG-193 | Suite `Vitest` `SPEC-19` (`RF-2..RF-7`), `just web-ci` (`7/7` archivos, `24/24` tests PASS, build OK), `golangci-lint` (0 issues), `go test -race ./...` PASS, integración `dag`/`pr`/`httpapi` PASS, `lexdagd seed` + smoke vivo `/healthz` y `/openapi.json` en `:18089` OK y cierre atómico SDD *(nota: `govulncheck` sin red DNS hacia `vuln.go.dev`)* | 2026-12-27 |
| SPEC-20 | Aprobación e implementación de `SPEC-20` (Grafo Merkle DAG `@xyflow/react`, Cloudflare Pages + Functions, `data-testid` en todo `web/` y suite E2E Playwright) | 2026-12-27 |
| ENG-200 | `buildDagLayout` determinístico (`web/src/lib/dag-layout.ts`), `CommitDagNode`, `DagGraphPage` (`/orgs/$orgId/repos/$repoId/graph`), enlaces en `TopBar` y `CommitHistoryPage`, verificación Ed25519 bajo demanda sin polling e instrumentación `data-testid` kebab-case en todas las pantallas/componentes de `web/` (+ requisito documentado en `AGENTS.md`, `CONTEXT.md` y `SPEC-20`) | 2026-12-27 |
| ENG-201 | Proxy *first-party* `web/functions/_lib/proxy.ts` (`api/[[path]].ts`, `healthz.ts`, *fail-closed* `503`, allowlist sin `/mcp`, anti-spoofing, múltiples `Set-Cookie` sin `Domain`), `_routes.json`, `_headers`, `wrangler.toml`, `.dev.vars.example`, `.gitignore`, `tsconfig.json`, `vitest.config.ts` y `docs/DESPLIEGUE.md` completo | 2026-12-27 |
| ENG-202 | Subcomando `check-e2e-quality` en `cmd/guardrails` (7 reglas anti-flakiness + tests `RF-5`), actualización de `lexdag-guardrails/SKILL.md` y suite `Vitest` `SPEC-20` (`8/8` archivos, `31/31` tests PASS) | 2026-12-27 |
| ENG-203 | `web/playwright.config.ts`, suite E2E real `web/e2e/lexdag-v1.spec.ts` (4/4 escenarios PASS en Chromium contra `lexdagd` + PostgreSQL 17 + MinIO + `seed`), `justfile`, job CI `e2e` en `.github/workflows/ci.yml`, `README.md` y cierre atómico `v1.0` | 2026-12-27 |
