# Guía de despliegue y observabilidad (`lexdagd`)

Esta guía documenta el despliegue reproducible y endurecido de `lexdagd` sobre el stack *free-tier* definido en [`.agents/CONTEXT.md`](../.agents/CONTEXT.md) §4 y [`docs/ARQUITECTURA.md`](./ARQUITECTURA.md) §6: **Render Free (512 MB)** + **Neon Free (PostgreSQL 17 + `pgvector`)** + **Cloudflare R2** + **OpenTelemetry / Grafana** (`otel-lgtm` local o Grafana Cloud).

> **Nota de alcance:** el despliegue del frontend `web/` en Cloudflare Pages y del proxy *first-party* `/api/*` se cubre en `SPEC-20`. Aquí se documenta el contrato que espera `lexdagd` para validar las cabeceras de proxy.

---

## 1. Base de datos: Neon Free (conexión directa vs. pooled)

`lexdagd` aplica **RLS obligatorio (`FORCE RLS`)** y separa tres roles sin `SUPERUSER` ni `BYPASSRLS`. Al iniciar, `VerifyRoleSafety` bloquea el arranque si el rol de aplicación o worker tiene privilegios inseguros.

### 1.1 Crear extensiones y roles

1. Crea un proyecto PostgreSQL 17 en Neon Free.
2. Obtén la cadena de conexión **directa** (sin el sufijo `-pooler.` en el host) del usuario administrador de la base.
3. Genera contraseñas aleatorias largas para `lexdag_migrator`, `lexdag_app` y `lexdag_worker`, y ejecuta [`deploy/neon/roles-template.sql`](../deploy/neon/roles-template.sql):

```bash
psql "$NEON_DIRECT_ADMIN_DSN" -v ON_ERROR_STOP=1 \
  -v migrator_password="$MIGRATOR_PASSWORD" \
  -v app_password="$APP_PASSWORD" \
  -v worker_password="$WORKER_PASSWORD" \
  -f deploy/neon/roles-template.sql
```

### 1.2 Aplicar migraciones `goose` (siempre por URL directa)

`goose` permanece aislado en `tools.mod` (`D-15`). Ejecuta las migraciones únicamente contra el host **directo** (sin `-pooler.`):

```bash
export LEXDAG_MIGRATOR_DSN="postgres://lexdag_migrator:<password>@<host-directo>/<db>?sslmode=require"
just migrate-up
just migrate-status
```

### 1.3 DSNs de producción (siempre `-pooler.` + `SimpleProtocol`)

Para `lexdagd` en Render, utiliza las URLs **pooled** de Neon (host con `-pooler.`) y mantén:

- `LEXDAG_DB_SIMPLE_PROTOCOL=true` *(el arranque falla cerrado si detecta `-pooler.` con `false`)*.
- `LEXDAG_DB_MAX_CONNS=10` (rango `1..25`).
- `LEXDAG_WORKER_DB_MAX_CONNS=4` (rango `1..10`).
- `LEXDAG_DB_MAX_CONN_IDLE_TIME=4m` (`> 0` y `< 5m` para permitir *scale-to-zero* de Neon Free).

En *cold start* de Neon Free, `postgres.NewPool` ejecuta hasta 3 intentos acotados (`500ms`, `1s`) ante errores transitorios de conexión (`57P03`, `53300`, `08xxx`, red).

### 1.4 Reposo de Neon Free

- `/healthz` no ejecuta consultas SQL.
- Las métricas `lexdag_db_pool_*` leen únicamente `pgxpool.Stat()` en memoria (**0 consultas SQL**).
- El `WorkerPool` de `outbox_jobs` mantiene **0 temporizadores y 0 consultas SQL** cuando no hay trabajos pendientes.

---

## 2. Almacenamiento de evidencias: Cloudflare R2

1. Crea un bucket privado en Cloudflare R2 (ejemplo: `lexdag-evidence-prod`).
2. Crea un token S3 API con permisos de lectura y escritura restringidos exclusivamente a ese bucket.
3. Configura en Render:
   - `LEXDAG_S3_ENDPOINT=https://<account_id>.r2.cloudflarestorage.com`
   - `LEXDAG_S3_REGION=auto`
   - `LEXDAG_S3_BUCKET=<nombre-bucket>`
   - `LEXDAG_S3_USE_PATH_STYLE=true`
   - `LEXDAG_S3_AUTO_CREATE_BUCKET=false`
   - `LEXDAG_S3_ACCESS_KEY_ID` y `LEXDAG_S3_SECRET_ACCESS_KEY` (secretos).

`lexdagd` calcula el SHA-256 en servidor y valida la integridad al subir y descargar sin intentar `CreateBucket`.

---

## 3. Compute: Render Free (512 MB) y `render.yaml`

El repositorio incluye [`render.yaml`](../render.yaml) apuntando al [`Dockerfile`](../Dockerfile) multi-stage (`golang:1.27.5-alpine` → `gcr.io/distroless/static-debian12:nonroot`, usuario `nonroot`, sin shell ni `curl`, `HEALTHCHECK` nativo vía `lexdagd healthcheck`).

### 3.1 Variables obligatorias y endurecimiento

`render.yaml` fija los valores no secretos recomendados para producción (`LEXDAG_COOKIE_SECURE=true`, `LEXDAG_ENABLE_DOCS=false`, `LEXDAG_ALLOW_DEMO_SEED=false`, `LEXDAG_ALLOW_EVAL=false`, `LEXDAG_DB_SIMPLE_PROTOCOL=true`, `LEXDAG_TRUST_PROXY_HEADERS=true`, `LEXDAG_TRUSTED_PROXY_HOPS=1`, `OTEL_TRACES_SAMPLER=parentbased_traceidratio`, `OTEL_TRACES_SAMPLER_ARG=0.25`).

Debes definir en el panel de Render todas las variables con `sync: false`:

- `LEXDAG_APP_DSN` y `LEXDAG_WORKER_DSN` (URLs `-pooler.` con `sslmode=require`).
- `LEXDAG_SIGNING_KEY` (semilla Ed25519 de 64 caracteres hex o clave privada PEM PKCS#8).
- `LEXDAG_ALLOWED_ORIGINS` (ej. `https://lexdag.tu-dominio.com`).
- `LEXDAG_PROXY_SHARED_SECRET` (secreto compartido largo para validar el proxy Cloudflare Pages Functions).
- `LEXDAG_S3_*` y `LEXDAG_GEMINI_API_KEY`.
- `OTEL_EXPORTER_OTLP_*` (opcional si exportas a Grafana Cloud).

### 3.2 Precedencia de puerto y apagado `SIGTERM`

- `lexdagd` resuelve el puerto con precedencia: `LEXDAG_LISTEN_ADDR` > `":" + PORT` (inyectado por Render) > `:8080`.
- Al recibir `SIGTERM`, apaga en orden estricto:
  1. `httpSrv.Shutdown` (drena peticiones en vuelo).
  2. `workerPool` (libera leases propios en `outbox_jobs`).
  3. `otelProvider.Shutdown` (drena lotes de trazas/métricas/logs).
  4. Cierre de pools `pgxpool`.

---

## 4. Proxy y defensa anti-spoofing de IP

`ResolveClientIP` soporta ambos modelos de despliegue:

1. **Cloudflare Pages Functions → Render:** cuando `X-LexDAG-Proxy-Secret` coincide en tiempo constante con `LEXDAG_PROXY_SHARED_SECRET`, `lexdagd` confía en `CF-Connecting-IP`. Sin secreto válido, la cabecera se ignora.
2. **Tráfico directo tras proxy Render:** con `LEXDAG_TRUST_PROXY_HEADERS=true` y `LEXDAG_TRUSTED_PROXY_HOPS=1`, toma el último salto confiable de `X-Forwarded-For` desde la derecha, ignorando IPs falsificadas inyectadas por el cliente al inicio de la cadena.

---

## 5. Observabilidad OpenTelemetry

Cuando `OTEL_EXPORTER_OTLP_ENDPOINT` está vacía (o `OTEL_SDK_DISABLED=true`), `lexdagd` arranca en **modo no-op** (sin tráfico de red ni goroutines de exportación periódica) y mantiene `slog` JSON en `stderr` con redacción anti-PII/secretos.

### 5.1 Entorno local con `grafana/otel-lgtm`

```bash
just obs-up
export OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318
export OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf
export OTEL_SERVICE_NAME=lexdagd
```

Grafana queda disponible en `http://localhost:3000`. Para detener el stack de observabilidad local: `just obs-down`.

### 5.2 Grafana Cloud (OTLP/HTTP)

1. Crea un token en Grafana Cloud con scopes `MetricsPublisher`, `LogsPublisher` y `TracesPublisher`.
2. Configura en Render:
   - `OTEL_EXPORTER_OTLP_ENDPOINT=https://otlp-gateway-<region>.grafana.net/otlp`
   - `OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf`
   - `OTEL_EXPORTER_OTLP_HEADERS="Authorization=Basic <base64(instance_id:api_key)>"`
   - `OTEL_RESOURCE_ATTRIBUTES="deployment.environment.name=production"`

### 5.3 Consultas rápidas en Grafana Explore

- **TraceQL (Tempo):**
  ```traceql
  { resource.service.name = "lexdagd" && duration > 200ms }
  ```
- **PromQL (Mimir):**
  ```promql
  sum by (route, http_response_status_code) (rate(http_server_request_duration_seconds_count{service_name="lexdagd"}[5m]))
  ```
  ```promql
  sum by (job_type, outcome) (rate(lexdag_outbox_jobs_total[5m]))
  ```
  ```promql
  lexdag_db_pool_acquired_conns{pool="app"}
  ```
- **LogQL (Loki):**
  ```logql
  {service_name="lexdagd"} | json | status >= 400
  ```

> **Privacidad garantizada:** el handler `slog` redacta `password`, `token`, `authorization`, `cookie`, `secret`, `signing_key`, `api_key`, `private_key` y `email` a `[REDACTED]`, trunca cadenas `> 512` bytes y jamás registra query strings, cuerpos HTTP ni texto de cláusulas.

---

## 6. Checklist manual de verificación en producción

- [ ] Roles `lexdag_migrator`, `lexdag_app`, `lexdag_worker` creados con `NOSUPERUSER NOBYPASSRLS`.
- [ ] Migraciones aplicadas con `just migrate-up` sobre URL directa (sin `-pooler.`).
- [ ] Bucket Cloudflare R2 creado en privado y token acotado configurado (`region=auto`, `auto_create_bucket=false`).
- [ ] `render.yaml` desplegado con todos los secretos `sync: false` definidos.
- [ ] `GET https://<api>/healthz` responde `200 {"status":"ok"}`.
- [ ] `GET https://<api>/docs` responde `404` (`LEXDAG_ENABLE_DOCS=false`).
- [ ] En Grafana Explore aparecen trazas con rutas normalizadas `chi`, métricas `lexdag_*` y logs con `trace_id`/`span_id` sin PII.
