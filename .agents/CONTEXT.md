# `lexdag` — Contexto raíz del proyecto

> **Estado del proyecto al 2026-12-27.** **Hitos `v0.1` (`SPEC-01..SPEC-05`), `v0.2` (`SPEC-06..SPEC-12`), `v0.3` (`SPEC-13..SPEC-16`) y `v1.0` (`SPEC-17..SPEC-20` — Observabilidad OTel, despliegue cloud, visor editorial completo *Warm Paper*, editor CodeMirror 6, resolución visual de conflictos, Grafo Merkle DAG `@xyflow/react`, Cloudflare Pages + Functions, `data-testid` en todo `web/` y suite E2E Playwright real) completados.** `P-1` cerrado y promovido a `D-16`; `P-2` cerrado y promovido a `D-17`; `P-3` cerrado y promovido a `D-18` (sin pendientes abiertos). **`ADR-0001..ADR-0006` en `accepted`.**
>
> **Propósito de este documento.** Fuente única de verdad sobre visión, alcance, hitos, decisiones (`D-01..D-18`), pendientes (ninguno abierto) y convenciones de `lexdag`. Cualquier agente o colaborador debe poder trabajar leyendo este archivo y sus enlaces sin releer conversaciones previas.
>
> Estados: **Decidido** (vinculante) · **Propuesto** (vigente a falta de confirmación) · **Pendiente** (requiere decisión humana).
>
> Última actualización: 2026-12-27 (Cierre de `SPEC-20` e hito `v1.0` — Grafo Merkle DAG `@xyflow/react`, Cloudflare Pages + Functions, requisito `data-testid` en `web/` y suite E2E Playwright real).

---

## Índice

1. Qué es `lexdag`
2. Fases y alcance
3. Usuarios, roles e identidad
4. Stack tecnológico y hosting
5. Sistema de diseño y UX
6. Tratamiento de datos, privacidad y seguridad
7. Calidad, operación y metodología de desarrollo
8. Métricas y analítica
9. Registro de decisiones (`D-01..D-18`)
10. Pendientes abiertos
11. Convenciones para agentes

---

## 1. Qué es `lexdag`

- **Identidad:** proyecto insignia open-source en Go (`github.com/Sebastian-Tunjuelo/lexdag`) de **control de versiones verificable para documentos legales y de compliance Tech/SaaS** (NDAs, SLAs, CSAs, DPAs), con licencia **Apache-2.0** para código y **CC BY 4.0** para datasets demostrativos ([`NOTICE`](../NOTICE)).
- **Por qué no Git (+ merge driver + CODEOWNERS + GitHub Actions):** GitHub ya cubre revisiones humanas y ausencia de conflictos de merge (Gates 2 y 3). `lexdag` resuelve lo que Git por líneas no modela: identidad y diff ortogonal por cláusula ignorando renumeración (`v0.1`), evidencia trazable obligatoria por cambio (Gate 1), términos de portada tipados con unidades y reglas interdocumento (`.lexdag/rules.yaml`), detección RAG evaluada y MCP con *human-in-the-loop* real (`v0.2+`).
- ***Prior art* y referencia de mercado:** en Go, `dolthub/dolt` y `treeverse/lakeFS` validan VCS fuera de código; en dominio legal open-source, `OpenContracts` (Python, DMS), `Accord Project` (TS) y `LegalDown` (Python) delegan versionado a Git plano o no combinan Merkle DAG por cláusula + Merge Gates con evidencia + RAG evaluado + MCP HITL en un solo motor Go.
- **Disclaimer:** herramienta técnica de gestión y trazabilidad documental; **no constituye asesoría legal**.

---

## 2. Fases y alcance

### 2.1 Hito `v0.1` (`SPEC-01..05`) — Decidido
Núcleo determinístico puro en Go + CLI local (`fmt`, `diff`, `check`, `keygen`, `verify`) + ***Git merge driver*** (`git config merge.lexdag.driver`). Publicable y útil sobre Git sin servidor.

### 2.2 Hito `v0.2` (`SPEC-06..12`) — Decidido
Backend multi-tenant en Go (`lexdagd`) con PostgreSQL RLS, sesiones opacas en BD, PATs tipados, S3/MinIO de evidencias, PRs `rama → main`, Merge Gates *fail-closed* con CAS, CLI remota que envía commits firmados por HTTP API (sin `push`/`pull`) y **UI web mínima de gobernanza (`SPEC-12`)** sobre proxy local de Vite para completar el ciclo HITL (`login`, vista de PR y `approve`/`merge`) de extremo a extremo.

### 2.3 Hitos `v0.3` y `v1.0` (`SPEC-13..20`) — Propuesto
- **`v0.3` (`SPEC-13..16`):** Outbox resiliente (`SKIP LOCKED` + despertar en memoria para backoff), RAG híbrido (`pgvector` + FTS `unaccent` + RRF), suite de evaluación RAG con *baseline Full-Context* (calidad, tokens, costo y latencia) y servidor MCP dual (`stdio` + `/mcp` Stateless).
- **`v1.0` (`SPEC-17..20` — opcional/pulido):** observabilidad OTel, despliegue Render Free + Neon Free + Cloudflare R2 y workspace editorial completo *Warm Paper* (editor CodeMirror 6 + grafo `@xyflow/react` + Cloudflare Pages/Functions + E2E Playwright).

### 2.4 Explícitamente fuera de v1 — Decidido

| Elemento fuera de alcance | Sustituto en v1 |
|---|---|
| Parseo/edición de binarios `.docx` o PDF | Markdown canónico ATX + `{#clause-id}` y frontmatter YAML |
| Almacén local `.lexdag/` y protocolo `push`/`pull`/`clone` | `v0.1`: CLI + *Git merge driver*; `v0.2`: `POST .../commits` con `expected_parent_hash` |
| Subcomandos `approve` y `merge` en el CLI | Exclusivos de la interfaz web con sesión opaca en BD |
| Diff3 intra-cláusula por párrafos | Conflicto explícito `409 Conflict` con `(base, ours, theirs)` |
| Renombrado de `doc_key` | Alta y baja explícita de documento |
| Índice HNSW en `pgvector` | Scan exacto filtrado por `organization_id` y `repo_id` |
| Segundo parser Markdown en `web/` (`react-markdown`/remark) | `POST /parse` y `POST /format` desde Go (con *debounce*) |
| Anclaje externo de `HEAD` (timestamping/blockchain) | Firmas Ed25519 (autor CLI + `LEXDAG_SIGNING_KEY` fuera de Neon) |
| WebSockets / colaboración en tiempo real | Polling con TanStack Query |

Ningún elemento de esta tabla se construye en v1 sin abrir una decisión nueva en §9.

> Desglose atómico de las 20 SPECs y orden de construcción: [`planning/pbp-development.md`](../planning/pbp-development.md). Estado vivo: [`planning/taskboard.md`](../planning/taskboard.md).

---

## 3. Usuarios, roles e identidad

- **Roles RBAC por organización:** `owner`, `approver`, `editor`, `viewer`.
- **Scopes PAT:** `repo:read`, `repo:write`, `pr:draft`, `pr:review`, `pr:merge`, `evidence:write`, `admin`. Permisos efectivos = **`rol_vivo_en_BD ∩ scopes_del_token`**.
- **Sesiones humanas opacas en BD (sin JWT):** token aleatorio hasheado en BD; login local con `Argon2id` (concurrencia limitada para 512 MB RAM Render), cuentas demo sembradas (`editor` y `approver`) e invitaciones (ver `P-1`).
- **PATs tipados (`personal` | `agent`):** techo duro en servidor para `kind=agent` (prohíbe `pr:review`, `pr:merge` y `admin`). Credenciales PAT del CLI almacenadas en el keychain del SO.
- **HITL:** `approve` y `merge` exclusivos de UI web. Detalle en [`ADR-0003`](../docs/adr/0003-auth-hitl-y-modelo-de-tokens.md).

---

## 4. Stack tecnológico y hosting

- **Lenguaje / Core:** Go `1.27+`, `yuin/goldmark` (`parser.WithAttribute()` + `extension.Table`), `golang.org/x/text/unicode/norm`, `gopkg.in/yaml.v3`, `crypto/ed25519`, `spf13/cobra`.
- **Backend / API:** `chi/v5` + `Huma v2` (OpenAPI 3.1, RFC 9457), `pgx/v5`, `sqlc` (`version: "2"` schema), `pressly/goose`, `pgvector-go`, `aws-sdk-go-v2/s3`.
- **IA / MCP / Obs:** `google.golang.org/genai` + fakes determinísticos CI (*Groq opcional*), `modelcontextprotocol/go-sdk/mcp` (versión exacta fijada al instalar), `log/slog` + OpenTelemetry + `grafana/otel-lgtm`.
- **Calidad:** `justfile` portable (`[windows]`/`[unix]`), `golangci-lint` v2 (`depguard`), **`tools.mod`** aislado (`go tool -modfile=tools.mod` para `govulncheck`, `deadcode`, `sqlc`, `goose`, `dlv`), `pgregory.net/rapid`, `Fuzz*`, `testing.B`/`benchstat` (1k y 10k cláusulas), `gcc` (`-race`).
- **Frontend (`web/`):** React 19 + Vite + TypeScript + Tailwind v4 + `shadcn/ui` + TanStack Router/Query + `openapi-typescript` + CodeMirror 6 + `@xyflow/react` + Playwright.
- **Cloud Free-Tier:** Render Free + Neon Free (sin timers en reposo, `MaxConnIdleTime < 5m`, `QueryExecModeSimpleProtocol`) + Cloudflare R2 + Cloudflare Pages (+ Functions `/api/*`).
- **Idioma:** 100 % español en capas humanas; inglés técnico en código, SQL, rutas REST y códigos de error.

> Topología, fronteras de módulos, RLS, flujos críticos y catálogo de errores: [`docs/ARQUITECTURA.md`](../docs/ARQUITECTURA.md) y [`docs/adr/`](../docs/adr/).

---

## 5. Sistema de diseño y UX

Estética *Warm Paper / Calm Editorial* (`#FAF8F4` lienzo, `#1E2028` tinta, `Newsreader`/`Source Serif 4` para cláusulas, `DM Sans`/`Inter` para UI, `JetBrains Mono` para hashes/IDs). Contraste AA, bordes de control ≥ 3:1 y diff accesible para daltonismo (`−` + tachado / `+` + subrayado). Vista previa de `web/` conectada a `POST /parse` y `POST /format` de Go.

- **Referentes visuales UX/UI (solo inspiración editorial, no base de código):** [`arihantjain4/Tribune`](https://github.com/arihantjain4/Tribune) (paleta cálida y tokens de diff), [`outline/outline`](https://github.com/outline/outline) (workspace documental limpio y sidebar colapsable) y [`docmost/docmost`](https://github.com/docmost/docmost) (árbol jerárquico e historial).

---

## 6. Tratamiento de datos, privacidad y seguridad

- **Privacidad (Ley 1581):** `author_id` en confirmaciones es UUID opaco (pseudonimización de `users` sin invalidar hashes); prohibido subir PII a cláusulas o mensajes de commit por inmutabilidad del Merkle DAG; dataset demo exclusivamente con plantillas CC BY 4.0 adaptadas ([`NOTICE`](../NOTICE)).
- **Seguridad desde el día 1:** ver [`SECURITY.md`](../SECURITY.md) y [`docs/ARQUITECTURA.md`](../docs/ARQUITECTURA.md) §6 (RLS `set_config`, CSRF, `CF-Connecting-IP` + secreto de proxy, `ReadHeaderTimeout`, `MaxBytesReader`, auth/rate-limit en `/parse` y `/format`, SHA-256 S3 en servidor, `Content-Disposition: attachment` y delimitación anti-*prompt injection*).

---

## 7. Calidad, operación y metodología de desarrollo

- **Metodología:** Spec-Driven Development según [`planning/sdd-process.md`](../planning/sdd-process.md) con specs redactadas *Just-in-Time* (solo `SPEC-01` y `SPEC-02` al arranque) y caja de tiempo de 1–2 sesiones por SPEC (1.5× → recortar opcionales). Plan de herramientas y skills JIT en [`planning/pbp-development.md`](../planning/pbp-development.md) §3.
- **Testing:** TDD + `rapid` + `Fuzz*` en `internal/domain/`; integración contra PostgreSQL real (incluyendo tests cross-tenant RLS esperando `404`); `benchstat` en 1k y 10k cláusulas; pruebas Vitest y E2E con Playwright en `web/` (`SPEC-20`) apoyadas en atributos `data-testid` estables en kebab-case en todas las pantallas y controles interactivos clave (en complemento a locators accesibles por rol/etiqueta).
- **Vocabulario de dominio:** [`GLOSSARY.md`](../GLOSSARY.md) (lenguaje ubicuo puro).

---

## 8. Métricas y analítica

- **Núcleo determinístico:** latencia y asignaciones (`testing.B` + `benchstat`) para 1,000 y 10,000 cláusulas (referencia inicial del spike: 18.8 ms/op para parsear/hashear 2 documentos de 1,000 cláusulas + diff).
- **Evaluación RAG (`SPEC-15`):** comparativa *Full-Context baseline* vs. FTS vs. Vector vs. RRF sobre contradicciones sembradas, negativos difíciles, subconjunto retenido y corpus de estrés (20–50 docs), separando recuperación (`Recall@K`, `MRR`) de detección end-to-end (`Precision`, `Recall`, `FPR`) y reportando tokens, costo y latencia.

---

## 9. Registro de decisiones (`D-01..D-18`)

> Cada entrada registra el **qué y por qué** de la decisión; los detalles técnicos (regex, SQL, firmas, algoritmos) viven únicamente en [`docs/ARQUITECTURA.md`](../docs/ARQUITECTURA.md) y [`docs/adr/`](../docs/adr/) para evitar duplicación.

| # | Decisión | Estado |
|---|---|---|
| D-01 | **Mix Ideal SDD + OSS y jerarquía única:** estructura descrita en `AGENTS.md`; skills externas nunca anulan `CONTEXT.md` ni ADRs; `.agents/skills/` solo versiona skills propias. | Decidido |
| D-02 | **Idioma y licencias:** 100 % español en capas humanas; inglés técnico en código/SQL/REST/códigos de error; **Apache-2.0** (código) y **CC BY 4.0** (`datasets/`). | Decidido |
| D-03 | **Alcance de `v0.1` y puente CLI ↔ servidor:** `v0.1` es CLI + *Git merge driver* + CI check (sin `.lexdag/` ni `push`/`pull`). En `v0.2`, `lexdag commit --sign` consulta el *tree manifest* remoto (`GET .../tree`) y envía commits firmados con CAS (bloqueando escritura directa a `main`). | Decidido |
| D-04 | **HITL y sesiones opacas:** `approve`/`merge` exclusivos de UI web (UI mínima de gobernanza al cierre de `v0.2` en `SPEC-12`); sesiones opacas en BD (sin JWT), PATs tipados (`personal\|agent`) y endurecimiento CSRF/proxy. Ver [`ADR-0003`](../docs/adr/0003-auth-hitl-y-modelo-de-tokens.md). | Decidido (`ADR-0003` *Accepted*) |
| D-05 | **Fuera de alcance de v1:** se bloquean explícitamente los elementos de §2.4. | Decidido |
| D-06 | **Hashing canónico `v1` y Ed25519:** serialización binaria con prefijos de longitud, separación de dominio, ordinales fuera del hash sin afectar cardinales, `key_id`/`revoked_at` anti-*backdating* y soporte permanente de versiones `v*`. Ver [`ADR-0001`](../docs/adr/0001-hashing-canonico-y-firmas-ed25519.md). | Decidido (`ADR-0001` *Accepted*) |
| D-07 | **Parser estricto `goldmark`, referencias y `RenderDocument`:** AST único en Go sin HTML crudo ni esquemas peligrosos, `{#clause-id}` único por doc, cuerpo padre sin hijas, `#preambulo` y serialización determinística. Ver [`ADR-0002`](../docs/adr/0002-semantica-ast-diff-y-3way-merge.md). | Decidido (`ADR-0002` *Accepted*) |
| D-08 | **`terms:` con unidades exactas y reglas cross-documento:** `{value, unit}` en unidades exactas sin aproximaciones con pérdida (`days` separado de calendario `months`/`years`) y reglas (`=`, `<=`, `>=`) en `.lexdag/rules.yaml`. | Decidido |
| D-09 | **Diff ortogonal (LIS $O(n \log n)$), LCA defensivo y Merge CAS:** `Moved` (vía LIS) y `Modified` ortogonales + `MetadataChanged`/`PreambleChanged`/`RulesChanged`; 3-way merge en todos los niveles con conflicto explícito y CAS fuera de TX. Ver [`ADR-0002`](../docs/adr/0002-semantica-ast-diff-y-3way-merge.md). | Decidido (`ADR-0002` *Accepted*) |
| D-10 | **4 Merge Gates *fail-closed*:** (1) citas verificables para cambios sustantivos (`Added`/`Modified`/`Removed`/`MetadataChanged`/`TermChanged`/`PreambleChanged`/`RulesChanged` y `Moved` cross-padre/doc); (2) aprobación humana siempre atada al `head` vigente — la exclusión de commits puros de `sync` (resultado automático 0-conflictos de `ThreeWayMerge`) aplica **solo a la elegibilidad del aprobador**, nunca a conservar aprobaciones previas tras cambiar `head`; (3) cero conflictos 3-way merge; (4) cero hallazgos `critical` y cero checks sin resolver. | Decidido |
| D-11 | **RLS, excepciones acotadas y `audit_logs` firmado Ed25519:** `FORCE RLS` + `set_config` con rol sin `BYPASSRLS`, excepciones explícitas para `outbox_jobs`, `server_keys` y lookups pre-tenant; `audit_logs` inmutable, encadenado por organización y firmado con Ed25519 (`server_keys`/`key_id`). Ver [`ADR-0004`](../docs/adr/0004-aislamiento-multi-tenant-y-rls.md). | Decidido (`ADR-0004` *Accepted*) |
| D-12 | **Outbox resiliente (Render/Neon):** cero timers tocando BD en reposo, drenado al arrancar, `notifyCh` + despertar diferido en memoria (`time.AfterFunc`) para backoff (asumiendo que si Render escala a cero el reintento espera al siguiente despertar o `POST .../checks/retry`), fencing simple con `attempt_count`, liberación `SIGTERM` y `dead_letter` (máx. 5 intentos). Ver [`ADR-0005`](../docs/adr/0005-outbox-transaccional-y-worker-pool.md). | Decidido (`ADR-0005` *Accepted*) |
| D-13 | **RAG híbrido y evaluación honesta:** scan exacto `pgvector` v1 (org-scoped, clave única incl. `chunk_index`) + FTS `'spanish'`/`unaccent` + RRF; validación normalizada de salidas LLM en servidor; solo `terms:` emite `critical` automático; eval con *Full-Context baseline* (calidad, tokens, costo y latencia). Ver [`ADR-0006`](../docs/adr/0006-rag-hibrido-y-validacion-llm.md). | Decidido (`ADR-0006` *Accepted*) |
| D-14 | **Fuente única de parsing en `web/`:** CodeMirror 6 conectado a `POST /parse` y `POST /format` autenticados en Go (con *debounce*); sin `react-markdown`/remark. | Decidido |
| D-15 | **20 SPECs atómicas, `tools.mod` aislado y skills externas preinstaladas:** specs de 1–2 sesiones redactadas JIT (`SPEC-01` y `SPEC-02` primero); herramientas Go aisladas en `tools.mod` para no contaminar `go.mod` raíz; skills externas instaladas vía `skills-lock.json` (fuera de Git vía `.gitignore`) + `Context7 MCP` para APIs recientes. | Decidido |
| D-16 | **Identidad multi-organización, roles BD y cierre de `P-1` (`SPEC-06`):** membresía `memberships(organization_id, user_id, role)`; sesiones humanas opacas a nivel de usuario; PATs acotados a una sola `organization_id` con `CHECK` anti-`agent` en BD (`pr:review`/`pr:merge`/`admin` prohibidos); `invitations` 100 % dentro de `FORCE RLS` (aceptación siempre exige `(org_id, token)`); pseudonimización Ley 1581 en `users` preservando `users.id`; recuperación solo manual/seed en demo v1; roles PostgreSQL `lexdag_migrator` y `lexdag_app` (sin `SUPERUSER` ni `BYPASSRLS`); y mapeo `uuid` en `sqlc` a `github.com/google/uuid.UUID`. | Decidido |
| D-17 | **Política operativa de claves Ed25519 y cierre de `P-2` (`SPEC-08`):** `user_keys` acotadas por `(organization_id, user_id)` bajo `FORCE RLS` sin `DELETE` (solo revocación con `revoked_at`, `revoked_by`, `revocation_reason`), múltiples claves activas simultáneas y bloqueo estricto de `pat_agent` (`403 AGENT_ACTION_FORBIDDEN` + `audit_logs`); `server_keys` expuestas en solo lectura vía `GET /api/v1/server-keys` y revocables únicamente por operación de plataforma (`lexdagd server-keys revoke --key-id <hex>`); `POST .../commits` evalúa siempre `VerifyModeLive` y registra `server_received_at` (anti-*backdating*); verificación histórica (`GET .../commits/{hash}/verify` y `VerifyOrgAuditChain`) compara `server_received_at < revoked_at` / `created_at < revoked_at`. Además, todo repositorio nace con commit génesis `C0` firmado por servidor y rama `main` protegida, y las ramas usan un solo segmento URL sin `/` ni `..`. | Decidido |
| D-18 | **Autenticación del servidor MCP dual y cierre de `P-3` (`SPEC-16`):** el endpoint remoto `/mcp` (`StreamableHTTPHandler` `Stateless: true` en `chi`, fuera de Huma v2) exige exclusivamente **`Authorization: Bearer <PAT kind=agent>`** (rechazando cookies de sesión humana con `401 UNAUTHORIZED` + `WWW-Authenticate` y PATs `kind=personal` con `403 FORBIDDEN`, con *rate limit* dedicado y `LEXDAG_MCP_ENABLED=true` por defecto); el transporte local `lexdag mcp serve` (`stdio` con ping inicial `GET /healthz`) también permite `pat_personal` emitiendo advertencia en `stderr` sin filtrar el token. OAuth 2.1 / RFC 9728 queda diferido fuera de `v0.3`. | Decidido |

---

## 10. Pendientes abiertos

> **Sin pendientes abiertos.** `P-1` quedó cerrado en `SPEC-06` (`D-16`), `P-2` quedó cerrado en `SPEC-08` (`D-17`) y `P-3` quedó cerrado en `SPEC-16` (`D-18`) en §9.

---

## 11. Convenciones para agentes

- Respetar todo lo marcado **Decidido**; para cambiarlo, abrir primero una entrada nueva en §9.
- Sin `SPEC-NN` `Aprobada` no se escribe código de producción (regla SDD).
- No implementar nada listado en §2.4.
- `internal/domain/` 100 % puro (protegido por `depguard`).
- Reutilizar la instancia de `goldmark.Markdown` (hallazgo del spike).
- `SELECT set_config('app.org_id', $1, true)` en toda transacción multi-tenant (nunca `SET LOCAL ... = $1`).
- Sin `go install ...@latest`; herramientas Go fijadas en `tools.mod` (`go get -modfile=tools.mod -tool` y `go tool -modfile=tools.mod`).
- Pruebas nombradas por `RF-n` (TDD + `rapid` + `Fuzz*` en dominio; integración contra Postgres real).
- Toda pantalla (`web/src/pages/`) y componente interactivo clave (`web/src/components/`) debe incluir atributos `data-testid` estables en kebab-case para pruebas Vitest y Playwright (sin reemplazar la accesibilidad semántica).
- Cero PII en logs, telemetría o commits; delimitar texto contractual como dato no confiable ante LLM/MCP.
- Actualizar `taskboard.md`, `docs/specs/README.md` y `.agents/CONTEXT.md` (si aplica) en el mismo cambio al cerrar tareas.
