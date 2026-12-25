# SPEC-06 — PostgreSQL, Migraciones `goose`, RLS (`memberships`) y `sqlc`

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 6 — Hito `v0.2` (Persistencia Multi-Tenant, RLS y Guardrails) |
| Tareas | ENG-060, ENG-061, ENG-062, ENG-063 |
| Referencias | `.agents/CONTEXT.md` §2.2, §2.4, §3, §4, §6, §9 (`D-04`, `D-06`, `D-11`, `D-15`), §10 (`P-1`), §11 · `GLOSSARY.md` · `SECURITY.md` · `docs/ARQUITECTURA.md` §2, §3, §6, §7 · `ADR-0001` · `ADR-0003` · `ADR-0004` · `SPEC-01` · `SPEC-03` |
| Aprobada por / fecha | Sebastián Tunjuelo / 2026-12-20 |

## 1. Contexto y objetivo

Al completarse el hito `v0.1` (`SPEC-01..SPEC-05`), `lexdag` abre el hito **`v0.2`** construyendo los cimientos de persistencia multi-tenant del backend (`lexdagd`) sobre PostgreSQL 17. Esta especificación establece el entorno local reproducible (`docker-compose.yml`), la separación de roles sin `BYPASSRLS`, las migraciones incrementales `goose` del núcleo de identidad y gobernanza (cerrando formalmente el pendiente **`P-1`** de `.agents/CONTEXT.md` §10), la capa tipada `sqlc` sobre `pgx/v5`, el registro inmutable y firmado con Ed25519 en `audit_logs` y la compuerta automatizada `cmd/guardrails check-guardrails` junto con la skill propia `lexdag-guardrails`.

El diseño implementa de forma estricta [`ADR-0004`](../adr/0004-aislamiento-multi-tenant-y-rls.md) y prepara la base compatible con Neon Free (PgBouncer / `QueryExecModeSimpleProtocol`, `MaxConnIdleTime < 5m`, cero timers tocando BD en reposo) sin adelantar tablas de specs posteriores (`repos`, `PRs`, `outbox`, `embeddings`), que se incorporan incrementalmente en `SPEC-08`, `SPEC-10`, `SPEC-13` y `SPEC-14`.

## 2. Alcance

- **Incluye:**
  - Entorno local reproducible en `docker-compose.yml` con PostgreSQL 17 (`pgvector/pgvector:pg17`), `healthcheck` y script de inicialización de 2 roles dedicados (`lexdag_migrator` y `lexdag_app`, ambos sin `SUPERUSER` ni `BYPASSRLS`).
  - Fijación con versión exacta en `tools.mod` de `sqlc`, `goose` y `dlv` (`planning/pbp-development.md` §3.1) y recetas portables en `justfile` (`db-up`, `db-down`, `migrate-up`, `migrate-down`, `migrate-status`, `sqlc-gen`, `sqlc-vet`, `check-guardrails`, `test-integration`).
  - Migraciones incrementales `goose` en `internal/storage/postgres/migrations/` (numeración con ceros a la izquierda `0001_...`..`0003_...`) para las **8 tablas núcleo**: `organizations`, `users`, `memberships`, `sessions`, `personal_access_tokens`, `server_keys`, `invitations` y `audit_logs`.
  - Cierre formal de **`P-1`**: membresía multi-organización (`memberships`), sesiones opacas a nivel de usuario (`sessions`), PATs acotados a una única `organization_id` con techo duro para `kind='agent'` reforzado también por restricción `CHECK` en BD, invitaciones por token hasheado de un solo uso bajo `FORCE ROW LEVEL SECURITY`, pseudonimización de `users` (Ley 1581) y recuperación de cuenta solo manual/seed en v1.
  - Políticas `ENABLE` + `FORCE ROW LEVEL SECURITY` con `(SELECT NULLIF(current_setting('app.org_id', true), '')::uuid)` en `invitations` y `audit_logs`; excepciones explícitas fuera de RLS documentadas y acotadas (`organizations`, `users`, `memberships`, `sessions`, `personal_access_tokens`, `server_keys`).
  - `sqlc.yaml` (`version: "2"`, `sql_package: "pgx/v5"`) + consultas SQL en `internal/storage/postgres/queries/` + reglas CEL estáticas en `sqlc vet` (sin requerir BD viva).
  - Funciones puras de hashing/firma/verificación de auditoría en `internal/domain/dag` (`HashAuditEntryV1`, `SignAuditEntry`, `VerifyAuditEntry`, `VerifyAuditChain`, `CanonicalizeAuditMetadata`) sin romper `depguard`.
  - Paquete `internal/storage/postgres`: pool `pgx/v5` (`MaxConnIdleTime < 5m`, `MinConns: 0`, soporte `QueryExecModeSimpleProtocol`), `VerifyRoleSafety`, `WithTenantTx` con `SELECT set_config('app.org_id', $1, true)`, `PreTenantStore`, `AppendAuditLog` serializado por `organization_id` mediante `pg_advisory_xact_lock` (namespace 64 bits) y `VerifyOrgAuditChain`, más mapeo anti-IDOR (`ErrNotFound` / `RESOURCE_NOT_FOUND`).
  - Subcomando `cmd/guardrails check-guardrails` (con tests unitarios) + skill propia `.agents/skills/lexdag-guardrails/SKILL.md` + integración en `.github/workflows/ci.yml` con servicio PostgreSQL 17 real.
- **No incluye (y dónde se cubre):**
  - Endpoints HTTP de login, Argon2id, emisión/revocación de sesiones y PATs, RBAC `rol ∩ scopes`, CSRF y Huma v2 → `SPEC-07`.
  - Tablas `repositories`, `branches`, `commits`, `commit_documents`, `user_keys` y cierre de `P-2` → `SPEC-08`.
  - MinIO en `docker-compose.yml`, tabla `evidence_items` y dataset seed (`just seed`) → `SPEC-09`.
  - Tablas `pull_requests`, `pr_reviews`, `pr_checks` → `SPEC-10`.
  - Tabla `outbox_jobs` y rol mínimo de worker → `SPEC-13`.
  - Extensiones `vector`/`unaccent` y tabla `embeddings` → `SPEC-14`.
  - Servicio `grafana/otel-lgtm` en `docker-compose.yml` → `SPEC-17`.
  - Flujos de recuperación de contraseña por correo/SMTP u OAuth externo → fuera de v1 (`P-1` / `ADR-0003`).

## 3. Requisitos funcionales

**RF-1 — Entorno PostgreSQL 17 reproducible, separación de roles sin `BYPASSRLS` y herramientas en `tools.mod`.**

- **Dado** un entorno local con Docker Compose o un entorno CI con PostgreSQL 17 y el archivo `tools.mod` del repositorio
  **Cuando** se levanta la base de datos (`just db-up`), se valida el pool de aplicación con `postgres.NewPool` + `postgres.VerifyRoleSafety` y se invocan `sqlc`, `goose` y `dlv` vía `go tool -modfile tools.mod`
  **Entonces**:
  1. `docker-compose.yml` arranca `pgvector/pgvector:pg17` con `healthcheck` y ejecuta `docker/postgres/init/01-roles.sql` creando los roles `lexdag_migrator` (propietario de la BD `lexdag`, sin `SUPERUSER` ni `BYPASSRLS`) y `lexdag_app` (sin `SUPERUSER`, sin `BYPASSRLS` y sin propiedad sobre las tablas).
  2. `postgres.NewPool` configura `MinConns = 0`, `MaxConnIdleTime < 5m` (por defecto `4m`) y, cuando `SimpleProtocol = true`, fija `ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol` (compatible con PgBouncer / Neon Free).
  3. `postgres.VerifyRoleSafety` consulta `pg_roles` para `current_user`: retorna `nil` con `lexdag_app` y devuelve error (*fail-closed*) si la conexión usa un rol `SUPERUSER` o con `BYPASSRLS`.
  4. `sqlc`, `goose` y `dlv` quedan fijados con versión exacta en `tools.mod` (sin contaminar `go.mod` raíz y sin `@latest`).

**RF-2 — Migraciones incrementales `goose` del núcleo de identidad, membresía multi-organización (`P-1`) y techo duro de PATs.**

- **Dado** una instancia limpia de PostgreSQL 17 con los roles `lexdag_migrator` y `lexdag_app`
  **Cuando** se ejecuta `goose up` (con `lexdag_migrator`), luego `goose down` hasta versión `0` y nuevamente `goose up`
  **Entonces**:
  1. Todas las migraciones (`0001_...`..`0003_...`) aplican y revierten limpiamente sin errores y sin requerir privilegios de superusuario.
  2. Se crean exactamente las 8 tablas núcleo: `organizations`, `users`, `memberships`, `sessions`, `personal_access_tokens`, `server_keys`, `invitations` y `audit_logs`, con sus claves primarias, claves foráneas, restricciones `CHECK` e índices de soporte RLS.
  3. Un mismo usuario en `users` puede tener filas en `memberships` para 2 o más organizaciones con roles distintos dentro de `{owner, approver, editor, viewer}`, mientras sus `sessions` operan a nivel de usuario (`user_id`, sin `organization_id`) con `token_hash` SHA-256 de 32 bytes.
  4. En `personal_access_tokens`, toda fila pertenece a una única `organization_id`, tiene `kind IN ('personal', 'agent')` y un `CHECK` de esquema rechaza cualquier intento de insertar o actualizar un token `kind = 'agent'` con cualquiera de los scopes `pr:review`, `pr:merge` o `admin`.
  5. En `invitations`, el token se almacena únicamente como `token_hash` SHA-256 único de 32 bytes, un índice único parcial impide duplicar invitaciones pendientes para el mismo `(organization_id, email)`, y los `CHECK` impiden que una invitación esté simultáneamente aceptada y revocada.
  6. En `users`, la pseudonimización (Ley 1581) exige `pseudonymized_at IS NOT NULL`, `email IS NULL`, `password_hash IS NULL` e `is_active = false`, preservando `users.id` intacto para no romper referencias históricas.

**RF-3 — Aislamiento multi-tenant estricto con `FORCE ROW LEVEL SECURITY`, `set_config` y mapeo anti-IDOR.**

- **Dado** dos organizaciones `orgA` y `orgB` con filas en `invitations` y `audit_logs`, y un pool conectado exclusivamente como `lexdag_app` (sin `BYPASSRLS`)
  **Cuando** se ejecutan lecturas, inserciones, actualizaciones y consumos de invitaciones con y sin `WithTenantTx`
  **Entonces**:
  1. Toda transacción en `WithTenantTx(ctx, pool, orgID, fn)` valida `orgID != uuid.Nil` y ejecuta `SELECT set_config('app.org_id', $1, true)` (nunca `SET LOCAL ... = $1`).
  2. Cualquier consulta sobre `invitations` o `audit_logs` ejecutada sin contexto `app.org_id` (o con valor vacío) retorna `0` filas en lectura y falla por política RLS en escritura (*fail-closed*).
  3. Dentro de `WithTenantTx(ctx, pool, orgB, ...)`, buscar, listar, revocar o aceptar una invitación o leer `audit_logs` pertenecientes a `orgA` devuelve `0` filas / `postgres.ErrNotFound` (código estable `RESOURCE_NOT_FOUND`, equivalente a HTTP `404` anti-IDOR), y cualquier intento de insertar con `organization_id = orgA` falla por `WITH CHECK`.
  4. Al concluir `WithTenantTx` (con `Commit` o `Rollback`), la misma conexión reutilizada del pool tiene `current_setting('app.org_id', true)` vacío o nulo, tanto en protocolo extendido como con `QueryExecModeSimpleProtocol`, sin fuga de contexto entre tenants.
  5. El acceso a las tablas fuera de RLS (`organizations`, `users`, `memberships`, `sessions`, `personal_access_tokens`, `server_keys`) está encapsulado exclusivamente en `PreTenantStore` con consultas parametrizadas acotadas.

**RF-4 — `audit_logs` inmutable, encadenado por organización (`pg_advisory_xact_lock`) y firmado con Ed25519 (`server_keys`).**

- **Dado** una clave Ed25519 del servidor registrada en `server_keys` (`key_id`, `public_key`, `revoked_at`) y dos organizaciones `orgA` y `orgB`
  **Cuando** se registran eventos mediante `AppendAuditLog` (secuencial y concurrentemente), se intenta mutar o borrar `audit_logs` y se verifica la cadena con `VerifyOrgAuditChain`
  **Entonces**:
  1. `AppendAuditLog` adquiere `SELECT pg_advisory_xact_lock($1)` con clave de 64 bits derivada con namespace fijo (`lexdag-audit-lock-v1`) por `organization_id`, obtiene el último `(seq, entry_hash)` de la organización, trunca `created_at` a microsegundos UTC, calcula `entry_hash` (`lexdag-audit-v1`) y firma con Ed25519 (`lexdag-audit-sig-v1`) mediante las funciones puras de `internal/domain/dag`, e inserta la fila con `server_key_id`.
  2. Bajo concurrencia real (al menos 20 goroutines escribiendo simultáneamente en `orgA` mientras otro grupo escribe en `orgB`), ninguna transacción falla por colisión de `seq` ni produce bifurcaciones de `prev_hash`, y `VerifyOrgAuditChain` valida `100 %` de los eslabones en ambas organizaciones de forma independiente.
  3. Todo intento de `UPDATE`, `DELETE` o `TRUNCATE` sobre `audit_logs` falla con el rol `lexdag_app` (por `REVOKE` y ausencia de políticas RLS de escritura) y también falla bajo `lexdag_migrator` por el trigger `BEFORE UPDATE OR DELETE`.
  4. Tras rotar la clave del servidor (`key_1` revocada con `revoked_at` posterior a sus entradas + nueva `key_2` activa en `server_keys`), `VerifyOrgAuditChain` valida la cadena histórica completa comparando `created_at < revoked_at`; si cualquier campo, `prev_hash` o firma es alterado, `VerifyAuditChain` devuelve error con código `INVALID_SIGNATURE`.

**RF-5 — Generación `sqlc` (`version: "2"`, `pgx/v5`) y reglas estáticas `sqlc vet`.**

- **Dado** `sqlc.yaml` en la raíz del repositorio apuntando a `internal/storage/postgres/migrations` y `internal/storage/postgres/queries`
  **Cuando** se ejecutan `just sqlc-gen` y `just sqlc-vet`
  **Entonces**:
  1. `sqlc generate` produce código determinístico en `internal/storage/postgres/db/` usando `pgx/v5` y mapeando `uuid` a `github.com/google/uuid.UUID`, sin diferencias al re-ejecutarlo.
  2. `sqlc vet` evalúa reglas CEL estáticas sin requerir BD viva y rechaza consultas que contengan `SET LOCAL`, `SELECT *` o `UPDATE`/`DELETE` sobre `audit_logs`, retornando código `0` sobre el conjunto válido del repositorio.

**RF-6 — Compuerta `cmd/guardrails check-guardrails`, skill `lexdag-guardrails` y actualización de CI.**

- **Dado** el binario `cmd/guardrails`, el repositorio `lexdag` y el flujo `.github/workflows/ci.yml`
  **Cuando** se ejecuta `just check-guardrails` (y `just ci` / GitHub Actions)
  **Entonces**:
  1. `cmd/guardrails` soporta el subcomando `check-guardrails` (además de `check-spec`) con pruebas unitarias que verifican detección positiva y negativa de cada regla:
     - Prohibición de `SET LOCAL` combinado con `app.org_id` en archivos `.sql` y `.go` de producción.
     - Cobertura RLS en `internal/storage/postgres/migrations/*.sql`: toda tabla con columna `organization_id` debe declarar `ENABLE ROW LEVEL SECURITY`, `FORCE ROW LEVEL SECURITY` y política con `NULLIF(current_setting('app.org_id', true), '')::uuid`, o figurar explícitamente en la lista cerrada de excepciones de `ADR-0004` (`memberships`, `personal_access_tokens`, `outbox_jobs`).
     - Inmutabilidad de `audit_logs` en migraciones (`REVOKE UPDATE, DELETE` para `lexdag_app` y trigger `BEFORE UPDATE OR DELETE`).
     - Ausencia de registro de subcomandos CLI prohibidos (`approve`, `merge`, `push`, `pull`, `clone`) en `internal/cli` y `cmd/lexdag`.
     - Validación de `sqlc.yaml` (`version: "2"`, `pgx/v5` y reglas `vet` declaradas) y, si existe `web/package.json`, prohibición de `react-markdown`, `remark` y `rehype`.
  2. Existe `.agents/skills/lexdag-guardrails/SKILL.md` documentando el uso coordinado de `depguard`, `sqlc vet`, `check-spec` y `check-guardrails`, y `AGENTS.md` actualiza su estado a disponible.
  3. `.github/workflows/ci.yml` incorpora `check-guardrails`, `sqlc vet` y un servicio PostgreSQL 17 que crea `lexdag_migrator`/`lexdag_app`, aplica `goose up` y ejecuta las pruebas de integración con `-race`.

**RF-7 — Propiedades `rapid` de auditoría canónica y cierre atómico de `P-1`.**

- **Dado** entradas de auditoría generadas aleatoriamente con metadatos JSON anidados, timestamps en zonas horarias diversas y claves Ed25519 válidas o rotadas
  **Cuando** se ejecuta la suite de propiedades `pgregory.net/rapid` en `internal/domain/dag` y se completa `ENG-063`
  **Entonces**:
  1. `CanonicalizeAuditMetadata` es idempotente y produce bytes idénticos ante permutaciones de claves de objeto, espacios insignificantes y representaciones decimales equivalentes (p. ej. `1.0` vs `1`), simulando con fidelidad el round-trip sobre PostgreSQL `jsonb`.
  2. `HashAuditEntryV1`, `SignAuditEntry` y `VerifyAuditChain` verifican cadenas válidas de longitud arbitraria y detectan sistemáticamente cualquier mutación de campo, reordenamiento, duplicación o borrado de eslabones.
  3. Al cerrar `ENG-063`, se actualizan atómicamente `planning/taskboard.md`, `docs/specs/README.md` y `.agents/CONTEXT.md` (cerrando `P-1` en §10 y promoviéndolo a decisión `D-16` en §9).

## 4. Reglas de negocio

- **Cierre de `P-1` (identidad, membresía, invitaciones y recuperación en v1):**
  - Un usuario pertenece a `0..N` organizaciones mediante `memberships(organization_id, user_id, role)`.
  - Las sesiones humanas (`sessions`) son a nivel de usuario y nunca fijan una organización en la cookie; cada petición HTTP (`SPEC-07`+) valida `memberships(orgId, userId)` antes de abrir `WithTenantTx`.
  - Los PATs (`personal_access_tokens`) están ligados a una única `organization_id` y a un `user_id`; su autorización efectiva será `rol_vivo_en_BD ∩ scopes_del_token` (`SPEC-07`) y `kind = 'agent'` nunca puede contener `pr:review`, `pr:merge` ni `admin` (garantizado por `CHECK` en PostgreSQL desde `SPEC-06`).
  - Las invitaciones (`invitations`) son de un solo uso por `token_hash` (SHA-256), caducan en `expires_at` y permanecen **100 % dentro de `FORCE ROW LEVEL SECURITY`**: la aceptación siempre recibe `(org_id, token)` para ejecutarse dentro de `WithTenantTx(ctx, orgID)` mediante actualización atómica condicionada (`WHERE accepted_at IS NULL AND revoked_at IS NULL AND expires_at > now()`) seguida de alta/actualización en `memberships`.
  - La recuperación de cuenta en demo v1 es exclusivamente manual/seed (sin flujo de correo ni tokens de reseteo por email).
- **Orden y alcance de `pg_advisory_xact_lock`:** la serialización de `audit_logs` se invoca siempre **al final de la transacción de negocio** para minimizar la contención y únicamente bloquea la organización afectada usando un entero firmado de 64 bits derivado de `SHA-256("lexdag-audit-lock-v1" || orgID)`.
- **Precisión temporal y serialización canónica de `audit_logs`:**
  - `created_at` se normaliza siempre a UTC truncado a microsegundos (`time.Microsecond`) y se formatea como `2006-01-02T15:04:05.000000Z` antes de hashear para coincidir bit a bit con `timestamptz` de PostgreSQL.
  - La cadena de hashes usa el mismo encuadre binario con prefijo de longitud (`uint64` big-endian) que `ADR-0001`, con etiquetas de dominio exclusivas `"lexdag-audit-v1"` (cuerpo del registro) y `"lexdag-audit-sig-v1"` (firma Ed25519 sobre `entry_hash`).
  - `version` se persiste en cada fila (`1` en v1) para garantizar verificación histórica permanente ante versiones `v*`.
- **Política de integración en `go test`:** las pruebas unitarias y de `cmd/guardrails` corren siempre sin BD externa (`go test -race ./...`). Las pruebas de integración contra PostgreSQL se omiten con `t.Skip` únicamente cuando no existe `LEXDAG_TEST_APP_DSN` ni `LEXDAG_TEST_MIGRATOR_DSN` en modo local, pero **fallan explícitamente** (nunca `t.Skip` silencioso) cuando `LEXDAG_REQUIRE_DB_TESTS=1` (activado en CI y en `just test-integration`).
- **Aislamiento de herramientas:** `sqlc`, `goose` y `dlv` se gestionan únicamente en `tools.mod`; el código de producción solo añade las dependencias de ejecución necesarias (`github.com/jackc/pgx/v5`, `github.com/google/uuid`) en `go.mod`.

## 5. Contrato de API / Interfaces

### 5.1 Dominio puro (`internal/domain/dag/audit.go`, protegido por `depguard`)

```go
package dag

const AuditVersionV1 uint16 = 1

type AuditPayload struct {
	Version      uint16
	ID           string // UUID canónico
	OrgID        string // UUID canónico
	Seq          int64  // >= 1
	ActorType    string // "user" | "pat_personal" | "pat_agent" | "system"
	ActorID      string // UUID opaco o "" si ActorType == "system"
	TokenID      string // UUID de PAT o "" si no aplica
	Action       string
	ResourceType string
	ResourceID   string
	MetadataJSON []byte    // objeto JSON (se canonicaliza)
	CreatedAt    time.Time // UTC truncado a microsegundos
	PrevHash     string    // "" para seq == 1; 64 hex minúsculas para seq > 1
}

type SignedAuditEntry struct {
	Payload      AuditPayload
	EntryHash    string
	ServerKeyID  string
	SignatureHex string
}

func CanonicalizeAuditMetadata(raw []byte) ([]byte, error)
func HashAuditEntryV1(payload AuditPayload) (string, error)
func HashAuditEntry(payload AuditPayload) (string, error)
func SignAuditEntry(payload AuditPayload, priv ed25519.PrivateKey) (SignedAuditEntry, error)
func VerifyAuditEntry(entry SignedAuditEntry, key KeyRecord, opts VerifyOptions) error
func VerifyAuditChain(entries []SignedAuditEntry, keysByID map[string]KeyRecord) error
```

### 5.2 Capa de persistencia (`internal/storage/postgres`)

```go
package postgres

var (
	ErrNotFound     = errors.New("recurso no encontrado")       // código estable: RESOURCE_NOT_FOUND (HTTP 404)
	ErrUnsafeDBRole = errors.New("rol de base de datos inseguro") // fail-closed si SUPERUSER o BYPASSRLS
	ErrInvalidOrgID = errors.New("organization_id inválido")
)

type PoolConfig struct {
	DSN             string
	MaxConns        int32         // por defecto 10
	MinConns        int32         // 0 por defecto (Neon scale-to-zero)
	MaxConnIdleTime time.Duration // obligatorio > 0 y < 5m (por defecto 4m)
	MaxConnLifetime time.Duration // por defecto 30m
	SimpleProtocol  bool          // true en Neon PgBouncer -> pgx.QueryExecModeSimpleProtocol
}

type AuditInput struct {
	ActorType    string
	ActorID      *uuid.UUID
	TokenID      *uuid.UUID
	Action       string
	ResourceType string
	ResourceID   string
	Metadata     map[string]any // sin PII ni secretos
}

type PreTenantStore struct { /* solo operaciones pre-tenant y server_keys */ }

func NewPool(ctx context.Context, cfg PoolConfig) (*pgxpool.Pool, error)
func VerifyRoleSafety(ctx context.Context, pool *pgxpool.Pool) error
func WithTenantTx(ctx context.Context, pool *pgxpool.Pool, orgID uuid.UUID, fn func(ctx context.Context, q *db.Queries) error) error
func NewPreTenantStore(pool *pgxpool.Pool) *PreTenantStore

func AuditLockKey(orgID uuid.UUID) int64
func AppendAuditLog(ctx context.Context, q *db.Queries, orgID uuid.UUID, signer ed25519.PrivateKey, now time.Time, in AuditInput) (dag.SignedAuditEntry, error)
func VerifyOrgAuditChain(ctx context.Context, pool *pgxpool.Pool, orgID uuid.UUID) error
func MapError(err error) error // pgx.ErrNoRows -> ErrNotFound (RESOURCE_NOT_FOUND)
```

### 5.3 Subcomando de compuertas (`cmd/guardrails`)

```text
guardrails check-spec [--dir docs/specs]
guardrails check-guardrails [--root .]
```

Códigos de error estables usados por esta spec (`docs/ARQUITECTURA.md` §7): `RESOURCE_NOT_FOUND` (mapeo anti-IDOR de `pgx.ErrNoRows`), `INVALID_SIGNATURE` (fallo de verificación de firma/cadena en `audit_logs`). No requiere añadir nuevos códigos HTTP al catálogo de §7.

## 6. Modelo de datos

Migraciones secuenciales `goose` en `internal/storage/postgres/migrations/` (con `-- +goose Up` / `-- +goose Down` reversibles y `-- +goose StatementBegin`/`End` en funciones/triggers):

- `0001_core_identity_and_tenants.sql`: crea `organizations`, `users`, `memberships`, `sessions`, `personal_access_tokens` e `invitations`.
- `0002_audit_logs_and_server_keys.sql`: crea `server_keys`, `audit_logs` y el trigger inmutable `prevent_audit_logs_mutation()`.
- `0003_rls_and_app_grants.sql`: habilita `ENABLE` + `FORCE ROW LEVEL SECURITY` y políticas en `invitations` y `audit_logs`, más `GRANT` mínimos y `REVOKE UPDATE, DELETE, TRUNCATE ON audit_logs` para `lexdag_app`.

### 6.1 Matriz de tablas y política RLS

| Tabla | Clasificación RLS | Clave / Restricciones clave | Índices principales |
| --- | --- | --- | --- |
| `organizations` | Fuera de RLS (raíz pre-tenant) | `id uuid PK`, `slug text UNIQUE CHECK (~ '^[a-z0-9][a-z0-9_-]{0,63}$')`, `name text` | PK `id`, UNIQUE `slug` |
| `users` | Fuera de RLS (lookup login/identidad) | `id uuid PK`, `email text UNIQUE` (minúsculas/trim, `NULL` solo si `pseudonymized_at IS NOT NULL`), `display_name`, `password_hash`, `is_active`, `pseudonymized_at` | PK `id`, UNIQUE `email` |
| `memberships` | Fuera de RLS (excepción `ADR-0004` pre-tenant) | `PK (organization_id, user_id)`, `role CHECK IN ('owner','approver','editor','viewer')` | PK `(organization_id, user_id)`, `idx_memberships_user_id (user_id)` |
| `sessions` | Fuera de RLS (lookup por cookie hash) | `id uuid PK`, `user_id FK`, `token_hash bytea UNIQUE (32B)`, `expires_at`, `revoked_at`, `last_seen_at` | UNIQUE `token_hash`, `idx_sessions_user_id (user_id)`, parcial `(expires_at) WHERE revoked_at IS NULL` |
| `personal_access_tokens` | Fuera de RLS (lookup por token hash, 1 org) | `id uuid PK`, `organization_id FK`, `user_id FK`, `name`, `kind IN ('personal','agent')`, `token_prefix`, `token_hash bytea UNIQUE (32B)`, `scopes text[]`, `CHECK (kind <> 'agent' OR NOT (scopes && ARRAY['pr:review','pr:merge','admin']))`, `expires_at`, `revoked_at`, `last_used_at` | UNIQUE `token_hash`, `idx_pats_org_user (organization_id, user_id)` |
| `server_keys` | Fuera de RLS (excepción global `ADR-0004`) | `key_id text PK (64 hex)`, `public_key bytea UNIQUE (32B)`, `label`, `created_at`, `revoked_at` | PK `key_id`, UNIQUE `public_key` |
| `invitations` | **`ENABLE` + `FORCE ROW LEVEL SECURITY`** | `id uuid PK`, `organization_id FK`, `email` (minúsculas/trim), `role`, `token_hash bytea UNIQUE (32B)`, `invited_by FK`, `expires_at > created_at`, `accepted_at`/`accepted_by`, `revoked_at`, `CHECK NOT (accepted_at IS NOT NULL AND revoked_at IS NOT NULL)` | `idx_invitations_org_id (organization_id)`, UNIQUE parcial `(organization_id, email) WHERE accepted_at IS NULL AND revoked_at IS NULL`, UNIQUE `token_hash` |
| `audit_logs` | **`ENABLE` + `FORCE ROW LEVEL SECURITY`** + `REVOKE UPDATE, DELETE, TRUNCATE` + trigger inmutable | `id uuid PK`, `organization_id FK`, `seq bigint >= 1`, `version smallint >= 1`, `actor_type`, `actor_id`, `token_id`, `action`, `resource_type`, `resource_id`, `metadata jsonb` (objeto), `created_at timestamptz`, `prev_hash`, `entry_hash (64 hex)`, `server_key_id FK server_keys`, `signature_hex (128 hex)`, `UNIQUE (organization_id, seq)`, `UNIQUE (organization_id, entry_hash)` | UNIQUE `(organization_id, seq)`, `idx_audit_logs_org_created (organization_id, created_at DESC)` |

Políticas RLS (evaluadas una sola vez por consulta vía subconsulta escalar y cerradas por defecto ante ausencia de contexto):

- `invitations`: `FOR ALL` con `USING` y `WITH CHECK` igual a `organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid)`.
- `audit_logs`: `FOR SELECT` (`USING`) y `FOR INSERT` (`WITH CHECK`) con la misma expresión; **sin** políticas `UPDATE` ni `DELETE`.

## 7. Interfaz

No aplica a interfaz gráfica web — solo recetas portables en `justfile` y salida diagnóstica en español del subcomando `cmd/guardrails check-guardrails` (código `0` si pasa; lista de violaciones archivo/regla/detalle y código `1` si falla).

## 8. Seguridad y privacidad

- **Defensa en profundidad multi-tenant (`ADR-0004`):** doble barrera de filtrado (`WHERE organization_id = $1` en queries `sqlc` + `FORCE ROW LEVEL SECURITY` en PostgreSQL) bajo el rol mínimo `lexdag_app` sin `BYPASSRLS`, verificado en arranque y tests por `VerifyRoleSafety`.
- **Anti-IDOR uniforme:** `MapError` traduce `pgx.ErrNoRows` (sea inexistencia o bloqueo RLS) a `ErrNotFound` (`RESOURCE_NOT_FOUND` / HTTP `404`), sin filtrar existencia de recursos de otra organización.
- **Secretos nunca en texto plano en BD:** `sessions.token_hash`, `personal_access_tokens.token_hash` e `invitations.token_hash` almacenan únicamente SHA-256 (32 bytes); `LEXDAG_SIGNING_KEY` nunca se persiste en PostgreSQL (`server_keys` guarda solo la clave pública de 32 bytes y su `key_id`).
- **Techo duro de agentes en BD (`ADR-0003`):** restricción `CHECK` en `personal_access_tokens` que impide persistir scopes `pr:review`, `pr:merge` o `admin` cuando `kind = 'agent'`, complementando la validación de aplicación en `SPEC-07`.
- **Inmutabilidad verificable de `audit_logs`:** triple barrera (`REVOKE UPDATE, DELETE, TRUNCATE` al rol `lexdag_app` + ausencia de políticas RLS de modificación + trigger `BEFORE UPDATE OR DELETE`) combinada con encadenamiento `prev_hash` y firma Ed25519 con `server_key_id`.
- **Privacidad (Ley 1581 / `SECURITY.md` §2):** `users` admite pseudonimización (`pseudonymized_at`, borrado de `email` y `password_hash`, `is_active = false`) manteniendo el UUID opaco `users.id`; `audit_logs.actor_id` usa únicamente UUID opaco y `metadata` prohíbe PII o secretos.
- **Credenciales locales:** `docker-compose.yml` usa contraseñas claramente marcadas como desarrollo local y nunca reutilizadas en producción; los archivos `.env` permanecen fuera de Git vía `.gitignore`.

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria + Integración (Postgres) | `RF-1: PoolConfig valida MaxConnIdleTime y SimpleProtocol, VerifyRoleSafety rechaza superusuario o BYPASSRLS y acepta lexdag_app` |
| RF-2 | Integración (Postgres) | `RF-2: Migraciones goose up/down/up crean las 8 tablas nucleo, soportan memberships multi-org, pseudonimizacion users y bloquean scopes prohibidos en PAT kind=agent` |
| RF-3 | Integración (Postgres) | `RF-3: FORCE RLS falla cerrado sin app.org_id, aisla invitations y audit_logs entre tenants devolviendo ErrNotFound (404) y no contamina el pool con SimpleProtocol` |
| RF-4 | Unitaria + Integración (Postgres) | `RF-4: audit_logs rechaza UPDATE/DELETE por REVOKE y trigger, serializa escrituras concurrentes por org con pg_advisory_xact_lock y verifica firmas Ed25519 tras rotacion de server_keys` |
| RF-5 | Herramientas / CI | `RF-5: sqlc generate es idempotente con pgx/v5 y sqlc vet pasa en verde rechazando SET LOCAL, SELECT * y mutaciones en audit_logs` |
| RF-6 | Unitaria (CLI/Guardrails) | `RF-6: check-guardrails detecta SET LOCAL app.org_id, tablas con organization_id sin FORCE RLS, mutaciones audit_logs, comandos HITL prohibidos y dependencias prohibidas en web` |
| RF-7 | Property (`rapid`) | `RF-7: Propiedades rapid de CanonicalizeAuditMetadata, HashAuditEntryV1, SignAuditEntry y VerifyAuditChain ante permutaciones JSON y manipulaciones` |

## 10. Fuera de alcance y decisiones diferidas

- Implementación de login `Argon2id`, middleware de sesiones/PATs, CSRF y endpoints HTTP → `SPEC-07`.
- Tablas de repositorios contractuales, ramas, confirmaciones, documentos y `user_keys` (y cierre de `P-2`) → `SPEC-08`.
- Tablas `evidence_items`, `pull_requests`, `pr_reviews`, `pr_checks`, `outbox_jobs` y `embeddings` → `SPEC-09`, `SPEC-10`, `SPEC-13` y `SPEC-14` respectivamente.
- Autenticación externa (GitHub OAuth / SSO) y recuperación de contraseñas por correo electrónico (SMTP/Resend) → diferidas fuera de v1.
- Promoción de `ADR-0003` y `ADR-0004` de `proposed` a `accepted` → diferida al cierre del hito `v0.2` (`SPEC-12`, según `planning/pbp-development.md` §2).

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-20 | Creación en estado `En revisión` | Inicio del hito `v0.2` (`SPEC-06` en `planning/pbp-development.md` §2) |
| 2026-12-20 | Aprobación humana del cierre de `P-1` (`memberships`, `sessions` por usuario, PATs 1-org con `CHECK` anti-`agent`, `invitations` 100 % `FORCE RLS`, pseudonimización `users` y recuperación manual/seed en v1), roles `lexdag_migrator`/`lexdag_app` y mapeo `uuid` → `github.com/google/uuid.UUID`; cambio de estado a `Aprobada` | Aprobación del líder humano |
| 2026-12-20 | Implementación completa de `ENG-060..063`: `docker-compose.yml` (`pgvector/pgvector:pg17`), `docker/postgres/init/01-roles.sql`, `.env.example`, `sqlc v1.31.1`/`goose v3.30.2`/`dlv v1.28.0` en `tools.mod`, migraciones `goose` (`0001..0003`, 8 tablas núcleo, `FORCE RLS`, `audit_logs` inmutable con 3 triggers incl. `FOR EACH STATEMENT`), `sqlc.yaml` v2 (`uuid` → `github.com/google/uuid.UUID`), `internal/domain/dag/audit.go` + `rapid`, `internal/storage/postgres` (pool Neon-ready, `VerifyRoleSafety`, `WithTenantTx`, `PreTenantStore`, `AppendAuditLog`, `VerifyOrgAuditChain`, `MapError`), `cmd/guardrails check-guardrails`, skill `.agents/skills/lexdag-guardrails/SKILL.md` y CI Postgres 17. Hallazgos empíricos cerrados: `sqlc.arg(metadata)::text::jsonb` en `InsertAuditLog` (bajo `SimpleProtocol`, `pgx/v5` codifica `[]byte` como `bytea`) y regla `select-star-prohibido` en `check-guardrails` (ya que `sqlc v1.31.1` expande `*` antes de evaluar CEL en `sqlc vet`). Verificado con `RF-1..RF-7` en verde (`-race`, Postgres 17 real). Cierre de `P-1` → `D-16` en `.agents/CONTEXT.md` | Cierre de implementación (`Implementada`) |
