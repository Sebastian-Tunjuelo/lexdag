# SPEC-08 — API de Repositorios, Ramas, Confirmaciones Firmadas, Claves Ed25519 y `/parse` `/format`

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 8 — Hito `v0.2` (Repositorios Contractuales, Commits Firmados, `P-2` y Fuente Única `/parse`) |
| Tareas | ENG-080, ENG-081, ENG-082, ENG-083 |
| Referencias | `.agents/CONTEXT.md` §2.2, §2.4, §3, §4, §6, §9 (`D-02`, `D-03`, `D-06`, `D-07`, `D-08`, `D-11`, `D-14`, `D-16`), §10 (`P-2`), §11 · `GLOSSARY.md` · `SECURITY.md` · `docs/ARQUITECTURA.md` §2, §3, §4, §6, §7 · `ADR-0001` · `ADR-0002` · `ADR-0003` · `ADR-0004` · `SPEC-02` · `SPEC-03` · `SPEC-06` · `SPEC-07` |
| Aprobada por / fecha | Sebastián Tunjuelo / 2026-12-23 |

## 1. Contexto y objetivo

Con la capa de persistencia multi-tenant (`SPEC-06`) y la infraestructura de autenticación, sesiones opacas, PATs, RBAC/HITL y `Huma v2` (`SPEC-07`) operativas, esta especificación habilita el núcleo de versionado contractual del servidor `lexdagd` y cierra formalmente el pendiente **`P-2`** de [`.agents/CONTEXT.md`](../../.agents/CONTEXT.md) §10 (política operativa de rotación y revocación de claves Ed25519 de autor y de servidor).

El objetivo es exponer sobre el modelo multi-tenant con `FORCE ROW LEVEL SECURITY` ([`ADR-0004`](../adr/0004-aislamiento-multi-tenant-y-rls.md)):

1. El ciclo de vida completo de claves públicas Ed25519 de autor (`user_keys`) y la operación segura de rotación/revocación de claves del servidor (`server_keys`).
2. La gestión de repositorios contractuales (con confirmación génesis firmada por el servidor y rama protegida `main`) y ramas de trabajo.
3. El contrato de *tree manifest* (`GET .../branches/{branch}/tree`) y recepción de confirmaciones firmadas (`POST .../branches/{branch}/commits`) con recomputo íntegro en servidor (`goldmark` + `HashDocV1` + `HashTreeV1` + `HashCommit`), bajas explícitas de documentos (`deleted_doc_keys`), verificación Ed25519 anti-*backdating* (`server_received_at`) y actualización atómica *compare-and-swap* (CAS) sobre el puntero de rama ([`ADR-0001`](../adr/0001-hashing-canonico-y-firmas-ed25519.md), [`ADR-0002`](../adr/0002-semantica-ast-diff-y-3way-merge.md)).
4. Los endpoints de fuente única `POST /api/v1/parse` y `POST /api/v1/format` autenticados y con *rate limit* (`D-14`), para que el futuro editor en `web/` consuma exclusivamente el parser canónico en Go sin introducir `react-markdown`/remark.

## 2. Alcance

- **Incluye:**
  - Migraciones incrementales `goose` (`0004_repos_branches_commits_and_keys.sql` y `0005_repos_rls_and_grants.sql`) que crean las 5 tablas multi-tenant con `ENABLE` + `FORCE ROW LEVEL SECURITY`: `user_keys`, `repositories`, `commits`, `commit_documents` y `branches`, junto con políticas RLS, integridad referencial compuesta por `organization_id` y permisos mínimos para `lexdag_app` (sin `UPDATE`/`DELETE` sobre `commits` ni `commit_documents`, y sin `DELETE` sobre `user_keys`).
  - Consultas parametrizadas `sqlc` (sin `SELECT *` ni `RETURNING *`) en `internal/storage/postgres/queries/` (`user_keys.sql`, `repositories.sql`, `commits.sql`), regeneración `just sqlc-gen` y verificación `just sqlc-vet` + `just check-guardrails`.
  - Cierre formal de **`P-2`**:
    - Múltiples claves Ed25519 activas por usuario dentro de cada organización en `user_keys` (`key_id`, `public_key`, `revoked_at`, `revoked_by`, `revocation_reason`) sin borrado físico.
    - Endpoints REST de registro, listado y revocación de `user_keys` (con bloqueo estricto de `pat_agent` y auditoría Ed25519) + endpoint autenticado de solo lectura `GET /api/v1/server-keys`.
    - Subcomandos operativos en `cmd/lexdagd` (`lexdagd server-keys list` y `lexdagd server-keys revoke --key-id <hex>`) para rotar y revocar claves globales del servidor sin exponer mutaciones cross-tenant en HTTP.
  - Paquete de aplicación `internal/repo` (`repo.Service`): gestión de `user_keys`, repositorios contractuales (con commit génesis `C0` y rama `main` protegida), ramas, *tree manifest*, lectura de documentos y `.lexdag/rules.yaml`, recepción de confirmaciones firmadas (modos `user` y `server`), historial y verificación criptográfica histórica (`VerifyModeHistorical` con `server_received_at`).
  - Endpoints REST en `internal/httpapi` (`Huma v2` + OpenAPI 3.1 + RFC 9457) para `user_keys`, `server-keys`, repositorios, ramas, `GET .../tree`, `GET .../documents/{docKey}`, `GET .../rules`, `POST/GET .../commits`, `GET .../commits/{commitHash}/verify`, `POST /api/v1/parse` y `POST /api/v1/format`.
  - Extensión de `httpapi.MapError` para traducir `*clause.ParseError`, `*dag.DomainError` y `*repo.Error` a `ProblemDetails` RFC 9457 preservando los códigos estables de `docs/ARQUITECTURA.md` §7.
  - Pruebas unitarias e integración contra PostgreSQL 17 real (`RF-1..RF-8` con `-race`) y cierre atómico de `P-2` → `D-17` al completar `ENG-083`.
- **No incluye (y dónde se cubre):**
  - Almacenamiento S3/MinIO de evidencias trazables (`evidence_items`) y `just seed` → `SPEC-09`.
  - Pull Requests (`pull_requests`, `pr_reviews`, `pr_checks`), 3-way merge en servidor, conflictos `sync`, 4 Merge Gates CAS y `gate_attestation_hash` → `SPEC-10`.
  - Subcomandos remotos del CLI (`lexdag repo`, `branch`, `commit --sign`, `blame`, `verify` remoto) → `SPEC-11`.
  - UI web mínima de gobernanza (`web/`) y editor CodeMirror 6 conectado a `/parse` y `/format` → `SPEC-12` y `SPEC-19`.
  - Outbox transaccional, indexación `embeddings` y búsqueda híbrida RAG → `SPEC-13` y `SPEC-14`.
  - Protocolo `push`/`pull`/`clone`, almacén local `.lexdag/`, renombrado de `doc_key` o escritura directa sobre `main` → fuera de v1 (`.agents/CONTEXT.md` §2.4 y `D-03`).

## 3. Requisitos funcionales

**RF-1 — Esquema PostgreSQL (`0004`–`0005`), `FORCE ROW LEVEL SECURITY`, inmutabilidad y `sqlc`.**

- **Dado** la base de datos PostgreSQL 17 con las migraciones `0001..0003` de `SPEC-06` y los roles `lexdag_migrator` y `lexdag_app` (sin `BYPASSRLS`)
  **Cuando** se aplican `goose up`, `goose down` (revirtiendo `0005` y `0004`) y nuevamente `goose up`, y se ejecutan `just sqlc-gen`, `just sqlc-vet` y `just check-guardrails`
  **Entonces**:
  1. Las migraciones `0004` y `0005` aplican y revierten limpiamente sin privilegios de superusuario, creando las 5 tablas multi-tenant: `user_keys`, `repositories`, `commits`, `commit_documents` y `branches`.
  2. Todas las 5 tablas activan `ENABLE ROW LEVEL SECURITY` y `FORCE ROW LEVEL SECURITY` con políticas que evalúan `(SELECT NULLIF(current_setting('app.org_id', true), '')::uuid)` y fallan cerrado (`0` filas / error RLS) sin contexto `app.org_id`.
  3. El rol `lexdag_app` solo posee `SELECT, INSERT` sobre `commits` y `commit_documents` (inmutabilidad append-only) y `SELECT, INSERT, UPDATE` sobre `user_keys` (sin `DELETE` para preservar verificación histórica); el esquema impide desproteger la rama `main` (`CHECK (name <> 'main' OR is_protected = true)`).
  4. `just sqlc-gen`, `just sqlc-vet` y `just check-guardrails` terminan con código `0` y sin diferencias tras re-ejecutar `sqlc generate`.

**RF-2 — Política operativa `P-2`: claves Ed25519 de autor (`user_keys`) y de servidor (`server_keys`).**

- **Dado** usuarios miembros de `orgA` (`owner`, `editor`, `viewer`), un PAT `kind=agent`, un miembro exclusivo de `orgB` y el binario `cmd/lexdagd`
  **Cuando** se registran, listan y revocan claves públicas Ed25519 en `/api/v1/orgs/{orgId}/keys`, se consultan claves del servidor en `GET /api/v1/server-keys` y se ejecuta la rotación/revocación operativa de `server_keys`
  **Entonces**:
  1. `POST /api/v1/orgs/{orgId}/keys` acepta una clave pública Ed25519 en formato PEM PKIX (`lexdag keygen`) o 64 caracteres hexadecimales (32 bytes), deriva `key_id` con `dag.KeyID(pub)` en servidor, permite múltiples claves activas por usuario, rechaza duplicados en la misma organización con `409 CONFLICT` y registra `user_key.registered` en `audit_logs`.
  2. Un PAT `kind=agent` que intenta registrar o revocar una clave de autor recibe `403 AGENT_ACTION_FORBIDDEN` y genera una entrada firmada `auth.agent_action_forbidden` en `audit_logs`; un usuario sin scope `repo:write` recibe `403 FORBIDDEN`.
  3. `GET /api/v1/orgs/{orgId}/keys` (scope `repo:read`) devuelve las claves públicas (activas y revocadas, con `key_id`, `public_key_pem`, `label`, `created_at`, `revoked_at`, `revocation_reason`) del usuario autenticado o de toda la organización cuando se solicita `?all=true` (habilitando verificación entre compañeros), aislando estrictamente por `orgId` (`404 RESOURCE_NOT_FOUND` cross-org).
  4. `POST /api/v1/orgs/{orgId}/keys/{keyId}/revoke` permite al titular de la clave o a un actor con scope `admin` (`owner`, no agente) fijar `revoked_at = now()`, `revoked_by` y `revocation_reason` opcional sin borrar la fila, registrando `user_key.revoked` en `audit_logs`; revocar una clave ya revocada devuelve `409 CONFLICT`.
  5. `GET /api/v1/server-keys` (autenticado por sesión o PAT) expone las claves públicas de `server_keys` con su estado (`is_active`, `revoked_at`) en modo solo lectura; los subcomandos operativos `lexdagd server-keys list` y `lexdagd server-keys revoke --key-id <hex>` listan y revocan claves del servidor de forma exclusiva fuera de rutas HTTP multi-tenant, y reiniciar `lexdagd` con una `LEXDAG_SIGNING_KEY` revocada falla cerrado (`EnsureServerKey`).

**RF-3 — CRUD de repositorios contractuales con commit génesis firmado y rama protegida `main`.**

- **Dado** una organización `orgA` con actores `owner`, `editor` y `viewer`, y `LEXDAG_SIGNING_KEY` activa en `server_keys`
  **Cuando** se invocan `POST /api/v1/orgs/{orgId}/repos`, `GET /api/v1/orgs/{orgId}/repos`, `GET /api/v1/orgs/{orgId}/repos/{repoId}` y `PATCH /api/v1/orgs/{orgId}/repos/{repoId}`
  **Entonces**:
  1. `POST .../repos` (scope `repo:write`) valida `slug` (`^[a-z0-9][a-z0-9_-]{0,63}$`) y `name` no vacío, y en una sola transacción `WithTenantTx` crea: (a) el registro en `repositories` con `default_branch = 'main'`, (b) la confirmación génesis `C0` sobre árbol vacío (`dag.HashTreeV1(nil, "")`, `parent_hashes = []`, `author_id = principal.UserID`) firmada por el servidor (`signer_type = 'server'`), (c) la rama protegida `main` (`is_protected = true`, `head_commit_hash = C0.CommitHash`) y (d) el evento `repo.created` en `audit_logs`, respondiendo `201 Created`.
  2. Duplicar `slug` dentro de la misma organización devuelve `409 CONFLICT`; el mismo `slug` en otra organización (`orgB`) es válido y aislado.
  3. `GET .../repos` y `GET .../repos/{repoId}` (scope `repo:read`) devuelven metadatos y `head_commit_hash` vigente de `main`, excluyendo repositorios archivados en el listado por defecto salvo `?include_archived=true`.
  4. `PATCH .../repos/{repoId}` permite actualizar `name` y `description` con `repo:write`, exige scope `admin` para archivar (`archived: true`, rechazando `pat_agent` con `403 AGENT_ACTION_FORBIDDEN`) y registra `repo.updated` o `repo.archived` en `audit_logs`.

**RF-4 — Gestión de ramas, *tree manifest* (`GET .../tree`) y lectura de documentos y reglas.**

- **Dado** un repositorio en `orgA` con rama protegida `main` y confirmaciones con documentos canónicos y `.lexdag/rules.yaml` opcional
  **Cuando** se invocan `POST/GET/DELETE` sobre `/branches`, `GET .../branches/{branch}/tree`, `GET .../branches/{branch}/documents/{docKey}` y `GET .../branches/{branch}/rules`
  **Entonces**:
  1. `POST .../branches` (scope `repo:write`) crea una rama no protegida (`is_protected = false`) validando el nombre (`^[a-z0-9][a-z0-9._-]{0,127}$`, sin `/` ni `..` ni `.` final), apuntando al `head_commit_hash` de `from_branch` (por defecto `main`) o a un `from_commit_hash` existente del mismo repositorio, y audita `branch.created`; duplicar nombre devuelve `409 CONFLICT`.
  2. `DELETE .../branches/{branch}` (scope `repo:write`) rechaza siempre borrar `main` o cualquier rama con `is_protected = true` devolviendo `403 PROTECTED_BRANCH_WRITE_FORBIDDEN`; sobre ramas no protegidas elimina el puntero sin alterar `commits` y audita `branch.deleted`.
  3. `GET .../branches/{branch}/tree` (scope `repo:read`) devuelve `head_commit_hash`, `repo_tree_hash`, `rules_hash`, `has_rules`, `is_protected` y la lista ordenada por `doc_key ASC` de `(doc_key, title, doc_type, doc_tree_hash, preamble_hash)` del árbol vigente en `HEAD` (manifest liviano suficiente para que el CLI firme commits sin copia local completa).
  4. `GET .../branches/{branch}/documents/{docKey}` y `GET .../branches/{branch}/rules` (scope `repo:read`) devuelven el documento canónico (`raw_markdown`, `terms`, `clauses`, `doc_tree_hash`, `preamble_hash`, `commit_hash`) o el archivo `.lexdag/rules.yaml` y su `rules_hash` en `HEAD`, o `404 RESOURCE_NOT_FOUND` si no existen.

**RF-5 — Recepción de confirmaciones firmadas (`POST .../commits`), recomputo, bajas explícitas, anti-*backdating* y CAS.**

- **Dado** un repositorio con una rama de trabajo `feat-1` en `head = H0` y la rama protegida `main`, junto con claves activas y revocadas en `user_keys`
  **Cuando** un cliente con `repo:write` envía `POST /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/commits` con `expected_parent_hash`, `message`, `documents` (Markdown canónico), `deleted_doc_keys`, `rules_yaml`/`delete_rules` y `signature` opcional
  **Entonces**:
  1. Cualquier intento de commit directo sobre `main` (o rama con `is_protected = true`) es rechazado con `403 PROTECTED_BRANCH_WRITE_FORBIDDEN` sin insertar filas en `commits`.
  2. Si `expected_parent_hash` no coincide con el `head_commit_hash` actual de la rama (inicialmente o bajo concurrencia CAS), el servidor revierte la transacción sin dejar commits huérfanos y responde `409 NON_FAST_FORWARD`.
  3. Cada documento enviado se parsea y hashea en servidor (`clause.ParseDocument` + `dag.HashDocV1`): errores sintácticos, `doc_key` duplicados en el lote (`DUPLICATE_DOC_KEY`), HTML crudo, esquemas inseguros o `terms:` inválidos se rechazan con HTTP `400` y el código estable exacto de `docs/ARQUITECTURA.md` §7; un `rules_yaml` inválido se rechaza con `400 INVALID_RULES_FILE`; intentar borrar un `doc_key` inexistente en el padre, en conflicto con `documents` del mismo lote o enviar un commit sin cambios devuelve `422 VALIDATION_ERROR`.
  4. El servidor construye el árbol completo heredando los documentos hermanos del padre `expected_parent_hash`, aplicando `deleted_doc_keys` y los `documents` actualizados/nuevos, y recomputa `serverRepoTreeHash = dag.HashTreeV1(entries, rulesHash)`.
  5. **Modo firma de autor (`signature != nil`):** el servidor verifica que `signature.repo_tree_hash == serverRepoTreeHash`, que `signature.key_id` exista en `user_keys` de `orgId`, pertenezca a `principal.UserID` y no esté revocada (`VerifyModeLive`), fuerza `author_id = principal.UserID` y valida `dag.VerifyCommit` (sin fallback silencioso a firma de servidor). Si la firma es inválida, el hash difiere o la clave está revocada —incluso con un `timestamp_rfc3339_utc` retrodatado al pasado— responde `400 INVALID_SIGNATURE`.
  6. **Modo firma de servidor (`signature == nil`):** el servidor firma el `CommitPayload` con `LEXDAG_SIGNING_KEY` (`signer_type = 'server'`, `author_id = principal.UserID`).
  7. En la transacción `WithTenantTx`, el servidor fija `server_received_at = nowUTC`, persiste `commits` y la instantánea completa en `commit_documents`, actualiza `branches.head_commit_hash` mediante CAS `WHERE ... AND is_protected = false AND head_commit_hash = $expected_parent_hash`, audita `commit.created` en `audit_logs` y responde `201 Created`.

**RF-6 — Historial de confirmaciones y verificación criptográfica histórica (`VerifyModeHistorical`).**

- **Dado** un repositorio con confirmaciones firmadas por claves de autor (`user_keys`) y del servidor (`server_keys`), incluyendo al menos una clave revocada con `revoked_at` posterior a `server_received_at` de un commit antiguo
  **Cuando** se invocan `GET /api/v1/orgs/{orgId}/repos/{repoId}/commits`, `GET .../commits/{commitHash}` y `GET .../commits/{commitHash}/verify`
  **Entonces**:
  1. `GET .../commits` (scope `repo:read`) lista confirmaciones del repositorio (con filtro opcional `?branch=<name>` recorriendo ancestros desde el `HEAD` de la rama y parámetro `limit` de `1..100`, por defecto `50`).
  2. `GET .../commits/{commitHash}` (scope `repo:read`) devuelve el registro completo del commit (`commit_hash`, `version`, `repo_tree_hash`, `parent_hashes`, `author_id`, `authored_at_rfc3339`, `server_received_at`, `message`, `rules_hash`, `signer_type`, `signer_key_id`, `signature_hex`) y el resumen de sus documentos.
  3. `GET .../commits/{commitHash}/verify` (scope `repo:read`, solo lectura) re-parsea cada `raw_markdown` de `commit_documents` y `rules_yaml`, recomputa `doc_tree_hash`, `repo_tree_hash` y `commit_hash` según `commit.version` (`v*`), carga la clave desde `user_keys` o `server_keys` y ejecuta `dag.VerifyCommit` en modo **`VerifyModeHistorical`** usando `commit.server_received_at`.
  4. Un commit firmado antes de la revocación de su clave (`server_received_at < revoked_at`) responde `200 OK` con `valid: true` y `key_revoked: true`; si se manipula directamente en BD un documento, el árbol o la firma, o si `server_received_at >= revoked_at`, responde `200 OK` con `valid: false` y `failure_code: "INVALID_SIGNATURE"`.

**RF-7 — Fuente única de parsing y formateo (`POST /api/v1/parse` y `POST /api/v1/format`, `D-14`).**

- **Dado** un servidor `httpapi` con el parser reutilizable `goldmark` (`internal/domain/clause`), límite `MaxParseBytes` (`512 KiB`) y un *rate limiter* dedicado por principal
  **Cuando** un cliente autenticado (sesión + CSRF o PAT) o anónimo invoca `POST /api/v1/parse` y `POST /api/v1/format`
  **Entonces**:
  1. Cualquier llamada sin autenticación válida devuelve `401 UNAUTHORIZED`; una llamada por cookie sin `Origin`/CSRF válido devuelve `403 CSRF_VALIDATION_FAILED`; cuerpos mayores a `MaxParseBytes` devuelven `413 INVALID_REQUEST`; exceder la cuota del limitador dedicado devuelve `429 RATE_LIMIT_EXCEEDED` con `Retry-After` en segundos.
  2. `POST /api/v1/parse` valida y parsea el Markdown con `clause.ParseDocument`, calcula `dag.HashDocV1` (incluyendo normalización exacta de `terms:`) y evalúa `clause.CheckDanglingRefs`, respondiendo `200 OK` con `meta`, `terms`, `preamble`, `preamble_hash`, `preamble_links`, `doc_tree_hash`, `clauses` (con `clause_hash` y `links`) y `dangling_refs` (sin tocar PostgreSQL tras autenticar).
  3. Ante errores de sintaxis estricta o unidades inválidas (`INVALID_FRONTMATTER`, `MISSING_CLAUSE_ID`, `RAW_HTML_FORBIDDEN`, `UNSAFE_LINK_SCHEME`, `UNSUPPORTED_TERM_UNIT`, etc.), `POST /api/v1/parse` devuelve HTTP `400` en formato RFC 9457 con el código exacto de `docs/ARQUITECTURA.md` §7.
  4. `POST /api/v1/format` aplica `clause.FormatIDs`, devuelve `200 OK` con `formatted_markdown` y `changed`, y es estrictamente idempotente (invocarlo por segunda vez sobre `formatted_markdown` devuelve `changed: false` y bytes idénticos).

**RF-8 — Aislamiento multi-tenant anti-IDOR `404`, auditoría verificada y cierre atómico de `P-2`.**

- **Dado** dos organizaciones `orgA` y `orgB` con repositorios, ramas, confirmaciones y `user_keys` en PostgreSQL 17 real (rol `lexdag_app`)
  **Cuando** un actor de `orgB` intenta leer o mutar recursos de `orgA` (por `orgId`, `repoId`, `commitHash` o `keyId`), se ejecuta concurrencia CAS y se cierra `ENG-083`
  **Entonces**:
  1. Todo acceso cross-tenant a repositorios, ramas, árboles, documentos, confirmaciones o claves de usuario devuelve `404 RESOURCE_NOT_FOUND` (anti-IDOR, protegido por RBAC + `FORCE ROW LEVEL SECURITY`).
  2. Todas las mutaciones exitosas (`user_key.registered`, `user_key.revoked`, `repo.created`, `repo.updated`, `repo.archived`, `branch.created`, `branch.deleted`, `commit.created`) e intentos bloqueados de agente (`auth.agent_action_forbidden`) quedan encadenados y verificables con `postgres.VerifyOrgAuditChain` sin contener PII ni texto contractual en `metadata`.
  3. Al cerrar `ENG-083`, se actualizan atómicamente `planning/taskboard.md`, `docs/specs/README.md` y `.agents/CONTEXT.md` (cerrando **`P-2`** en §10 y promoviéndolo a decisión **`D-17`** en §9).

## 4. Reglas de negocio

- **Cierre de `P-2` (política operativa de rotación y revocación de claves Ed25519):**
  - **Claves de autor (`user_keys`):** acotadas por `(organization_id, user_id)` bajo `FORCE ROW LEVEL SECURITY`. Un usuario puede mantener múltiples claves activas simultáneamente para rotar con solapamiento sin interrupción. Los registros nunca se borran físicamente (`REVOKE DELETE` a `lexdag_app`): solo se revocan fijando `revoked_at`, `revoked_by` y `revocation_reason` opcional. Solo el titular o un `owner` (`admin`) puede revocar una clave; los PATs `kind=agent` nunca pueden registrar ni revocar `user_keys`.
  - **Claves de servidor (`server_keys`):** globales fuera de RLS (`ADR-0004`). Al rotar `LEXDAG_SIGNING_KEY`, el operador configura la nueva clave privada en el entorno de `lexdagd` y reinicia; `EnsureServerKey` registra automáticamente la nueva clave pública activa mientras la anterior permanece disponible para verificación histórica. La revocación de una `server_key` es exclusivamente una operación de administrador de plataforma (`lexdagd server-keys revoke --key-id <hex>`), nunca un endpoint HTTP por organización, para impedir que un tenant afecte a otros.
  - **Anti-*backdating* obligatorio (`ADR-0001`):** `POST .../commits` siempre evalúa `VerifyModeLive` (rechaza toda clave con `revoked_at IS NOT NULL`) y estampa `server_received_at` con el reloj UTC del servidor (truncado a microsegundos). La verificación histórica (`VerifyModeHistorical` en `GET .../commits/{commitHash}/verify` y `VerifyOrgAuditChain`) acepta una clave revocada únicamente si `server_received_at < revoked_at` (en commits) o `created_at < revoked_at` (en `audit_logs`).
- **Confirmación génesis `C0` y protección incondicional de `main`:** todo repositorio nace atómicamente con un commit raíz vacío `C0` firmado por el servidor (`signer_type = 'server'`) y la rama `main` (`is_protected = true`) apuntando a `C0`. Así `branches.head_commit_hash` es siempre `NOT NULL`, `GET .../tree` siempre entrega un `head_commit_hash` válido y el primer `FindLCA` en `SPEC-10` siempre encuentra un ancestro común real. Ningún endpoint de `SPEC-08` puede escribir ni borrar `main` (`403 PROTECTED_BRANCH_WRITE_FORBIDDEN`).
- **Reglas de nombres e identificadores:**
  - `repo.slug`: `^[a-z0-9][a-z0-9_-]{0,63}$`.
  - `branch.name`: `^[a-z0-9][a-z0-9._-]{0,127}$`, prohibiendo `..` y `.` final (un único segmento URL para evitar ambigüedades `%2F` entre `chi/v5`, Render y Cloudflare Pages Functions).
  - `doc_key`: `^[a-z0-9][a-z0-9_-]*$` (heredado de `SPEC-02`; renombrado de `doc_key` prohibido en v1 → alta + `deleted_doc_keys`).
- **Semántica de commits en ramas de trabajo vs. Merge Gates:** `POST .../commits` rechaza errores estructurales de parseo, `doc_key` duplicados, unidades `terms:` inválidas y `rules.yaml` malformado (porque impiden calcular hashes canónicos determinísticos). Las referencias colgantes (`DANGLING_CLAUSE_REFERENCE`) y violaciones cuantitativas de `.lexdag/rules.yaml` se permiten en commits borrador sobre ramas de trabajo y son bloqueadas por los Merge Gates de `SPEC-10`.
- **Cómputo pesado fuera de transacción y límites Render Free (512 MB):**
  - El parseo `goldmark`, normalización de `terms:`, `HashDocV1`, `HashTreeV1` y `VerifyCommit` se ejecutan fuera de la transacción de escritura.
  - `POST .../commits` admite como máximo `50` documentos por petición dentro del límite `MaxBodyBytes` (`1 MiB` por defecto); `POST /api/v1/parse` y `POST /api/v1/format` imponen `MaxParseBytes = 512 KiB` y un *rate limiter* dedicado por principal (`60 req/min`, burst `20`, perezoso sin goroutines periódicas).
  - Ningún `GET` ejecuta escrituras ni efectos secundarios.
  - Las escrituras `jsonb` en `commit_documents` utilizan `::text::jsonb` en SQL para plena compatibilidad con `QueryExecModeSimpleProtocol` de Neon Free (hallazgo empírico de `SPEC-06`).

## 5. Contrato de API / Interfaces

### 5.1 Servicio de aplicación (`internal/repo`)

```go
package repo

type Service struct { /* pool, preTenant, signer, serverKeyID, clock */ }

func NewService(pool *pgxpool.Pool, signer ed25519.PrivateKey, opts ServiceOptions) (*Service, error)

// Claves Ed25519 (P-2)
func (s *Service) RegisterUserKey(ctx context.Context, orgCtx auth.OrgContext, in RegisterUserKeyInput) (UserKeySummary, error)
func (s *Service) ListUserKeys(ctx context.Context, orgCtx auth.OrgContext, filter ListUserKeysFilter) ([]UserKeySummary, error)
func (s *Service) RevokeUserKey(ctx context.Context, orgCtx auth.OrgContext, keyID, reason string) (UserKeySummary, error)
func (s *Service) ListServerKeys(ctx context.Context) ([]ServerKeySummary, error)

// Repositorios y ramas
func (s *Service) CreateRepository(ctx context.Context, orgCtx auth.OrgContext, in CreateRepoInput) (RepoSummary, error)
func (s *Service) ListRepositories(ctx context.Context, orgCtx auth.OrgContext, includeArchived bool) ([]RepoSummary, error)
func (s *Service) GetRepository(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID) (RepoSummary, error)
func (s *Service) UpdateRepository(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, in UpdateRepoInput) (RepoSummary, error)
func (s *Service) CreateBranch(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, in CreateBranchInput) (BranchSummary, error)
func (s *Service) ListBranches(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID) ([]BranchSummary, error)
func (s *Service) GetBranch(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, branch string) (BranchSummary, error)
func (s *Service) DeleteBranch(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, branch string) error

// Árbol, documentos, confirmaciones y verificación histórica
func (s *Service) GetBranchTree(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, branch string) (TreeManifest, error)
func (s *Service) GetBranchDocument(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, branch, docKey string) (DocumentSnapshot, error)
func (s *Service) GetBranchRules(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, branch string) (RulesSnapshot, error)
func (s *Service) CreateCommit(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, branch string, in CreateCommitInput) (CommitDetail, error)
func (s *Service) ListCommits(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, filter ListCommitsFilter) ([]CommitSummary, error)
func (s *Service) GetCommit(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, commitHash string) (CommitDetail, error)
func (s *Service) VerifyCommit(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, commitHash string) (CommitVerifyReport, error)
```

### 5.2 Endpoints HTTP (`internal/httpapi`, OpenAPI 3.1 + RFC 9457)

| Método y ruta | Auth | Scope / Regla | Respuesta éxito | Errores principales (`code`) |
| --- | --- | --- | --- | --- |
| `POST /api/v1/orgs/{orgId}/keys` | Sesión + CSRF o PAT `personal` | `repo:write` (rechaza `pat_agent`) | `201` clave registrada (`key_id`, `public_key_pem`, `label`, `created_at`) | `400 INVALID_SIGNATURE`, `403 AGENT_ACTION_FORBIDDEN` / `FORBIDDEN`, `404`, `409 CONFLICT` |
| `GET /api/v1/orgs/{orgId}/keys` | Sesión o PAT | `repo:read` (`?all=true`, `?active_only=true`) | `200` lista de `user_keys` | `401`, `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND` |
| `POST /api/v1/orgs/{orgId}/keys/{keyId}/revoke` | Sesión + CSRF o PAT `personal` | Propia o `admin` (rechaza `pat_agent`) | `200` clave con `revoked_at` | `401`, `403 AGENT_ACTION_FORBIDDEN` / `FORBIDDEN`, `404`, `409 CONFLICT` |
| `GET /api/v1/server-keys` | Sesión o PAT | Autenticado (solo lectura) | `200` lista de `server_keys` públicas | `401 UNAUTHORIZED`, `429 RATE_LIMIT_EXCEEDED` |
| `POST /api/v1/orgs/{orgId}/repos` | Sesión + CSRF o PAT | `repo:write` | `201` repo + `head_commit_hash` (`C0`) | `401`, `403`, `404`, `409 CONFLICT`, `422 VALIDATION_ERROR` |
| `GET /api/v1/orgs/{orgId}/repos` | Sesión o PAT | `repo:read` (`?include_archived=true`) | `200` lista de repositorios | `401`, `403`, `404` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}` | Sesión o PAT | `repo:read` | `200` repositorio + `main` `head_commit_hash` | `401`, `403`, `404 RESOURCE_NOT_FOUND` |
| `PATCH /api/v1/orgs/{orgId}/repos/{repoId}` | Sesión + CSRF o PAT | `repo:write` (`admin` para `archived: true`) | `200` repositorio actualizado | `401`, `403 AGENT_ACTION_FORBIDDEN` / `FORBIDDEN`, `404`, `422` |
| `POST /api/v1/orgs/{orgId}/repos/{repoId}/branches` | Sesión + CSRF o PAT | `repo:write` | `201` rama creada | `401`, `403`, `404`, `409 CONFLICT`, `422 VALIDATION_ERROR` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches` | Sesión o PAT | `repo:read` | `200` lista de ramas | `401`, `403`, `404` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}` | Sesión o PAT | `repo:read` | `200` rama | `401`, `403`, `404` |
| `DELETE /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}` | Sesión + CSRF o PAT | `repo:write` (nunca protegidas) | `204` | `401`, `403 PROTECTED_BRANCH_WRITE_FORBIDDEN` / `FORBIDDEN`, `404` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/tree` | Sesión o PAT | `repo:read` | `200` `head_commit_hash`, `repo_tree_hash`, `rules_hash`, `documents[]` | `401`, `403`, `404` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/documents/{docKey}` | Sesión o PAT | `repo:read` | `200` documento completo (`raw_markdown`, `terms`, `clauses`, hashes) | `401`, `403`, `404` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/rules` | Sesión o PAT | `repo:read` | `200` `rules_yaml`, `rules_hash`, `rules[]` | `401`, `403`, `404` |
| `POST /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/commits` | Sesión + CSRF o PAT | `repo:write` (nunca rama protegida) | `201` confirmación persistida con `server_received_at` | `400` (`INVALID_SIGNATURE`, `DUPLICATE_DOC_KEY`, `INVALID_RULES_FILE`, errores parser/terms), `403 PROTECTED_BRANCH_WRITE_FORBIDDEN`, `404`, `409 NON_FAST_FORWARD`, `413 INVALID_REQUEST`, `422 VALIDATION_ERROR` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/commits` | Sesión o PAT | `repo:read` (`?branch=`, `?limit=`) | `200` lista de confirmaciones | `401`, `403`, `404`, `422` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/commits/{commitHash}` | Sesión o PAT | `repo:read` | `200` detalle de confirmación + manifest | `401`, `403`, `404` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/commits/{commitHash}/verify` | Sesión o PAT | `repo:read` (solo lectura) | `200` reporte `{valid, commit_hash, repo_tree_hash, signer_type, signer_key_id, key_revoked, server_received_at, documents_verified, failure_code?, failure_detail?}` | `401`, `403`, `404` |
| `POST /api/v1/parse` | Sesión + CSRF o PAT | Autenticado + `MaxParseBytes` + rate limit dedicado | `200` documento parseado, `doc_tree_hash`, `terms`, `clauses`, `dangling_refs` | `400` (códigos exactos parser/`terms`), `401`, `403 CSRF_VALIDATION_FAILED`, `413 INVALID_REQUEST`, `429 RATE_LIMIT_EXCEEDED` |
| `POST /api/v1/format` | Sesión + CSRF o PAT | Autenticado + `MaxParseBytes` + rate limit dedicado | `200` `{formatted_markdown, changed}` | `400 INVALID_FRONTMATTER`, `401`, `403 CSRF_VALIDATION_FAILED`, `413 INVALID_REQUEST`, `429 RATE_LIMIT_EXCEEDED` |

### 5.3 Payload de `POST .../branches/{branch}/commits`

```json
{
  "expected_parent_hash": "<64 hex>",
  "message": "Actualiza límite de responsabilidad en CSA",
  "documents": [
    { "markdown": "---\ndoc_key: csa-cloud\n..." }
  ],
  "deleted_doc_keys": ["anexo-obsoleto"],
  "rules_yaml": "version: 1\nrules: []\n",
  "delete_rules": false,
  "signature": {
    "version": "v1",
    "repo_tree_hash": "<64 hex>",
    "commit_hash": "<64 hex>",
    "timestamp_rfc3339_utc": "2026-12-23T20:00:00Z",
    "key_id": "<64 hex>",
    "signature_hex": "<128 hex>"
  }
}
```

- `signature` es opcional: si está presente se valida estrictamente como firma de autor (`user_keys`, `VerifyModeLive`, sin fallback); si se omite, firma el servidor (`LEXDAG_SIGNING_KEY`).
- `rules_yaml` (puntero opcional) y `delete_rules: true` son mutuamente excluyentes (`422 VALIDATION_ERROR` si ambos están presentes). Si ambos se omiten, se heredan `rules_yaml` y `rules_hash` del commit padre.

### 5.4 Subcomandos operativos en `cmd/lexdagd`

```text
lexdagd                                       # modo por defecto: inicia servidor HTTP
lexdagd server-keys list                      # lista server_keys (key_id, label, created_at, revoked_at)
lexdagd server-keys revoke --key-id <64-hex>  # revoca una clave global en server_keys (requiere LEXDAG_APP_DSN)
```

Códigos de error estables utilizados: todos pertenecen ya al catálogo de `docs/ARQUITECTURA.md` §7 (`INVALID_FRONTMATTER`, `MISSING_REQUIRED_METADATA`, `INVALID_DOC_KEY`, `DUPLICATE_DOC_KEY`, `MISSING_CLAUSE_ID`, `INVALID_CLAUSE_ID`, `EMPTY_HEADING`, `DUPLICATE_CLAUSE_ID`, `SETEXT_HEADING_FORBIDDEN`, `NESTED_HEADING_FORBIDDEN`, `RAW_HTML_FORBIDDEN`, `UNSAFE_LINK_SCHEME`, `UNSUPPORTED_TERM_UNIT`, `INVALID_RULES_FILE`, `NON_FAST_FORWARD`, `PROTECTED_BRANCH_WRITE_FORBIDDEN`, `INVALID_SIGNATURE`, `AGENT_ACTION_FORBIDDEN`, `RESOURCE_NOT_FOUND`, `CSRF_VALIDATION_FAILED`, `RATE_LIMIT_EXCEEDED`, `UNAUTHORIZED`, `FORBIDDEN`, `INVALID_REQUEST`, `VALIDATION_ERROR`, `CONFLICT`, `INTERNAL_ERROR`). No se requieren códigos nuevos en §7.

## 6. Modelo de datos

Migraciones secuenciales `goose` en `internal/storage/postgres/migrations/` (reversibles con `-- +goose Up` / `-- +goose Down`):

- `0004_repos_branches_commits_and_keys.sql`: crea `user_keys`, `repositories`, `commits`, `commit_documents` y `branches`.
- `0005_repos_rls_and_grants.sql`: habilita `ENABLE` + `FORCE ROW LEVEL SECURITY` y políticas en las 5 tablas, más `REVOKE ALL` / `GRANT` mínimos a `lexdag_app`.

### 6.1 Matriz de tablas y política RLS

| Tabla | Clasificación RLS y permisos `lexdag_app` | Clave / Restricciones clave | Índices principales |
| --- | --- | --- | --- |
| `user_keys` | **`ENABLE` + `FORCE RLS`** (`FOR ALL`) · `SELECT, INSERT, UPDATE` (sin `DELETE`) | `id uuid PK`, `organization_id FK`, `user_id FK`, `key_id text (64 hex)`, `public_key bytea (32B)`, `label`, `created_at`, `revoked_at`, `revoked_by FK`, `revocation_reason`, `UNIQUE (organization_id, key_id)`, `UNIQUE (organization_id, public_key)`, `CHECK (revoked_at IS NULL OR revoked_at >= created_at)` | `UNIQUE (organization_id, key_id)`, `idx_user_keys_org_user (organization_id, user_id)` |
| `repositories` | **`ENABLE` + `FORCE RLS`** (`FOR ALL`) · `SELECT, INSERT, UPDATE` | `id uuid PK`, `organization_id FK`, `slug (~ '^[a-z0-9][a-z0-9_-]{0,63}$')`, `name`, `description`, `default_branch = 'main'`, `created_by FK`, `created_at`, `updated_at`, `archived_at`, `UNIQUE (organization_id, slug)`, `UNIQUE (organization_id, id)` | `UNIQUE (organization_id, slug)`, `idx_repositories_org_created (organization_id, created_at DESC)` |
| `commits` | **`ENABLE` + `FORCE RLS`** (`FOR SELECT`, `FOR INSERT`) · `SELECT, INSERT` (append-only) | `PK (organization_id, repo_id, commit_hash)`, `FK (organization_id, repo_id) → repositories`, `version (~ '^v[1-9][0-9]*$')`, `repo_tree_hash (64 hex)`, `parent_hashes text[]`, `author_id FK users`, `authored_at_rfc3339 text`, `server_received_at timestamptz`, `message`, `gate_attestation_hash`, `rules_yaml text`, `rules_hash text`, `signer_type IN ('user','server')`, `user_key_id` (`FK (organization_id, user_key_id) → user_keys`), `server_key_id` (`FK → server_keys`), `signature_hex (128 hex)`, `CHECK` excluyente entre `user_key_id` y `server_key_id` | `PK (organization_id, repo_id, commit_hash)`, `idx_commits_org_repo_received (organization_id, repo_id, server_received_at DESC)` |
| `commit_documents` | **`ENABLE` + `FORCE RLS`** (`FOR SELECT`, `FOR INSERT`) · `SELECT, INSERT` (append-only) | `PK (organization_id, repo_id, commit_hash, doc_key)`, `FK (organization_id, repo_id, commit_hash) → commits`, `doc_key (~ '^[a-z0-9][a-z0-9_-]*$')`, `title`, `doc_type`, `doc_tree_hash (64 hex)`, `preamble_hash`, `raw_markdown text`, `terms_json jsonb` (objeto), `clauses_json jsonb` (arreglo) | `PK (organization_id, repo_id, commit_hash, doc_key)` |
| `branches` | **`ENABLE` + `FORCE RLS`** (`FOR ALL`) · `SELECT, INSERT, UPDATE, DELETE` | `PK (organization_id, repo_id, name)`, `FK (organization_id, repo_id) → repositories`, `FK (organization_id, repo_id, head_commit_hash) → commits`, `name (~ '^[a-z0-9][a-z0-9._-]{0,127}$' AND NOT LIKE '%..%' AND right(name,1) <> '.')`, `head_commit_hash NOT NULL (64 hex)`, `is_protected boolean`, `CHECK (name <> 'main' OR is_protected = true)`, `created_by FK`, `created_at`, `updated_at` | `PK (organization_id, repo_id, name)`, `idx_branches_org_repo_head (organization_id, repo_id, head_commit_hash)` |

Todas las políticas RLS aplican `organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid)`. Los eventos registrados en `audit_logs` (sin PII ni contenido contractual en `metadata`) son: `user_key.registered`, `user_key.revoked`, `repo.created`, `repo.updated`, `repo.archived`, `branch.created`, `branch.deleted`, `commit.created`.

## 7. Interfaz

Sin interfaz gráfica React en esta etapa (`SPEC-12` y `SPEC-19`). Las superficies visibles para usuarios/integradores son:

- Contrato OpenAPI 3.1 actualizado automáticamente por Huma v2 en `GET /openapi.json` y `GET /docs`, con todos los esquemas de repositorios, ramas, confirmaciones, claves Ed25519 y `/parse`/`/format` listos para `openapi-typescript`.
- Salida diagnóstica en español en errores RFC 9457 (`detail`) y en los subcomandos operativos `lexdagd server-keys list` y `lexdagd server-keys revoke`.

## 8. Seguridad y privacidad

- **Protección contra *backdating* y suplantación de firma (`ADR-0001`, `P-2`):** `author_id` se fuerza siempre desde `orgCtx.Principal.UserID`; `user_keys` comprueba pertenencia `(organization_id, user_id, key_id)`; `POST .../commits` siempre ejecuta `VerifyModeLive` (rechaza claves revocadas independientemente del timestamp del cliente) y registra `server_received_at` desde el reloj del servidor.
- **Separación de autoridad sobre `server_keys`:** ningún tenant puede revocar claves globales del servidor por HTTP; la revocación es estrictamente operativa (`lexdagd server-keys revoke`) y `EnsureServerKey` impide arrancar con una clave revocada.
- **Protección de rama principal y techo duro de agentes (`ADR-0003`):** doble barrera (aplicación + `CHECK` / `WHERE is_protected = false` en PostgreSQL) impide escribir o borrar `main` fuera del flujo de Merge Gate (`SPEC-10`); `pat_agent` queda bloqueado en registro/revocación de `user_keys` y archivado de repositorios (`403 AGENT_ACTION_FORBIDDEN` + `audit_logs`).
- **Aislamiento multi-tenant (`ADR-0004`):** las 5 tablas nuevas llevan `FORCE ROW LEVEL SECURITY` y FKs compuestas con `organization_id`; cualquier acceso cross-tenant responde `404 RESOURCE_NOT_FOUND`.
- **Protección DoS en `/parse` y `/format`:** autenticación obligatoria, CSRF en cookies, `MaxParseBytes = 512 KiB`, *rate limiter* dedicado por principal y reutilización de la instancia única `goldmark.Markdown` (sin asignaciones por petición ni consultas a BD tras autenticar).
- **Privacidad (`SECURITY.md` §2):** `commits.author_id` almacena únicamente UUID opaco (compatible con pseudonimización Ley 1581 en `users`); logs estructurados y `audit_logs.metadata` nunca registran `raw_markdown`, mensajes de commit ni correos electrónicos (solo UUIDs, `doc_key`, `commit_hash`, `key_id` y `branch`).

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Integración (Postgres) + Herramientas | `RF-1: Migraciones goose 0004-0005 up/down/up, FORCE RLS en las 5 tablas, inmutabilidad commits/commit_documents, sqlc generate/vet y check-guardrails` |
| RF-2 | Integración HTTP + Postgres + CLI `lexdagd` | `RF-2: Registro, listado y revocacion de user_keys con bloqueo pat_agent (AGENT_ACTION_FORBIDDEN), GET /server-keys y subcomandos lexdagd server-keys list/revoke` |
| RF-3 | Integración HTTP + Postgres | `RF-3: CRUD de repositorios con commit genesis C0 firmado por servidor, rama main protegida, unicidad de slug por org y archivado solo admin` |
| RF-4 | Integración HTTP + Postgres | `RF-4: Ramas (crear, listar, bloquear borrado de main con PROTECTED_BRANCH_WRITE_FORBIDDEN), GET /tree manifest, GET /documents/{docKey} y GET /rules` |
| RF-5 | Integración HTTP + Postgres (concurrencia) | `RF-5: POST /commits con recomputo goldmark/HashTreeV1, deleted_doc_keys, rules_yaml, firma autor/servidor, rechazo clave revocada anti-backdating, bloqueo main y CAS concurrente 409 NON_FAST_FORWARD` |
| RF-6 | Integración HTTP + Postgres | `RF-6: Historial GET /commits (con filtro branch) y GET /commits/{hash}/verify en VerifyModeHistorical con clave rotada/revocada y deteccion de manipulacion en BD` |
| RF-7 | Unitaria + Integración HTTP | `RF-7: POST /api/v1/parse y POST /api/v1/format autenticados, idempotencia de FormatIDs, codigos exactos de parser/terms, limite MaxParseBytes 413 y rate limit dedicado 429` |
| RF-8 | Integración HTTP + Postgres (multi-tenant) | `RF-8: Aislamiento cross-tenant 404 anti-IDOR en repos/ramas/commits/user_keys y verificacion integral VerifyOrgAuditChain tras flujo completo` |

## 10. Fuera de alcance y decisiones diferidas

- Evidencias trazables S3/MinIO (`evidence_items`) y `just seed` → `SPEC-09`.
- Pull Requests, 3-way merge en servidor, conflictos `sync`, 4 Merge Gates CAS y `gate_attestation_hash` → `SPEC-10`.
- Comandos remotos del CLI (`lexdag repo`, `branch`, `commit --sign`, `blame`, `verify` remoto) consumiendo estos endpoints → `SPEC-11`.
- UI web mínima de gobernanza y promoción de `ADR-0003`/`ADR-0004` a `accepted` → `SPEC-12`.
- Editor CodeMirror 6 conectado a `POST /api/v1/parse` y `POST /api/v1/format` → `SPEC-19`.
- Búsqueda híbrida RAG (`embeddings` + `outbox_jobs`) → `SPEC-13` y `SPEC-14`.

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-23 | Creación en estado `En revisión` | Tarea `SPEC-08` del taskboard (`v0.2` — Etapa 8, cierre propuesto de `P-2`) |
| 2026-12-23 | Aprobación humana de `SPEC-08` y sus 5 concreciones (cierre de `P-2`, commit génesis `C0`, firmas duales en `POST .../commits`, nombres de rama de un solo segmento y límites de `/parse` y `/format`); cambio de estado a `Aprobada` | Aprobación del líder humano |
| 2026-12-23 | Implementación completa de `ENG-080..083`: migraciones `goose` `0004..0005` (`user_keys`, `repositories`, `commits`, `commit_documents`, `branches` con `FORCE RLS`, append-only en `commits`/`commit_documents` y no-`DELETE` en `user_keys`), consultas `sqlc` (`user_keys.sql`, `repositories.sql`, `commits.sql`, `::text::jsonb` para `SimpleProtocol`), `internal/repo` (gestión `user_keys`/`server_keys`, commit génesis `C0`, ramas de un solo segmento, `tree` manifest, `CreateCommit` con recomputo `goldmark`/`HashTreeV1`, firma dual autor/servidor, anti-*backdating* `VerifyModeLive`/`VerifyModeHistorical` y CAS), endpoints REST en `internal/httpapi` (`Huma v2`, RFC 9457, `MapError` extendido, `/api/v1/parse` y `/api/v1/format` autenticados con `MaxParseBytes = 512 KiB` y *rate limiter* dedicado) y subcomandos operativos `lexdagd server-keys list|revoke`. Verificado en verde con `RF-1..RF-8` (`-race`, Postgres 17 real en `:5433`, incl. fix de `resource_id` en auditoría `auth.agent_action_forbidden` de `RegisterUserKey`), `check-spec`, `check-guardrails`, `sqlc vet`, `golangci-lint` (0 issues) y `govulncheck` (0 vulnerabilidades). Cierre de `P-2` → `D-17` en `.agents/CONTEXT.md` | Cierre de implementación (`Implementada`) |
