# SPEC-07 — Autenticación (Sesiones Opacas), PATs, RBAC, CSRF y Huma v2

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 7 — Hito `v0.2` (Identidad, Autorización HITL y API HTTP Base) |
| Tareas | ENG-070, ENG-071, ENG-072, ENG-073 |
| Referencias | `.agents/CONTEXT.md` §2.2, §2.4, §3, §4, §6, §9 (`D-02`, `D-04`, `D-05`, `D-11`, `D-16`), §11 · `GLOSSARY.md` · `SECURITY.md` · `docs/ARQUITECTURA.md` §2, §3, §4, §6, §7 · `ADR-0003` · `ADR-0004` · `SPEC-06` |
| Aprobada por / fecha | Sebastián Tunjuelo / 2026-12-23 |

## 1. Contexto y objetivo

Una vez establecida la capa de persistencia multi-tenant con PostgreSQL 17, `FORCE ROW LEVEL SECURITY`, `sqlc` y `audit_logs` firmado Ed25519 en [`SPEC-06`](./SPEC-06-postgres-migraciones-rls-y-sqlc.md), esta especificación construye la capa de identidad, autorización y servidor HTTP base de `lexdagd` (`cmd/lexdagd`).

El objetivo es materializar de forma verificable [`ADR-0003`](../adr/0003-auth-hitl-y-modelo-de-tokens.md) y [`D-16`](../../.agents/CONTEXT.md): inicio de sesión local con `Argon2id` acotado por semáforo (seguro dentro de 512 MB RAM en Render Free), sesiones humanas opacas en base de datos (sin JWT), Personal Access Tokens tipados (`personal` | `agent`) acotados a una única organización, motor puro de autorización `rol_vivo ∩ scopes` con techo duro para `kind=agent` y barrera HITL (`RequireHumanSession`) en `internal/domain/governance`, flujo completo de invitaciones bajo `FORCE RLS`, protección CSRF compatible con proxy, *rate limiting* proxy-aware y API HTTP endurecida sobre `chi/v5` + `Huma v2` (RFC 9457, `/openapi.json` y `/docs`).

## 2. Alcance

- **Incluye:**
  - Paquete de dominio 100 % puro `internal/domain/governance` (protegido por `depguard` en `.golangci.yml` v2): tipos de rol (`owner`, `approver`, `editor`, `viewer`), scopes (`repo:read`, `repo:write`, `pr:draft`, `pr:review`, `pr:merge`, `evidence:write`, `admin`), métodos de autenticación (`session`, `pat_personal`, `pat_agent`), matriz canónica rol → scopes, cálculo `rol_vivo ∩ scopes`, techo duro de agentes y validación `RequireHumanSession`, con tests unitarios y propiedades `pgregory.net/rapid`.
  - Paquete `internal/auth`:
    - `PasswordHasher` con `Argon2id` (`golang.org/x/crypto/argon2`) en formato PHC estándar, semáforo de concurrencia con timeout acotado y verificación constante/anti-enumeración.
    - Generación y hashing SHA-256 (32 bytes) de tokens opacos de sesión, PATs tipados (`lxd_pat_` / `lxd_agt_`) y tokens de invitación.
    - Servicio `auth.Service` sobre `postgres.PreTenantStore`, `postgres.WithTenantTx` y `postgres.AppendAuditLog`: login, logout, resolución de sesión/PAT con *throttling* de `last_seen_at`/`last_used_at`, creación/listado/revocación de PATs con auditoría Ed25519 y ciclo completo de invitaciones (`create`, `list`, `revoke`, `accept` para usuario nuevo o existente).
  - Consultas `sqlc` adicionales en `internal/storage/postgres/queries/pre_tenant.sql` (sin nuevas migraciones de esquema: reutiliza las 8 tablas núcleo de `SPEC-06`), regeneración `just sqlc-gen` y validación `just sqlc-vet`.
  - Paquete `internal/httpapi` sobre `chi/v5` + `Huma v2` (`humachi`): modelo RFC 9457 (`ProblemDetails` con campo estable `code`), contrato OpenAPI 3.1 en `/openapi.json`, documentación `/docs`, `GET /healthz` sin consulta a PostgreSQL, middlewares componibles (`SecurityHeaders`, `MaxBodyBytes`, `RateLimitByIP`, `RateLimitByPrincipal`, `RequireCSRF`, `RequireAuth`, `RequireOrgScope`) y endpoints REST de auth, PATs e invitaciones.
  - Binario `cmd/lexdagd`: lectura y validación *fail-fast* de variables de entorno, verificación `postgres.VerifyRoleSafety`, carga y validación/registro de `LEXDAG_SIGNING_KEY` en `server_keys`, hardening `http.Server` (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`, `MaxHeaderBytes`) y apagado ordenado en `SIGINT`/`SIGTERM`.
  - Actualización de `.env.example` con las variables de desarrollo de `lexdagd` y actualización del catálogo de códigos de error en `docs/ARQUITECTURA.md` §7 (tras aprobación humana de esta spec).
- **No incluye (y dónde se cubre):**
  - Endpoints de repositorios contractuales, ramas, confirmaciones firmadas, `GET .../tree`, `POST /parse`, `POST /format` y cierre de `P-2` → `SPEC-08`.
  - Almacenamiento S3/MinIO de evidencias y comando `just seed` con cuentas demo `editor`/`approver` → `SPEC-09`.
  - Pull Requests, conflictos `sync`, 4 Merge Gates CAS y endpoints concretos `approve`/`merge` → `SPEC-10`.
  - CLI remota (`lexdag auth` y almacenamiento de PAT en keychain del SO) → `SPEC-11`.
  - UI web mínima de gobernanza (`web/`, proxy Vite local y promoción de `ADR-0003`/`ADR-0004` a `accepted`) → `SPEC-12`.
  - Outbox, RAG híbrido y servidor MCP (`/mcp`) → `SPEC-13..SPEC-16`.
  - OpenTelemetry (`grafana/otel-lgtm`) y despliegue Render/Neon/R2 → `SPEC-17`.
  - JWT, comandos CLI `approve`/`merge`, OAuth externo o recuperación de contraseña por SMTP → fuera de v1 (`.agents/CONTEXT.md` §2.4 y `D-16`).

## 3. Requisitos funcionales

**RF-1 — Dominio puro RBAC, `rol_vivo ∩ scopes`, techo duro `kind=agent` y barrera HITL (`internal/domain/governance`).**

- **Dado** un rol vivo dentro de `{owner, approver, editor, viewer}`, un método de autenticación (`session`, `pat_personal`, `pat_agent`), un conjunto de scopes de token (cuando es PAT) y una petición de acceso con `RequiredScope` y bandera `RequireHumanSession`
  **Cuando** se invocan `governance.ValidatePATScopes`, `governance.EffectiveScopes` y `governance.Authorize`
  **Entonces**:
  1. `internal/domain/governance` no importa ningún paquete de infraestructura (`depguard` en verde).
  2. Para `session`, los scopes efectivos coinciden exactamente con la matriz canónica del rol vivo (`viewer` ⊂ `editor` ⊂ `approver` ⊂ `owner`); para `pat_personal` y `pat_agent`, los scopes efectivos son `RoleScopes(rol_vivo) ∩ token_scopes`.
  3. Para `kind=agent` (`pat_agent`), cualquier solicitud de emisión o evaluación que incluya o requiera `pr:review`, `pr:merge` o `admin` (o que invoque una acción con `RequireHumanSession = true`) falla siempre con error tipado de código `AGENT_ACTION_FORBIDDEN`.
  4. Para `pat_personal`, una acción con `RequireHumanSession = true` falla siempre con código `HUMAN_SESSION_REQUIRED`, incluso si el rol vivo o el PAT contienen el scope nominal.
  5. Si el actor autenticado es válido y no viola techo de agente ni HITL pero carece de `RequiredScope` en sus scopes efectivos, `Authorize` devuelve error de código `FORBIDDEN`.

**RF-2 — Hashing `Argon2id` con semáforo de concurrencia, tokens opacos y PATs tipados (`internal/auth`).**

- **Dado** un `PasswordHasher` configurado con parámetros `Argon2id` (`m = 32768 KiB`, `t = 2`, `p = 1`, `salt = 16 B`, `key = 32 B`) y semáforo de concurrencia acotado (`MaxConcurrent`, por defecto `2`)
  **Cuando** se hashean/verifican contraseñas (incluyendo carga concurrente superior a `MaxConcurrent`) y se generan tokens opacos de sesión, PATs e invitaciones
  **Entonces**:
  1. `Hash` produce una cadena PHC válida (`$argon2id$v=19$m=32768,t=2,p=1$<salt>$<hash>`) con sal criptográficamente aleatoria de 16 bytes; `Verify` valida contraseñas correctas en tiempo constante (`subtle.ConstantTimeCompare`) y rechaza contraseñas incorrectas o formatos PHC corruptos.
  2. El número de ejecuciones simultáneas de `argon2.IDKey` nunca excede `MaxConcurrent`; si una llamada espera más allá de `ctx.Done()` o del timeout del semáforo, devuelve `auth.ErrHasherBusy` (mapeado a HTTP `503 SERVICE_UNAVAILABLE`).
  3. Los tokens de sesión e invitación usan 32 bytes de `crypto/rand` en `base64.RawURLEncoding` y se persisten únicamente como SHA-256 de 32 bytes; los PATs usan prefijo distinguible `lxd_pat_` (`personal`) o `lxd_agt_` (`agent`) seguido de 32 bytes aleatorios en `base64.RawURLEncoding`, almacenando `token_prefix` de 12 caracteres y `token_hash` SHA-256 de 32 bytes.

**RF-3 — Sesiones humanas opacas (`login`, `logout`, `me`) y membresía multi-organización (`D-16`).**

- **Dado** usuarios activos, inactivos y pseudonimizados en PostgreSQL con `0..N` filas en `memberships` y un servidor `httpapi` montado sobre `chi/v5` + `Huma v2`
  **Cuando** un cliente invoca `POST /api/v1/auth/login`, `GET /api/v1/auth/me` y `POST /api/v1/auth/logout`
  **Entonces**:
  1. `POST /api/v1/auth/login` normaliza el correo (`lower(trim)`), verifica contraseña con `Argon2id` **fuera** de transacciones BD, inserta una fila en `sessions` con `token_hash` SHA-256 y `expires_at = now + SessionTTL`, responde `200 OK` fijando la cookie `lexdag_session` (`HttpOnly`, `SameSite=Lax`, `Path=/`, `Secure` según configuración) y devuelve perfil + lista de `memberships` (con `organization_id`, `org_slug`, `org_name`, `role`).
  2. Si el correo no existe, la contraseña no coincide, `is_active = false` o `pseudonymized_at IS NOT NULL`, `login` ejecuta una verificación `Argon2id` ficticia (anti-enumeración por tiempo) y responde `401 UNAUTHORIZED` con mensaje genérico en español sin filtrar la causa.
  3. `GET /api/v1/auth/me` acepta sesión opaca o PAT en `Authorization: Bearer`: devuelve `user_id`, `display_name`, `auth_method` y las `memberships` aplicables (acotadas a la `organization_id` del PAT cuando se usa Bearer). Rechaza sesiones/PATs inexistentes, expirados o revocados con `401 UNAUTHORIZED`, y actualiza `last_seen_at`/`last_used_at` solo si han transcurrido al menos `5m` desde el último registro.
  4. `POST /api/v1/auth/logout` (protegido por CSRF) marca `revoked_at = now` en `sessions`, expira la cookie `lexdag_session` (`MaxAge=-1`) y responde `204 No Content`; cualquier uso posterior de la misma cookie devuelve `401 UNAUTHORIZED` de forma inmediata.

**RF-4 — Ciclo de vida de PATs (`personal` | `agent`), techo duro con auditoría Ed25519 y no-escalación.**

- **Dado** un usuario miembro de `orgA` con rol vivo en `memberships`, otro usuario miembro de `orgB` y claves activas del servidor en `server_keys`
  **Cuando** se invocan `POST /api/v1/orgs/{orgId}/pats`, `GET /api/v1/orgs/{orgId}/pats` y `DELETE /api/v1/orgs/{orgId}/pats/{patId}` y se usan los PATs emitidos en rutas de `orgA` y `orgB`
  **Entonces**:
  1. `POST .../pats` exige sesión humana opaca (`RequireHumanSession = true`): un `pat_agent` recibe `403 AGENT_ACTION_FORBIDDEN` (+ entrada en `audit_logs` de `orgA`), un `pat_personal` recibe `403 HUMAN_SESSION_REQUIRED`, y un usuario ajeno a `orgA` recibe `404 RESOURCE_NOT_FOUND` (anti-IDOR).
  2. Si se solicita un PAT `kind=agent` con cualquiera de `pr:review`, `pr:merge` o `admin`, el servidor lo rechaza con `403 AGENT_ACTION_FORBIDDEN` y registra el intento en `audit_logs` (sin crear el token). Si se solicita un scope fuera de `RoleScopes(rol_vivo)` (p. ej. un `editor` pidiendo `admin`), devuelve `403 FORBIDDEN`.
  3. Un `POST .../pats` válido crea el PAT y registra `pat.created` en `audit_logs` dentro de la misma transacción `WithTenantTx`, devolviendo `201 Created` con el token en texto plano **una sola vez**; `GET .../pats` nunca expone `token` ni `token_hash` y limita el listado a los tokens del usuario (o de toda la organización únicamente si `all=true` y el actor posee scope `admin`).
  4. Un PAT emitido para `orgA` refleja cambios inmediatos del rol vivo en `memberships` (degradar de `owner` a `viewer` quita de inmediato `admin`/`repo:write` sin rotar el token), devuelve `404 RESOURCE_NOT_FOUND` al intentar operar sobre `orgB`, y falla con `401 UNAUTHORIZED` tras `DELETE .../pats/{patId}` (que registra `pat.revoked` en `audit_logs`).
  5. Si un `pat_agent` de `orgA` invoca cualquier endpoint que exija `pr:review`, `pr:merge`, `admin` o `RequireHumanSession`, el middleware `RequireOrgScope` responde `403 AGENT_ACTION_FORBIDDEN` y registra `auth.agent_action_forbidden` firmado Ed25519 en `audit_logs` de `orgA`.

**RF-5 — Invitaciones bajo `FORCE ROW LEVEL SECURITY` y aceptación atómica (`D-16`).**

- **Dado** un `owner` de `orgA`, un `editor` de `orgA`, un `owner` de `orgB` y usuarios nuevos o ya existentes en `users`
  **Cuando** se invocan `POST /api/v1/orgs/{orgId}/invitations`, `GET /api/v1/orgs/{orgId}/invitations`, `DELETE /api/v1/orgs/{orgId}/invitations/{invitationId}` y `POST /api/v1/orgs/{orgId}/invitations/accept`
  **Entonces**:
  1. `POST`, `GET` y `DELETE` sobre invitaciones requieren scope `admin` (`owner`); un `editor` recibe `403 FORBIDDEN`, un `pat_agent` recibe `403 AGENT_ACTION_FORBIDDEN` (+ `audit_logs`) y un miembro exclusivo de `orgB` recibe `404 RESOURCE_NOT_FOUND`.
  2. `POST .../invitations` ejecuta dentro de `WithTenantTx(ctx, pool, orgID, ...)`, persiste solo `token_hash` SHA-256, registra `invitation.created` en `audit_logs` y devuelve `201 Created` con el `invitation_token` en texto plano **una sola vez**; duplicar una invitación pendiente para el mismo `(orgId, email)` devuelve `409 CONFLICT`.
  3. `POST .../invitations/accept` exige `{orgId}` en ruta y `token` en cuerpo, ejecuta bajo `WithTenantTx(ctx, pool, orgID, ...)` y soporta dos flujos atómicos:
     - **Usuario nuevo sin sesión:** hashea `password` con `Argon2id` fuera de la TX, rechaza con `409 CONFLICT` si el correo ya existe en `users`, y en TX crea el usuario, marca `accepted_at`/`accepted_by` atómicamente (`WHERE accepted_at IS NULL AND revoked_at IS NULL AND expires_at > now()`), crea la fila en `memberships` con el rol invitado y registra `invitation.accepted` en `audit_logs`.
     - **Usuario existente con sesión humana + CSRF:** verifica coincidencia exacta entre el correo del usuario autenticado y el correo invitado (`403 FORBIDDEN` si difiere), acepta atómicamente la invitación, inserta/actualiza `memberships(orgId, userId)` y registra `invitation.accepted` en `audit_logs`.
  4. Una invitación expirada, revocada, ya consumida o perteneciente a otra organización devuelve `404 RESOURCE_NOT_FOUND` (anti-IDOR), y dos aceptaciones concurrentes del mismo token solo permiten exactamente un ganador.

**RF-6 — Protección CSRF, *rate limiting* proxy-aware y endurecimiento HTTP.**

- **Dado** un servidor `httpapi` configurado con `AllowedOrigins`, `ProxySharedSecret`, límites de tasa y tamaño máximo de cuerpo (`MaxBodyBytes`)
  **Cuando** se envían peticiones con cookie `lexdag_session`, con `Authorization: Bearer`, con headers de proxy válidos/suplantados, ráfagas que exceden el límite y cuerpos sobredimensionados
  **Entonces**:
  1. Toda petición con método inseguro (`POST`, `PUT`, `PATCH`, `DELETE`) autenticada por cookie sin `Origin` en `AllowedOrigins` o sin header `X-LexDAG-CSRF: 1` es rechazada con `403 CSRF_VALIDATION_FAILED` en `application/problem+json`.
  2. Si `Authorization: Bearer` está presente, la autenticación usa exclusivamente PAT (sin fallback silencioso a cookie si el Bearer es inválido) y omite CSRF; en `POST /api/v1/auth/login`, si el cliente envía header `Origin`, este debe pertenecer a `AllowedOrigins` (`403 CSRF_VALIDATION_FAILED` en caso contrario).
  3. `ResolveClientIP` acepta `CF-Connecting-IP` **únicamente** cuando `X-LexDAG-Proxy-Secret` coincide en tiempo constante con `LEXDAG_PROXY_SHARED_SECRET`; sin ese secreto válido, un `CF-Connecting-IP` suplantado se ignora por completo y se usa el header confiable del balanceador (`X-Forwarded-For` si `LEXDAG_TRUST_PROXY_HEADERS=true`) o `RemoteAddr`.
  4. Superar la cuota de `RateLimitByIP` (endpoints públicos de auth/accept) o `RateLimitByPrincipal` (por `user_id` o `token_id`) responde `429 RATE_LIMIT_EXCEEDED` con header `Retry-After` en segundos y sin realizar consultas a PostgreSQL.
  5. Todas las respuestas incluyen `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer` (y `Cache-Control: no-store` en `/api/v1/*`), y cuerpos superiores a `MaxBodyBytes` son rechazados con `413` / `INVALID_REQUEST`.

**RF-7 — Servidor `cmd/lexdagd`, `chi/v5` + `Huma v2` (RFC 9457, `/openapi.json`, `/docs`, `/healthz`) y arranque *fail-fast*.**

- **Dado** el binario `cmd/lexdagd` y su función de arranque con configuración por entorno
  **Cuando** se valida la configuración inicial, se consultan `/healthz`, `/openapi.json` y `/docs`, y se recibe `SIGTERM`
  **Entonces**:
  1. Al arrancar, `lexdagd` valida variables obligatorias (`LEXDAG_APP_DSN`, `LEXDAG_SIGNING_KEY`, `LEXDAG_ALLOWED_ORIGINS`), ejecuta `postgres.VerifyRoleSafety` (fallando cerrado si detecta `SUPERUSER` o `BYPASSRLS`), parsea `LEXDAG_SIGNING_KEY` (semilla Ed25519 de 64 hex o PEM PKCS#8), registra su clave pública en `server_keys` si es nueva y falla cerrado si `key_id` está revocado o no coincide con la clave pública almacenada.
  2. Todas las respuestas de error de Huma v2 y middlewares usan `Content-Type: application/problem+json` con estructura RFC 9457 (`type`, `title`, `status`, `detail`, `code`, `errors`).
  3. `GET /healthz` responde `200 OK` (`{"status":"ok"}`) **sin ejecutar consultas a PostgreSQL** (protegiendo el reposo de Neon Free).
  4. `GET /openapi.json` devuelve un documento OpenAPI 3.1 válido con los endpoints de `SPEC-07` y esquemas de seguridad `sessionCookie` y `bearerAuth`; `GET /docs` sirve la documentación interactiva cuando `LEXDAG_ENABLE_DOCS=true`.
  5. `http.Server` configura `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout` y `MaxHeaderBytes`, y ante `SIGINT`/`SIGTERM` ejecuta apagado ordenado cerrando conexiones y `pgxpool.Pool`.

**RF-8 — Propiedades `rapid` de autorización e integración HTTP + PostgreSQL 17 real.**

- **Dado** generadores `pgregory.net/rapid` sobre roles, scopes, tipos de token y políticas de acceso, y una instancia real de PostgreSQL 17 con rol `lexdag_app`
  **Cuando** se ejecutan `go test -race ./...` y `just test-integration`
  **Entonces**:
  1. Las propiedades `rapid` en `internal/domain/governance` demuestran que: (a) ningún `pat_agent` obtiene jamás `pr:review`, `pr:merge`, `admin` ni pasa `RequireHumanSession`; (b) ningún PAT excede jamás `RoleScopes(rol_vivo)` ni sus propios `token_scopes`; (c) toda operación `RequireHumanSession` solo autoriza `session`.
  2. La suite de integración end-to-end contra PostgreSQL 17 (`LEXDAG_REQUIRE_DB_TESTS=1`) ejecuta flujos HTTP reales de login, cookie + CSRF, emisión/uso/revocación de PATs `personal`/`agent`, bloqueo y auditoría verificada (`VerifyOrgAuditChain`) de `AGENT_ACTION_FORBIDDEN`, aislamiento anti-IDOR `404` entre organizaciones y ciclo completo de invitaciones bajo `FORCE RLS`.

## 4. Reglas de negocio

- **Matriz canónica rol → scopes (`internal/domain/governance`):**
  - `viewer`: `repo:read`.
  - `editor`: `repo:read`, `repo:write`, `pr:draft`, `evidence:write`.
  - `approver`: `repo:read`, `repo:write`, `pr:draft`, `evidence:write`, `pr:review`, `pr:merge`.
  - `owner`: `repo:read`, `repo:write`, `pr:draft`, `evidence:write`, `pr:review`, `pr:merge`, `admin`.
- **Fórmula de autorización y precedencia de errores:**
  1. Verificar membresía en `{orgId}` (para `session`: `memberships(orgId, userId)`; para PAT: `pat.OrganizationID == orgId` y `memberships(orgId, pat.UserID)`). Si falta → `404 RESOURCE_NOT_FOUND` (anti-IDOR).
  2. Si `auth_method == pat_agent` y (`RequiredScope ∈ {pr:review, pr:merge, admin}` o `RequireHumanSession == true`) → `403 AGENT_ACTION_FORBIDDEN` + entrada firmada en `audit_logs`.
  3. Si `RequireHumanSession == true` y `auth_method != session` (es decir `pat_personal`) → `403 HUMAN_SESSION_REQUIRED`.
  4. Comprobar `RequiredScope ∈ EffectiveScopes(liveRole, auth_method, tokenScopes)` → si falta, `403 FORBIDDEN`.
- **Precedencia de credenciales HTTP:** si llega header `Authorization: Bearer <token>`, se autentica únicamente como PAT (sin fallback silencioso a cookie ante error y sin chequeo CSRF); si no llega `Authorization`, se autentica mediante cookie `lexdag_session` (aplicando CSRF en métodos inseguros). Si llega otro esquema de `Authorization` no soportado → `401 UNAUTHORIZED`.
- **Aislamiento de `Argon2id` respecto a PostgreSQL:** el cálculo de `Argon2id` (tanto en `login` como en `invitations/accept` para usuario nuevo) ocurre **siempre fuera** de transacciones `pgx`, evitando retener conexiones del pool o bloqueos durante el cómputo intensivo de CPU/memoria.
- **Respeto estricto al reposo de Neon Free:**
  - `GET /healthz` no toca la base de datos.
  - El *rate limiter* en memoria no lanza goroutines periódicas ni toca BD; aplica limpieza perezosa cuando el mapa supera su cota máxima (p. ej. 10,000 claves activas).
  - `last_seen_at` (`sessions`) y `last_used_at` (`personal_access_tokens`) se actualizan con ventana de *throttling* de `5m`.
- **Integración en CI vs. local:** las pruebas de integración de `internal/auth` e `internal/httpapi` contra PostgreSQL siguen la misma convención de `SPEC-06`: `t.Skip` solo en entorno local sin `LEXDAG_TEST_APP_DSN`, y fallo explícito cuando `LEXDAG_REQUIRE_DB_TESTS=1` (activado en CI y en `just test-integration`).

## 5. Contrato de API / Interfaces

### 5.1 Dominio puro (`internal/domain/governance`, protegido por `depguard`)

```go
package governance

type Role string

const (
	RoleOwner    Role = "owner"
	RoleApprover Role = "approver"
	RoleEditor   Role = "editor"
	RoleViewer   Role = "viewer"
)

type Scope string

const (
	ScopeRepoRead      Scope = "repo:read"
	ScopeRepoWrite     Scope = "repo:write"
	ScopePRDraft       Scope = "pr:draft"
	ScopePRReview      Scope = "pr:review"
	ScopePRMerge       Scope = "pr:merge"
	ScopeEvidenceWrite Scope = "evidence:write"
	ScopeAdmin         Scope = "admin"
)

type TokenKind string

const (
	TokenKindPersonal TokenKind = "personal"
	TokenKindAgent    TokenKind = "agent"
)

type AuthMethod string

const (
	AuthMethodSession     AuthMethod = "session"
	AuthMethodPATPersonal AuthMethod = "pat_personal"
	AuthMethodPATAgent    AuthMethod = "pat_agent"
)

type AccessRequest struct {
	LiveRole            Role
	Method              AuthMethod
	TokenScopes         []Scope
	RequiredScope       Scope
	RequireHumanSession bool
}

type DomainError struct {
	Code    string // "AGENT_ACTION_FORBIDDEN" | "HUMAN_SESSION_REQUIRED" | "FORBIDDEN" | "INVALID_REQUEST"
	Message string
}

func ParseRole(s string) (Role, error)
func ParseScope(s string) (Scope, error)
func ParseTokenKind(s string) (TokenKind, error)
func RoleScopes(role Role) []Scope
func IsAgentForbiddenScope(scope Scope) bool
func ValidatePATScopes(liveRole Role, kind TokenKind, requested []Scope) ([]Scope, error)
func EffectiveScopes(liveRole Role, method AuthMethod, tokenScopes []Scope) []Scope
func Authorize(req AccessRequest) error
```

### 5.2 Paquete `internal/auth`

```go
package auth

const (
	SessionCookieName = "lexdag_session"
	PATPrefixPersonal = "lxd_pat_"
	PATPrefixAgent    = "lxd_agt_"
)

type Argon2Config struct {
	MemoryKiB     uint32        // por defecto 32768 (32 MiB)
	Time          uint32        // por defecto 2
	Threads       uint8         // por defecto 1
	SaltLength    uint32        // por defecto 16
	KeyLength     uint32        // por defecto 32
	MaxConcurrent int           // por defecto 2 (pico <= 64 MiB en Render 512 MB)
	AcquireWait   time.Duration // por defecto 5s
}

type Principal struct {
	UserID       uuid.UUID
	Email        string
	DisplayName  string
	Method       governance.AuthMethod
	SessionID    *uuid.UUID
	TokenID      *uuid.UUID
	TokenPrefix  string
	TokenOrgID   *uuid.UUID
	TokenScopes  []governance.Scope
}

type OrgContext struct {
	Principal       Principal
	OrganizationID  uuid.UUID
	LiveRole        governance.Role
	EffectiveScopes []governance.Scope
}

type Service struct { /* pool, preTenant, hasher, signer, clock, sessionTTL, touchInterval */ }

func NewPasswordHasher(cfg Argon2Config) (*PasswordHasher, error)
func (h *PasswordHasher) Hash(ctx context.Context, password string) (string, error)
func (h *PasswordHasher) Verify(ctx context.Context, password, encodedHash string) (bool, error)

func NewService(pool *pgxpool.Pool, hasher *PasswordHasher, signer ed25519.PrivateKey, opts ServiceOptions) (*Service, error)
func (s *Service) Login(ctx context.Context, email, password string) (LoginResult, error)
func (s *Service) Logout(ctx context.Context, sessionID uuid.UUID) error
func (s *Service) AuthenticateSession(ctx context.Context, rawToken string) (Principal, error)
func (s *Service) AuthenticatePAT(ctx context.Context, rawToken string) (Principal, error)
func (s *Service) ListUserMemberships(ctx context.Context, userID uuid.UUID) ([]MembershipSummary, error)
func (s *Service) ResolveOrgAccess(ctx context.Context, p Principal, orgID uuid.UUID, required governance.Scope, requireHuman bool) (OrgContext, error)
func (s *Service) CreatePAT(ctx context.Context, orgCtx OrgContext, in CreatePATInput) (CreatedPAT, error)
func (s *Service) ListPATs(ctx context.Context, orgCtx OrgContext, includeAll bool) ([]PATSummary, error)
func (s *Service) RevokePAT(ctx context.Context, orgCtx OrgContext, patID uuid.UUID) error
func (s *Service) CreateInvitation(ctx context.Context, orgCtx OrgContext, in CreateInvitationInput) (CreatedInvitation, error)
func (s *Service) ListInvitations(ctx context.Context, orgCtx OrgContext) ([]InvitationSummary, error)
func (s *Service) RevokeInvitation(ctx context.Context, orgCtx OrgContext, invitationID uuid.UUID) error
func (s *Service) AcceptInvitation(ctx context.Context, orgID uuid.UUID, actor *Principal, in AcceptInvitationInput) (AcceptedInvitation, error)
```

### 5.3 Endpoints HTTP, RFC 9457 y middlewares (`internal/httpapi`)

Modelo RFC 9457 (`Content-Type: application/problem+json`) compartido por Huma v2 y middlewares `chi`:

```json
{
  "type": "about:blank",
  "title": "Forbidden",
  "status": 403,
  "detail": "Los tokens de agente no tienen permitido ejecutar acciones reservadas a humanos.",
  "code": "AGENT_ACTION_FORBIDDEN",
  "errors": []
}
```

| Método y ruta | Auth | Scope / HITL | Respuesta éxito | Errores principales (`code`) |
| --- | --- | --- | --- | --- |
| `GET /healthz` | Pública | — (sin BD) | `200 {"status":"ok"}` | — |
| `GET /openapi.json` | Pública | — | `200` OpenAPI 3.1 | — |
| `GET /docs` | Pública (si `LEXDAG_ENABLE_DOCS=true`) | — | `200` HTML docs | `404 RESOURCE_NOT_FOUND` (si deshabilitado) |
| `POST /api/v1/auth/login` | Pública (IP rate limit; valida `Origin` si presente) | — | `200` + `Set-Cookie: lexdag_session` | `401 UNAUTHORIZED`, `403 CSRF_VALIDATION_FAILED`, `422 VALIDATION_ERROR`, `429 RATE_LIMIT_EXCEEDED`, `503 SERVICE_UNAVAILABLE` |
| `POST /api/v1/auth/logout` | Cookie sesión + CSRF | Sesión humana | `204` + expira cookie | `401 UNAUTHORIZED`, `403 CSRF_VALIDATION_FAILED` |
| `GET /api/v1/auth/me` | Sesión o PAT | — | `200` perfil + `memberships` | `401 UNAUTHORIZED`, `429 RATE_LIMIT_EXCEEDED` |
| `POST /api/v1/orgs/{orgId}/pats` | Sesión + CSRF | Miembro + `RequireHumanSession` | `201` PAT + `token` (una vez) | `401`, `403 AGENT_ACTION_FORBIDDEN` / `HUMAN_SESSION_REQUIRED` / `FORBIDDEN` / `CSRF_VALIDATION_FAILED`, `404 RESOURCE_NOT_FOUND`, `422` |
| `GET /api/v1/orgs/{orgId}/pats` | Sesión o PAT | Miembro (`admin` si `?all=true`) | `200` lista PATs (sin secretos) | `401`, `403 FORBIDDEN` / `AGENT_ACTION_FORBIDDEN`, `404 RESOURCE_NOT_FOUND` |
| `DELETE /api/v1/orgs/{orgId}/pats/{patId}` | Sesión + CSRF o PAT (`personal`) | Propio o `admin` (rechaza `pat_agent`) | `204` | `401`, `403 AGENT_ACTION_FORBIDDEN` / `FORBIDDEN` / `CSRF_VALIDATION_FAILED`, `404 RESOURCE_NOT_FOUND` |
| `POST /api/v1/orgs/{orgId}/invitations` | Sesión + CSRF o PAT (`personal`) | `admin` | `201` invitación + `invitation_token` (una vez) | `401`, `403 AGENT_ACTION_FORBIDDEN` / `FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `409 CONFLICT`, `422` |
| `GET /api/v1/orgs/{orgId}/invitations` | Sesión o PAT (`personal`) | `admin` | `200` lista invitaciones | `401`, `403 AGENT_ACTION_FORBIDDEN` / `FORBIDDEN`, `404 RESOURCE_NOT_FOUND` |
| `DELETE /api/v1/orgs/{orgId}/invitations/{invitationId}` | Sesión + CSRF o PAT (`personal`) | `admin` | `204` | `401`, `403 AGENT_ACTION_FORBIDDEN` / `FORBIDDEN`, `404 RESOURCE_NOT_FOUND` |
| `POST /api/v1/orgs/{orgId}/invitations/accept` | Pública (usuario nuevo, IP rate limit) o Sesión + CSRF (usuario existente) | Token válido en `{orgId}` | `200` membresía aceptada | `403 FORBIDDEN` / `CSRF_VALIDATION_FAILED`, `404 RESOURCE_NOT_FOUND`, `409 CONFLICT`, `422 VALIDATION_ERROR`, `429 RATE_LIMIT_EXCEEDED`, `503 SERVICE_UNAVAILABLE` |

Middlewares exportados por `internal/httpapi` para reutilizar en `SPEC-08..SPEC-16`: `SecurityHeaders`, `MaxBodyBytes`, `ResolveClientIP`, `RateLimiter`, `RequireCSRF`, `RequireAuth`, `RequireOrgScope(scope, opts...)` (con `WithRequireHumanSession()`).

### 5.4 Variables de entorno de `cmd/lexdagd`

| Variable | Obligatoria | Por defecto | Descripción |
| --- | --- | --- | --- |
| `LEXDAG_LISTEN_ADDR` | No | `:8080` | Dirección TCP de escucha HTTP |
| `LEXDAG_APP_DSN` | **Sí** | — | DSN PostgreSQL del rol `lexdag_app` (sin `BYPASSRLS`) |
| `LEXDAG_DB_SIMPLE_PROTOCOL` | No | `false` | `true` en Neon Free PgBouncer (`QueryExecModeSimpleProtocol`) |
| `LEXDAG_SIGNING_KEY` | **Sí** | — | Clave privada Ed25519 del servidor (64 hex de semilla 32B o PEM PKCS#8) |
| `LEXDAG_ALLOWED_ORIGINS` | **Sí** | — | Lista separada por comas de orígenes permitidos para CSRF (p. ej. `http://localhost:5173`) |
| `LEXDAG_COOKIE_SECURE` | No | `true` | Atributo `Secure` en cookie `lexdag_session` (`false` solo en HTTP local) |
| `LEXDAG_SESSION_TTL` | No | `168h` | Vigencia de sesiones humanas opacas (`1h`..`720h`) |
| `LEXDAG_PROXY_SHARED_SECRET` | No | `""` | Secreto compartido en `X-LexDAG-Proxy-Secret` para confiar en `CF-Connecting-IP` |
| `LEXDAG_TRUST_PROXY_HEADERS` | No | `false` | Habilita lectura controlada de `X-Forwarded-For` (balanceador Render) |
| `LEXDAG_ARGON2_MAX_CONCURRENT` | No | `2` | Capacidad del semáforo `Argon2id` (`1`..`8`) |
| `LEXDAG_ENABLE_DOCS` | No | `true` | Expone `GET /docs` |

### 5.5 Códigos de error estables (adición propuesta a `docs/ARQUITECTURA.md` §7)

Además de los códigos existentes (`AGENT_ACTION_FORBIDDEN`, `RESOURCE_NOT_FOUND`, `CSRF_VALIDATION_FAILED`, `RATE_LIMIT_EXCEEDED`), esta spec introduce para la capa HTTP de `v0.2` (se incorporarán a `docs/ARQUITECTURA.md` §7 al aprobarse):

- `UNAUTHORIZED` (`401`): credenciales ausentes, inválidas, expiradas o revocadas.
- `FORBIDDEN` (`403`): principal autenticado sin rol o scope efectivo suficiente.
- `HUMAN_SESSION_REQUIRED` (`403`): operación HITL reservada a sesión humana opaca en interfaz web.
- `INVALID_REQUEST` (`400` / `413`): petición malformada o cuerpo que excede el límite permitido.
- `VALIDATION_ERROR` (`422`): error de validación de esquema o parámetros de entrada.
- `CONFLICT` (`409`): conflicto de unicidad o estado (p. ej. invitación pendiente duplicada o correo ya registrado).
- `SERVICE_UNAVAILABLE` (`503`): saturación temporal del semáforo `Argon2id` o dependencia no disponible.
- `INTERNAL_ERROR` (`500`): error interno no controlado (sin filtrar trazas ni detalles de BD).

## 6. Modelo de datos

No se requieren nuevas migraciones de tablas: `SPEC-07` opera íntegramente sobre las 8 tablas núcleo creadas en [`SPEC-06`](./SPEC-06-postgres-migraciones-rls-y-sqlc.md) (`organizations`, `users`, `memberships`, `sessions`, `personal_access_tokens`, `server_keys`, `invitations`, `audit_logs`) y sus políticas `FORCE ROW LEVEL SECURITY` existentes.

Se añaden 6 consultas parametrizadas (sin `SELECT *` ni `RETURNING *`) en `internal/storage/postgres/queries/pre_tenant.sql` (con wrappers en `PreTenantStore` y regeneración `just sqlc-gen`):

- `TouchSessionLastSeen`: actualiza `sessions.last_seen_at` donde `id = $1 AND revoked_at IS NULL`.
- `TouchPATLastUsed`: actualiza `personal_access_tokens.last_used_at` donde `id = $1 AND revoked_at IS NULL`.
- `ListPATsByOrgAndUser`: lista PATs de `(organization_id, user_id)` excluyendo `token_hash`.
- `ListPATsByOrg`: lista PATs de `organization_id` excluyendo `token_hash` (para rol `owner` / `admin`).
- `GetPATByOrgAndID`: consulta un PAT por `(organization_id, id)` excluyendo `token_hash`.
- `ListMembershipsByUserWithOrg`: `JOIN memberships` + `organizations` por `user_id` devolviendo `(organization_id, org_slug, org_name, role, created_at, updated_at)`.

Eventos firmados Ed25519 registrados en `audit_logs` dentro de `WithTenantTx` (sin PII en `metadata`): `pat.created`, `pat.revoked`, `invitation.created`, `invitation.revoked`, `invitation.accepted`, `auth.agent_action_forbidden`.

## 7. Interfaz

Sin interfaz gráfica React en esta etapa (se construye en `SPEC-12`). `lexdagd` expone:

- Documentación interactiva en `GET /docs` y especificación OpenAPI 3.1 en `GET /openapi.json` con los esquemas de seguridad `sessionCookie` (`apiKey` en cookie `lexdag_session`) y `bearerAuth` (`http` `bearer`), lista para ser consumida por `openapi-typescript` en `SPEC-12`.
- Mensajes de error RFC 9457 (`detail`) redactados 100 % en español, manteniendo `code` en `UPPER_SNAKE_CASE` e inglés técnico en nombres de campos JSON y rutas REST.

## 8. Seguridad y privacidad

- **HITL y techo duro en 3 capas (`ADR-0003`):** (1) dominio puro `internal/domain/governance`; (2) servicio `internal/auth` + middleware `RequireOrgScope` con registro obligatorio en `audit_logs` de `auth.agent_action_forbidden`; (3) restricción `CHECK` en PostgreSQL (`SPEC-06`).
- **Sesiones opacas sin JWT:** revocación inmediata en `sessions.revoked_at`, rol vivo consultado en `memberships` en cada petición org-scoped y cookie `HttpOnly` + `SameSite=Lax`.
- **Protección contra OOM y enumeración:** `Argon2id` limitado por semáforo (`MaxConcurrent=2` → ≤ 64 MiB pico en 512 MB RAM) y verificación ficticia cuando el usuario no existe o está inactivo/pseudonimizado.
- **Anti-IDOR y aislamiento RLS (`ADR-0004`):** toda ruta `/api/v1/orgs/{orgId}/...` verifica pertenencia/alcance del token antes de abrir `WithTenantTx(ctx, pool, orgID, ...)`, devolviendo siempre `404 RESOURCE_NOT_FOUND` para organizaciones ajenas o inexistentes.
- **Protección CSRF y proxy confiable:** `Origin` validado contra lista explícita + header `X-LexDAG-CSRF: 1` en escrituras con cookie; `CF-Connecting-IP` confiado solo tras validar `X-LexDAG-Proxy-Secret` en tiempo constante.
- **Cero secretos ni PII en logs o auditoría (`SECURITY.md` §2):** los logs estructurados (`log/slog`) y `audit_logs.metadata` nunca registran contraseñas, cookies, tokens PAT/invitación, `LEXDAG_SIGNING_KEY` ni correos electrónicos en texto plano (solo `user_id`/`token_id`/`invitation_id` como UUID opacos).

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria (`internal/domain/governance`) | `RF-1: Matriz rol-scopes, interseccion rol_vivo y scopes, techo duro kind=agent (AGENT_ACTION_FORBIDDEN) y barrera RequireHumanSession (HUMAN_SESSION_REQUIRED)` |
| RF-2 | Unitaria (`internal/auth`) | `RF-2: PasswordHasher Argon2id formato PHC, semaforo de concurrencia con timeout (503) y generacion/hash SHA-256 de sesiones y PATs lxd_pat/lxd_agt` |
| RF-3 | Integración HTTP + Postgres | `RF-3: Login anti-enumeracion con cookie HttpOnly/SameSite=Lax, /auth/me multi-org con throttling last_seen_at y logout con revocacion inmediata` |
| RF-4 | Integración HTTP + Postgres | `RF-4: Emision/listado/revocacion de PATs personal y agent, no-escalacion, reflejo de rol vivo, aislamiento cross-org 404 y auditoria Ed25519 de AGENT_ACTION_FORBIDDEN` |
| RF-5 | Integración HTTP + Postgres | `RF-5: Invitaciones bajo FORCE RLS (crear, listar, revocar, aceptar usuario nuevo y existente multi-org) y concurrencia de un solo uso` |
| RF-6 | Unitaria + Integración HTTP | `RF-6: CSRF (Origin + X-LexDAG-CSRF), precedencia Bearer sobre Cookie, ResolveClientIP con X-LexDAG-Proxy-Secret, rate limit 429 con Retry-After y headers/MaxBodyBytes` |
| RF-7 | Unitaria + Integración (`cmd/lexdagd`) | `RF-7: Arranque fail-fast de lexdagd (VerifyRoleSafety, LEXDAG_SIGNING_KEY en server_keys), /healthz sin BD, /openapi.json 3.1, /docs, RFC 9457 y shutdown SIGTERM` |
| RF-8 | Property (`rapid`) + Integración E2E | `RF-8: Propiedades rapid de Authorize/ValidatePATScopes y verificacion integral VerifyOrgAuditChain tras flujos auth/PAT/invitaciones en Postgres 17` |

## 10. Fuera de alcance y decisiones diferidas

- Endpoints de repositorios, ramas, commits firmados, `POST /parse`, `POST /format` y cierre de `P-2` → `SPEC-08`.
- `just seed` (organización demo, cuentas `editor`/`approver` y dataset CC BY 4.0) → `SPEC-09`.
- Endpoints `approve` y `merge` de Pull Requests (consumiendo `RequireOrgScope(..., WithRequireHumanSession())` definido aquí) → `SPEC-10`.
- `lexdag auth` en CLI y almacenamiento en keychain del SO → `SPEC-11`.
- UI web mínima de gobernanza y promoción de `ADR-0003`/`ADR-0004` a `accepted` → `SPEC-12`.
- OpenTelemetry completo y despliegue en Render/Neon/Cloudflare → `SPEC-17` y `SPEC-20`.

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-23 | Creación en estado `En revisión` | Tarea `SPEC-07` del taskboard (`v0.2` — Etapa 7) |
| 2026-12-23 | Aprobación humana de las concreciones propuestas (matriz rol→scopes, parámetros `Argon2id` + semáforo, cookie/PAT/CSRF, `GET /healthz` sin BD, 6 consultas `sqlc` adicionales y 8 códigos HTTP añadidos a `docs/ARQUITECTURA.md` §7); cambio de estado a `Aprobada` | Aprobación del líder humano |
| 2026-12-23 | Implementación completa de `ENG-070..073`: `internal/domain/governance` (`depguard` puro + propiedades `rapid`), `internal/auth` (`Argon2id` PHC + semáforo `MaxConcurrent=2`, tokens `lxd_pat_`/`lxd_agt_`, `auth.Service` con auditoría Ed25519), 6 consultas `sqlc` en `pre_tenant.sql` (sin nuevas migraciones), `internal/httpapi` (`chi/v5` + `Huma v2` RFC 9457, `/healthz` sin BD, `/openapi.json` 3.1, `/docs`, CSRF, `ResolveClientIP`, *rate limiter* perezoso sin timers y 10 endpoints `/api/v1/*`), `cmd/lexdagd` (*fail-fast* + `EnsureServerKey` + shutdown ordenado), actualización de `.env.example`, `justfile` y `.github/workflows/ci.yml`. Verificado con `RF-1..RF-8` en verde (`-race`, PostgreSQL 17 real en puerto `5433` por colisión con Postgres nativo Windows en `5432`), `golangci-lint` (0 issues) y `govulncheck` (0 vulnerabilidades) | Cierre de implementación (`Implementada`) |
