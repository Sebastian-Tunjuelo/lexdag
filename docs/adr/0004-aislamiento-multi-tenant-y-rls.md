---
status: proposed
date: 2026-12-19
---

# ADR-0004: Aislamiento multi-tenant con PostgreSQL RLS y excepciones acotadas

En una plataforma multi-organización, depender solo de recordar `WHERE organization_id = $1` en cada query expone a fugas entre tenants. Decidimos habilitar PostgreSQL Row-Level Security (RLS) como defensa en profundidad con un rol de aplicación separado del rol de migraciones (sin `BYPASSRLS`), documentando explícitamente las excepciones necesarias para el worker del Outbox y los lookups pre-tenant.

## Decisiones clave

- **Activación de contexto compatible con `pgx`/`sqlc` y fallo cerrado:** toda transacción multi-tenant ejecuta `SELECT set_config('app.org_id', $1, true)` (no `SET LOCAL app.org_id = $1`, que no admite parámetros bind en PostgreSQL). Todas las tablas multi-tenant activan `FORCE ROW LEVEL SECURITY` y sus políticas evalúan `organization_id = NULLIF(current_setting('app.org_id', true), '')::uuid`, fallando cerrado (0 filas) si falta contexto de transacción.
- **Separación de roles:** el rol de migraciones (`goose`) crea esquema y políticas RLS; el rol de aplicación no posee `BYPASSRLS` ni propiedad sobre las tablas.
- **Excepciones fuera de RLS:**
  - `outbox_jobs`: accedida por un rol mínimo de worker que reclama tareas con `FOR UPDATE SKIP LOCKED` entre organizaciones y fija `app.org_id` del job antes de tocar cualquier tabla multi-tenant.
  - `server_keys`: claves públicas globales del servidor (`key_id`, `public_key`, `revoked_at`) usadas para verificación criptográfica.
  - Lookups pre-tenant (`users` por email para login, `sessions` por hash de cookie, `memberships(org_id, user_id)` verificada contra `{orgId}` de la ruta, y `personal_access_tokens` por hash ligados a una única `organization_id`): operan con consultas acotadas para resolver identidad y membresía antes de establecer el contexto RLS.
- **`audit_logs` inmutable, serializado y firmado Ed25519:** `REVOKE UPDATE, DELETE` al rol de aplicación + trigger de protección + cadena `prev_hash` **serializada por `organization_id`** (`pg_advisory_xact_lock` con namespace de 64 bits al final de la transacción para evitar bifurcaciones concurrentes sin bloquear otros tenants) + **firma Ed25519 con `LEXDAG_SIGNING_KEY`** (fuera de Neon) registrando `key_id` de `server_keys` en cada fila para ser *tamper-evident* frente a manipulación directa en BD y soportar rotación limpia de claves sin introducir una segunda primitiva HMAC.

## Opciones consideradas

- **RLS global incluyendo `outbox_jobs`:** descartado porque impediría al worker ver y reclamar tareas pendientes de organizaciones sin fijar previamente un `org_id`.
- **Cadena `prev_hash` global en `audit_logs`:** descartado porque crearía un punto de contención entre todos los tenants.
- **Aislamiento solo en capa Go (sin RLS):** descartado porque no protege ante un olvido de filtro en una query SQL nueva.
- **HMAC derivado en lugar de Ed25519 en `audit_logs`:** descartado porque exigiría mantener una segunda primitiva criptográfica y complicaría la verificación histórica tras rotar `LEXDAG_SIGNING_KEY` (con Ed25519 + `server_keys(key_id)` basta publicar la clave pública).

## Consecuencias

- Las pruebas de integración en `SPEC-06` deben ejecutarse con el rol de aplicación (nunca superusuario) y verificar que el acceso cross-tenant devuelve `404` / 0 filas.
- En Neon Free con PgBouncer se usará modo `QueryExecModeSimpleProtocol` (o endpoint directo) y `MaxConnIdleTime < 5m`; `set_config(..., true)` tiene alcance estrictamente local a la transacción y no contamina conexiones devueltas al pool.
- Este ADR pasa de `proposed` a `accepted` al cerrar el hito `v0.2` (`SPEC-12`).
