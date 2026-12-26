# Arquitectura técnica de `lexdag`

> **Propósito.** Referencia técnica viva (equivalente a `architecture-overview.md`): topología, fronteras de módulos, multi-tenancy (RLS), flujos críticos, seguridad, entornos y catálogo estable de códigos de error. Para visión, decisiones `D-01..D-17` y fuera de alcance ver [`.agents/CONTEXT.md`](../.agents/CONTEXT.md).

---

## 1. Topología del sistema

```mermaid
flowchart TD
    Web["web/ — React 19 + Vite (Pages + Functions /api/*)"]
    CLI["lexdag CLI (v0.1 local + Git merge driver · v0.2 HTTP)"]
    Agent["Agentes MCP (stdio / /mcp Stateless)"]

    subgraph Server["lexdagd (Go 1.27 + chi/v5 + Huma v2)"]
        API["REST API (/api/v1/orgs/{orgId}/repos/{repoId}/...)"]
        Auth["Auth & RBAC (Sesión opaca + PAT kind + CSRF)"]
        Domain["internal/domain/ (100 % puro — depguard)"]
        Worker["Outbox Worker Pool (SKIP LOCKED + fencing)"]
        RAG["RAG Híbrido (RRF: FTS unaccent + pgvector exacto)"]
    end

    PG[("PostgreSQL 17 + pgvector + RLS")]
    S3[("MinIO / Cloudflare R2")]
    LLM["Gemini API / Fakes CI"]

    Web -->|Cookie First-Party + CSRF| Auth
    CLI -->|HTTPS + PAT / Ed25519 commit| Auth
    Agent -->|PAT kind=agent| Auth
    Auth --> API
    API --> Domain
    API --> PG
    API --> S3
    API --> RAG
    PG -->|outbox_jobs fuera de RLS| Worker
    Worker --> Domain
    Worker --> RAG
    RAG --> PG
    RAG --> LLM
```

---

## 2. Organización de módulos y frontera pura

| Ruta | Responsabilidad | Restricción |
|---|---|---|
| `cmd/lexdag` | Binario CLI único (Cobra: local + remoto + `mcp serve`) | Sin `approve`/`merge` |
| `cmd/lexdagd` | Servidor HTTP (`chi/v5` + `Huma v2`) + MCP HTTP + Worker Pool | Config validada al arranque |
| `cmd/guardrails` | Compuertas SDD/arquitectura (`check-spec`, `check-guardrails`) | Complementa `depguard` y `sqlc vet` |
| `internal/domain/clause` | Normalización, parser `goldmark` estricto, `StripOrdinalPrefix`, `FormatIDs`, referencias cruzadas | **100 % puro (`depguard`)** |
| `internal/domain/dag` | `terms:` con unidades, hashing `v1`, Ed25519, diff LIS $O(n \log n)$ ortogonal, LCA defensivo, 3-way merge, `RenderDocument`, `verify` | **100 % puro (`depguard`)** |
| `internal/domain/governance` | Merge Gates *fail-closed*, reglas de citas, evaluación `rol ∩ scopes`, checks `terms:` | **100 % puro (`depguard`)** |
| `internal/storage/postgres` | Pool `pgx/v5`, `sqlc`, helper de transacción con `set_config('app.org_id', $1, true)` | Rol app sin `BYPASSRLS` |
| `internal/storage/blobs` | Interfaz `BlobStore` (MinIO/R2), prefijo `org_id/`, SHA-256 en servidor | `Content-Disposition: attachment` |
| `internal/auth` | Argon2id (semáforo), sesiones opacas en BD, PATs `personal\|agent`, CSRF | Techo duro para `kind=agent` |
| `internal/outbox` | Cola sobre `outbox_jobs`, `notifyCh`, lease 2m, liberación `SIGTERM`, fencing token | Cero timers en reposo |
| `internal/rag` / `internal/ai` | RRF (FTS + scan exacto), validación de salida LLM, eval harness, Gemini/Fakes | Anti-*prompt injection* |
| `internal/httpapi` | Rutas REST anidadas, `/parse`, `/format`, `/openapi.json`, `/docs` | RFC 9457 |
| `internal/mcpserver` | 6 tools MCP y recursos `lexdag://` (`stdio` + `StreamableHTTPHandler Stateless`) | Datos delimitados como no confiables |

---

## 3. Aislamiento multi-tenant y matriz RLS

Detalle completo en [`ADR-0004`](./adr/0004-aislamiento-multi-tenant-y-rls.md).

- **Tablas multi-tenant (con RLS obligatorio y `FORCE ROW LEVEL SECURITY`):** `repositories`, `branches`, `commits`, `commit_documents` (documentos/cláusulas persistidos por commit), `pull_requests`, `pr_reviews`, `pr_checks`, `evidence_items`, `embeddings`, `user_keys`, `invitations`, `audit_logs`. Toda transacción ejecuta `SELECT set_config('app.org_id', $1, true)` y todas las políticas comparan contra `NULLIF(current_setting('app.org_id', true), '')::uuid` (fallo cerrado si no hay contexto).
- **Excepciones explícitas fuera de RLS:**
  - `outbox_jobs`: accedida por un rol mínimo de worker para `FOR UPDATE SKIP LOCKED`; al reclamar cada fila fija `app.org_id` del job antes de leer/escribir tablas con RLS.
  - `server_keys`: claves públicas globales del servidor (`key_id`, `public_key`, `revoked_at`) usadas para verificación criptográfica de commits de servidor y `audit_logs`.
  - Lookups pre-tenant (`users` por email para login, `sessions` por hash de cookie, `memberships(org_id, user_id)` para verificar pertenencia contra `{orgId}` de la ruta, y `personal_access_tokens` por hash ligados a una única `organization_id` verificada contra `{orgId}`): resuelven identidad y membresía antes de abrir el contexto de tenant.
- **`audit_logs`:** `REVOKE UPDATE, DELETE` al rol de aplicación + trigger inmutable + cadena `prev_hash` particionada y serializada por `organization_id` (`pg_advisory_xact_lock` con namespace de 64 bits al final de la TX) + firma **Ed25519** con `LEXDAG_SIGNING_KEY` (fuera de Neon) registrando `key_id` de `server_keys` para soportar rotación sin romper verificación histórica.

---

## 4. Rutas REST y contratos compartidos

- Base uniforme anti-IDOR: `/api/v1/orgs/{orgId}/repos/{repoId}/...`
- Utilidades de fuente única para `web/` (con *debounce*): `POST /api/v1/parse` y `POST /api/v1/format` — **exigen autenticación (sesión o PAT), `MaxBytesReader` estricto y rate limit** para evitar abuso público en Render Free.
- Commits CLI (`v0.2`): `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/tree` (devuelve `head_commit_hash`, `rules_hash` y el *tree manifest* de `(doc_key, doc_tree_hash)` hermanos para calcular y firmar `repo_tree_hash` y `lexdag-commit-v1` en cliente sin copia local completa) + `POST /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/commits` con `expected_parent_hash`, bajas explícitas (`deleted_doc_keys` vía `--delete <doc_key>`) y firma Ed25519 (recomputo + verificación + rechazo de claves revocadas + `server_received_at` + CAS). Escritura directa sobre rama protegida `main` bloqueada (`PROTECTED_BRANCH_WRITE_FORBIDDEN`).
- Re-disparo explícito de checks: `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/checks/retry` (RBAC + rate limit por PR/PAT; nunca en `GET`).
- Fusión idempotente (`v0.2+`, solo UI web): `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/merge` (3-way merge calculado fuera de TX + CAS + `gate_attestation_hash`).
- Búsqueda híbrida RAG (`v0.3`, `SPEC-14`): `POST /api/v1/orgs/{orgId}/repos/{repoId}/search` (RBAC `repo:read`, *rate limit* dedicado `searchLimiter`, modalidades `hybrid`/`fts`/`vector` sobre el `HEAD` de la rama; `fts` sin llamadas al `Embedder` ni escrituras en `embeddings`).
- Contrato OpenAPI 3.1 autogenerado por Huma v2 en `/openapi.json` → consumido por `web/` vía `openapi-typescript`. Descargas binarias S3 (`Content-Disposition: attachment`) y el endpoint `/mcp` (`StreamableHTTPHandler`) se montan directamente en `chi` fuera del wrapper JSON de Huma v2.

---

## 5. Flujo de PR, Outbox y Merge CAS

1. Al crear/actualizar un PR, la transacción crea el PR, ejecuta checks determinísticos (`terms:` + referencias colgantes) e inserta un registro en `outbox_jobs` (responde `201` con `pending`, *fail-closed*).
2. El worker drena jobs al arrancar, al recibir `notifyCh` y mediante despertar diferido en memoria (`time.AfterFunc`) *únicamente* cuando existen reintentos con `run_after` futuro (0 consultas en reposo a Neon; si Render escala a cero durante un backoff en memoria, el reintento espera al siguiente despertar o a `POST .../checks/retry`). Calcula embeddings solo para `(organization_id, clause_hash, chunk_index, model, dimensions, task_type)` nuevos, ejecuta RRF sobre el árbol post-merge, valida IDs y extractos del LLM sobre texto normalizado en servidor y hace upsert idempotente en `pr_checks` (con fencing simple `WHERE id = $1 AND attempt_count = $expected` y restricción `UNIQUE`).
3. Al aprobar/fusionar desde la UI web, el servidor verifica sesión opaca + rol vivo, calcula el 3-way merge fuera de TX (LCA defensivo), comprueba los 4 Merge Gates y actualiza `branches` con `UPDATE ... WHERE head = $expected` (CAS), registrando `gate_attestation_hash` y la entrada encadenada en `audit_logs`.

---

## 6. Seguridad, entornos y límites free-tier

- **HTTP:** `ReadHeaderTimeout`, `MaxBytesReader`, CSRF (`SameSite=Lax` + validación `Origin`/header propio compatible con proxy Pages Functions), rate limit usando `CF-Connecting-IP` cuando se valida el secreto compartido de proxy (y rate limit por `token_id`/`user_id` + header de proxy confiable de Render para tráfico directo CLI/MCP), semáforo en Argon2id.
- **Neon Free:** cero timers tocando BD en reposo, `MaxConnIdleTime < 5m`, `QueryExecModeSimpleProtocol` con endpoint pooled.
- **Render Free (512 MB):** liberación inmediata de leases en `SIGTERM`, ping de calentamiento desde `lexdag mcp serve`, `/mcp` con `Stateless: true`.
- **Entornos:** local (`docker-compose.yml`: Postgres 17 + `pgvector`, MinIO, `grafana/otel-lgtm`) y cloud free-tier (Render Free, Neon Free, Cloudflare R2, Cloudflare Pages).

---

## 7. Catálogo estable de códigos de error (`UPPER_SNAKE_CASE`)

Usados en respuestas RFC 9457 (`application/problem+json`) y en la salida `--json` del CLI:

| Código | HTTP / Uso | Significado |
|---|---|---|
| `INVALID_FRONTMATTER` | `400` / CLI | Frontmatter YAML ausente o sintácticamente inválido |
| `MISSING_REQUIRED_METADATA` | `400` / CLI | Falta `doc_key`, `title` o `doc_type` en frontmatter |
| `INVALID_DOC_KEY` | `400` / CLI | `doc_key` fuera del patrón `^[a-z0-9][a-z0-9_-]*$` |
| `DUPLICATE_DOC_KEY` | `400` / CLI | Dos o más documentos del mismo conjunto comparten el mismo `doc_key` |
| `MISSING_CLAUSE_ID` | `400` / CLI | Encabezado ATX sin identificador explícito `{#clause-id}` |
| `INVALID_CLAUSE_ID` | `400` / CLI | ID de cláusula fuera del patrón `^[a-z0-9][a-z0-9_-]*$` |
| `EMPTY_HEADING` | `400` / CLI | Encabezado ATX sin texto visible tras quitar ordinal y `{#id}` |
| `DUPLICATE_CLAUSE_ID` | `400` / CLI | Dos cláusulas comparten el mismo ID dentro del mismo documento |
| `SETEXT_HEADING_FORBIDDEN` | `400` / CLI | Encabezado setext (`===` / `---`) no permitido en modo estricto |
| `NESTED_HEADING_FORBIDDEN` | `400` / CLI | Encabezado dentro de lista o blockquote |
| `RAW_HTML_FORBIDDEN` | `400` / CLI | Bloque o etiqueta HTML cruda en documento canónico |
| `UNSAFE_LINK_SCHEME` | `400` / CLI | Enlace Markdown con esquema peligroso (`javascript:`, `data:`, `vbscript:`) |
| `MAX_HEADING_DEPTH_EXCEEDED` | `422` / CLI | Reubicación de subárbol en merge supera profundidad 6 (`######`) |
| `DANGLING_CLAUSE_REFERENCE` | `422` / CLI | Enlace interno `[texto](#id)` apunta a una cláusula inexistente |
| `UNSUPPORTED_TERM_UNIT` | `400` / CLI | Unidad desconocida o valor inválido en `terms:` |
| `INVALID_RULES_FILE` | `400` / CLI | Archivo `.lexdag/rules.yaml` malformado, con versión distinta de 1, campos desconocidos o reglas inválidas |
| `MULTIPLE_LCA_DETECTED` | `409` / CLI | El grafo presenta más de un ancestro común más bajo |
| `NO_COMMON_ANCESTOR` | `409` / CLI | Las confirmaciones no comparten ningún ancestro común en el DAG |
| `INVALID_COMMIT_GRAPH` | `422` / CLI | Grafo de confirmaciones incompleto, referencia ausente o con ciclo |
| `MERGE_CONFLICT` | `409` / CLI | Conflicto de 3-way merge (incluye `base`, `ours`, `theirs`) |
| `NON_FAST_FORWARD` | `409` | `expected_parent_hash` no coincide con el `HEAD` vigente |
| `PROTECTED_BRANCH_WRITE_FORBIDDEN` | `403` | Intento de commit directo sobre rama protegida (`main`) fuera de PR/merge |
| `INVALID_SIGNATURE` | `400` | Firma Ed25519 inválida o clave revocada |
| `AGENT_ACTION_FORBIDDEN` | `403` | PAT `kind=agent` intentó una acción reservada a humanos |
| `MERGE_GATE_BLOCKED` | `422` | Una o más compuertas del Merge Gate no están satisfechas |
| `RESOURCE_NOT_FOUND` | `404` | Recurso inexistente o fuera de la organización (anti-IDOR) |
| `CSRF_VALIDATION_FAILED` | `403` | `Origin` o header CSRF inválido en petición autenticada por cookie |
| `RATE_LIMIT_EXCEEDED` | `429` | Se excedió el límite de solicitudes permitido |
| `UNAUTHORIZED` | `401` | Credenciales ausentes, inválidas, expiradas o revocadas |
| `FORBIDDEN` | `403` | Principal autenticado sin rol o scope efectivo suficiente |
| `HUMAN_SESSION_REQUIRED` | `403` | Operación HITL reservada a sesión humana opaca en interfaz web |
| `INVALID_REQUEST` | `400` / `413` | Petición malformada o cuerpo que excede el límite permitido |
| `VALIDATION_ERROR` | `422` | Error de validación de esquema o parámetros de entrada |
| `CONFLICT` | `409` | Conflicto de unicidad o estado (p. ej. invitación pendiente duplicada o correo ya registrado) |
| `SERVICE_UNAVAILABLE` | `503` | Saturación temporal del semáforo `Argon2id` o dependencia no disponible |
| `INTERNAL_ERROR` | `500` | Error interno no controlado (sin filtrar detalles internos) |
