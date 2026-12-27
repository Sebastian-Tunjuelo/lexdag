# SPEC-17 — Observabilidad OpenTelemetry, `Dockerfile` Multi-Stage y Despliegue Cloud Free-Tier

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 17 — Hito `v1.0` (Observabilidad OTel y Despliegue Cloud) |
| Tareas | ENG-170, ENG-171, ENG-172, ENG-173 |
| Referencias | `.agents/CONTEXT.md` §2.3, §2.4, §4, §6, §9 (`D-02`, `D-04`, `D-11`, `D-12`, `D-13`, `D-15`, `D-18`), §11 · `GLOSSARY.md` · `SECURITY.md` · `docs/ARQUITECTURA.md` §1, §2, §4, §6, §7 · `ADR-0003` · `ADR-0004` · `ADR-0005` · `ADR-0006` · `SPEC-06` · `SPEC-07` · `SPEC-09` · `SPEC-13` · `SPEC-14` · `SPEC-16` |
| Aprobada por / fecha | Líder humano (aprobación directa) / 2026-12-27 |

## 1. Contexto y objetivo

Al cierre del hito `v0.3` (`SPEC-01..SPEC-16`), `lexdagd` ejecuta el ciclo completo de gobernanza documental multi-tenant (autenticación opaca/PATs, repositorios y commits Ed25519, evidencias S3/MinIO, PRs con 4 Merge Gates CAS, outbox resiliente, RAG híbrido evaluado y servidor MCP dual). Sin embargo, el servidor todavía carece de telemetría correlacionada (trazas distribuidas, métricas de negocio/runtime y logs OTLP), de un empaquetado Docker multi-stage reproducible no-root y de los ajustes/artefactos operativos necesarios para operar de forma confiable en la arquitectura cloud free-tier definida en [`.agents/CONTEXT.md`](../../.agents/CONTEXT.md) §4 y [`docs/ARQUITECTURA.md`](../ARQUITECTURA.md) §6 (**Render Free 512 MB + Neon Free + Cloudflare R2**).

El objetivo de `SPEC-17` es iniciar el hito `v1.0` dotando a `lexdagd` de observabilidad vendor-neutral con **OpenTelemetry + `log/slog`** y dejándolo listo para despliegue reproducible en cloud free-tier sin romper ninguna invariante de seguridad, privacidad ni reposo de Neon Free:

1. **Observabilidad unificada (`internal/observability`):** inicialización de OpenTelemetry en Go (trazas, métricas y logs vía OTLP/HTTP `http/protobuf` compatible con `grafana/otel-lgtm` local y Grafana Cloud), desactivada sin tráfico de red cuando no se configura `OTEL_EXPORTER_OTLP_ENDPOINT`, junto con `slog` JSON en `stderr` correlacionado automáticamente con `trace_id`/`span_id` y saneamiento defensivo anti-PII/secretos.
2. **Instrumentación de baja cardinalidad:** trazas `otelhttp` sobre rutas normalizadas de `chi` (excluyendo `/healthz` de trazas), *access logs* estructurados y spans/métricas de negocio en Outbox, RAG/IA, MCP, Merge Gates y `pgxpool.Stat()` en memoria (**0 consultas SQL adicionales**), manteniendo `internal/domain/` 100 % puro (`depguard`).
3. **Endurecimiento Cloud Free-Tier:** soporte de variable `PORT` de Render/PaaS, validación *fail-fast* de `LEXDAG_DB_SIMPLE_PROTOCOL=true` cuando el DSN apunta a un endpoint pooled (`-pooler.`), reintento acotado de `Ping` inicial ante *cold start* de Neon Free, configuración explícita de `LEXDAG_TRUSTED_PROXY_HOPS` para tráfico tras proxy Render/Cloudflare, compatibilidad verificada con Cloudflare R2 (`region=auto`, `AutoCreateBucket=false`) y subcomando `lexdagd healthcheck` para contenedores sin `curl`.
4. **Empaquetado reproducible y runbook operativo:** `Dockerfile` multi-stage (`golang:1.27.5-alpine` → `gcr.io/distroless/static-debian12:nonroot`), `.dockerignore`, Blueprint `render.yaml` sin secretos embebidos, plantilla SQL de roles Neon (`deploy/neon/roles-template.sql`), servicio `grafana/otel-lgtm` bajo perfil Compose `observability` y guía paso a paso en `docs/DESPLIEGUE.md`.

## 2. Alcance

- **Incluye:**
  - Dependencias OpenTelemetry fijadas en `go.mod`: `go.opentelemetry.io/otel`, `go.opentelemetry.io/otel/sdk`, `go.opentelemetry.io/otel/sdk/metric`, `go.opentelemetry.io/otel/sdk/log`, `go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp`, `go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp`, `go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp`, `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp`, `go.opentelemetry.io/contrib/bridges/otelslog` y `go.opentelemetry.io/contrib/instrumentation/runtime`.
  - Nuevo paquete `internal/observability`: `Config`, `Provider`, `Setup(ctx, cfg)`, `Provider.Shutdown(ctx)`, `NewLogger(w, cfg, provider)` (usando `slog.NewMultiHandler` en Go 1.27 cuando OTLP logs está activo + correlación `trace_id`/`span_id` + redacción defensiva `ReplaceAttr`) e instrumentos de métricas/trazas centralizados de baja cardinalidad.
  - Instrumentación en:
    - `internal/httpapi`: middleware `otelhttp` (span nombrado con `chi.RouteContext(r.Context()).RoutePattern()`, exclusión de `/healthz` en trazas) y middleware `RequestLogger(logger)` con captura de status/bytes/`error_code` sin PII.
    - `internal/outbox`: span `outbox.job.execute` y métricas `lexdag_outbox_jobs_total` / `lexdag_outbox_job_duration_seconds`.
    - `internal/rag` e `internal/ai`: spans `rag.search`, `rag.analyze_pr`, `ai.embed`, `ai.detect_contradictions` y métricas `lexdag_rag_search_duration_seconds`, `lexdag_ai_requests_total`, `lexdag_ai_tokens_total`.
    - `internal/mcpserver`: spans `mcp.tool.call`, `mcp.resource.read` y métricas `lexdag_mcp_requests_total`, `lexdag_mcp_duration_seconds`.
    - `internal/pr`: métrica `lexdag_pr_merges_total{outcome}`.
    - `internal/storage/postgres`: registro de métricas observables en memoria sobre `pgxpool.Pool.Stat()` (`lexdag_db_pool_acquired_conns`, `lexdag_db_pool_idle_conns`, `lexdag_db_pool_total_conns`) y reintento acotado de `Ping` inicial en `NewPool` para *cold start* de Neon Free.
  - Endurecimiento de `cmd/lexdagd`: soporte de `PORT` (precedencia `LEXDAG_LISTEN_ADDR` > `PORT` > `:8080`), `LEXDAG_LOG_LEVEL`, `LEXDAG_TRUSTED_PROXY_HOPS`, `LEXDAG_DB_MAX_CONNS`, `LEXDAG_WORKER_DB_MAX_CONNS`, `LEXDAG_DB_MAX_CONN_IDLE_TIME`, rechazo *fail-fast* de `-pooler.` sin `LEXDAG_DB_SIMPLE_PROTOCOL=true`, configuración OTel estándar (`OTEL_SDK_DISABLED`, `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_SERVICE_NAME`, `OTEL_METRIC_EXPORT_INTERVAL`), subcomando `lexdagd healthcheck` y orden de apagado `SIGTERM` (`httpSrv` → `workerPool` → `otelProvider` → pools BD).
  - Artefactos de infraestructura y despliegue: `Dockerfile` multi-stage, `.dockerignore`, `render.yaml`, `deploy/neon/roles-template.sql`, servicio `otel-lgtm` en `docker-compose.yml` (perfil `observability`), guía `docs/DESPLIEGUE.md`, y actualización de `.env.example`, `justfile`, `.github/workflows/ci.yml` y `README.md`.
- **No incluye (y dónde se cubre):**
  - Despliegue del frontend `web/` en Cloudflare Pages y proxy Cloudflare Pages Functions `/api/*` → `SPEC-20` (aquí solo se valida la cabecera `X-LexDAG-Proxy-Secret` + `CF-Connecting-IP` en el lado del servidor y se documenta el contrato).
  - Nuevas pantallas de UI web, TanStack Router, editor CodeMirror 6 o grafo `@xyflow/react` → `SPEC-18`, `SPEC-19`, `SPEC-20`.
  - Instrumentación dentro de `internal/domain/` → **explícitamente prohibida** por `depguard` en `.golangci.yml` (el núcleo permanece 100 % puro).
  - Colector Alloy/Kubernetes Operator, *tail sampling* distribuido o pruebas de carga `k6` → opcional fuera de `SPEC-17` (la instrumentación estándar OTLP es compatible directamente con Grafana Cloud y Alloy si se añaden en el futuro).
  - Nuevas tablas, migraciones SQL o cambios en el contrato OpenAPI 3.1 (`web/src/lib/api/openapi.json`) → no aplica.
  - Aprovisionamiento automatizado de cuentas/secretos reales en Render, Neon o Cloudflare R2 desde CI → se documenta como checklist manual en `docs/DESPLIEGUE.md`; toda la verificación técnica automatizada corre herméticamente en local y CI.

## 3. Requisitos funcionales

**RF-1 — Inicialización OpenTelemetry (`internal/observability`), modo no-op por defecto y apagado ordenado.**

- **Dado** `observability.Setup(ctx, cfg)` invocado con distintas combinaciones de variables estándar OTel (`OTEL_SDK_DISABLED`, `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_SERVICE_NAME`, `OTEL_RESOURCE_ATTRIBUTES`, `OTEL_METRIC_EXPORT_INTERVAL`)
  **Cuando** se inicializa el proveedor en modo desactivado (sin `OTEL_EXPORTER_OTLP_ENDPOINT` o con `OTEL_SDK_DISABLED=true`) y en modo activo apuntando a un endpoint OTLP/HTTP (`http/protobuf`)
  **Entonces**:
  1. En modo desactivado, `Setup` no inicia goroutines de exportación periódica ni abre conexiones de red, instala propagadores W3C (`TraceContext` + `Baggage`) y devuelve un `*Provider` cuyo `Enabled()` es `false` y cuyo `Shutdown(ctx)` retorna `nil` inmediatamente.
  2. En modo activo, `Setup` construye `Resource` con `service.name` (default `"lexdagd"`, respetando `OTEL_SERVICE_NAME`/`OTEL_RESOURCE_ATTRIBUTES`), `service.version` y `deployment.environment.name`, configura `TracerProvider` (`BatchSpanProcessor` + `otlptracehttp`), `MeterProvider` (`PeriodicReader` con intervalo configurable default `30s` + `otlpmetrichttp`), `LoggerProvider` (`BatchProcessor` + `otlploghttp`) y métricas de runtime Go con `WithMinimumReadMemStatsInterval >= 15s`.
  3. `Setup` rechaza configuración sintácticamente inválida (endpoint OTLP sin esquema `http`/`https` o intervalo de métricas inválido) con error *fail-fast*, pero nunca bloquea ni falla el arranque de `lexdagd` si el colector OTLP está temporalmente inalcanzable durante el tráfico.
  4. `Provider.Shutdown(ctx)` drena y cierra `TracerProvider`, `MeterProvider` y `LoggerProvider` respetando el *deadline* de `ctx` y combinando errores con `errors.Join`.
  5. `internal/domain/` mantiene `0` dependencias de OpenTelemetry o `log/slog` (verificado por `golangci-lint` / `depguard`).

**RF-2 — Logger estructurado `slog` correlacionado con `trace_id`/`span_id` y redacción defensiva anti-PII/secretos.**

- **Dado** `observability.NewLogger(w, cfg, provider)` configurado con nivel `LEXDAG_LOG_LEVEL` (`debug|info|warn|error`, default `info`) y registros emitidos con y sin un `trace.SpanContext` activo en `ctx`
  **Cuando** el servidor emite logs mediante `InfoContext`, `WarnContext` o `ErrorContext` incluyendo atributos operativos y atributos accidentales con claves sensibles (`password`, `token`, `authorization`, `cookie`, `secret`, `signing_key`, `api_key`, `private_key`, `email`) o valores de texto excesivamente largos
  **Entonces**:
  1. Todo log se emite en formato JSON hacia `w` (`os.Stderr` en producción) respetando `LEXDAG_LOG_LEVEL`.
  2. Cuando `ctx` contiene un `trace.SpanContext` válido, el registro JSON incluye automáticamente `trace_id` (32 hex) y `span_id` (16 hex); cuando no hay span activo, omite esos campos sin producir valores vacíos o cero.
  3. El filtro `ReplaceAttr` redacta a `"[REDACTED]"` cualquier atributo cuya clave (case-insensitive) coincida o contenga alguna de las palabras sensibles prohibidas, y trunca cadenas > 512 bytes a un resumen seguro con sufijo `...[truncated]` para impedir volcado accidental de cláusulas contractuales.
  4. Cuando `provider.LoggerProvider()` está activo, `NewLogger` enlaza simultáneamente el handler JSON local y `otelslog.NewHandler` usando `slog.NewMultiHandler`, enviando registros correlacionados también por OTLP sin duplicar ni omitir la salida en `stderr`.

**RF-3 — Instrumentación HTTP en `internal/httpapi` (rutas `chi` de baja cardinalidad, exclusión de `/healthz` en trazas y *access log* sin PII).**

- **Dado** `httpapi.NewServer` con `Logger` y telemetría configurados sirviendo `/healthz`, rutas `/api/v1/orgs/{orgId}/repos/{repoId}/...` y `/mcp`
  **Cuando** llegan peticiones exitosas (`2xx`), errores de dominio/auth RFC 9457 (`4xx`) y probes a `GET /healthz` (con y sin cabecera W3C `traceparent`)
  **Entonces**:
  1. El middleware `otelhttp` propaga el contexto W3C (`traceparent`), nombra cada span servidor usando el patrón de ruta normalizado de `chi` (`METHOD /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}` o `POST /mcp`) y nunca incrusta UUIDs ni *slugs* crudos en el nombre de span o atributo `http.route`.
  2. Las peticiones a `GET /healthz` quedan excluidas de la generación de trazas (`otelhttp.WithFilter`) para no saturar Tempo con health checks de Render Free, y continúan ejecutando **0 consultas SQL**.
  3. El middleware `RequestLogger` emite exactamente un log estructurado por petición (nivel `Info` para `< 400`, `Warn` para `4xx`, `Error` para `5xx`; `/healthz` solo en `Debug`) con `method`, `route`, `status`, `duration_ms`, `bytes_written`, `org_id` (solo UUID si existe en contexto), `actor_type`, `error_code` (cuando responde `application/problem+json`) y `trace_id`/`span_id`, sin registrar `Authorization`, `Cookie`, query strings ni cuerpos.
  4. `just web-check-api-drift` confirma `0` diferencias en `web/src/lib/api/openapi.json`.

**RF-4 — Trazas y métricas de negocio en Outbox, RAG/IA, MCP, Merge Gates y `pgxpool.Stat()`.**

- **Dado** un `TracerProvider` y `MeterProvider` activos (en memoria en pruebas unitarias o vía OTLP en integración) conectados a `internal/outbox`, `internal/rag`, `internal/ai`, `internal/mcpserver`, `internal/pr` e `internal/storage/postgres`
  **Cuando** se procesan trabajos de outbox, búsquedas RAG, análisis de PR con IA, llamadas a herramientas/recursos MCP, intentos de fusión de PR y recolección de métricas del pool PostgreSQL
  **Entonces**:
  1. `internal/outbox` crea un span `outbox.job.execute` con atributos `lexdag.job.type`, `lexdag.job.attempt`, `lexdag.job.outcome` y `lexdag.org_id`, e incrementa `lexdag_outbox_jobs_total{job_type,outcome}` y `lexdag_outbox_job_duration_seconds{job_type}`.
  2. `internal/rag` e `internal/ai` crean spans `rag.search`, `rag.analyze_pr`, `ai.embed` y `ai.detect_contradictions` y registran `lexdag_rag_search_duration_seconds{mode}`, `lexdag_ai_requests_total{provider,operation,status}` y `lexdag_ai_tokens_total{provider,model,direction}` sin incluir jamás consultas de usuario ni texto de cláusulas.
  3. `internal/mcpserver` crea spans `mcp.tool.call` y `mcp.resource.read` y registra `lexdag_mcp_requests_total{kind,name,outcome}` y `lexdag_mcp_duration_seconds{kind,name}` usando la plantilla URI (nunca UUIDs o slugs de repo en la etiqueta `name`).
  4. `internal/pr` registra `lexdag_pr_merges_total{outcome}` (`merged`, `gate_blocked`, `conflict`, `non_fast_forward`).
  5. `postgres.RegisterPoolMetrics(meter, poolName, pool)` expone `lexdag_db_pool_acquired_conns`, `lexdag_db_pool_idle_conns` y `lexdag_db_pool_total_conns` leyendo exclusivamente `pool.Stat()` en memoria (**0 consultas SQL** ejecutadas durante la recolección).

**RF-5 — Endurecimiento cloud de `cmd/lexdagd` y `internal/storage/postgres` (`PORT`, PgBouncer `-pooler.`, *cold start*, `LEXDAG_TRUSTED_PROXY_HOPS` y `lexdagd healthcheck`).**

- **Dado** `cmd/lexdagd` ejecutándose en entorno cloud free-tier (Render Free + Neon Free) y `postgres.NewPool` inicializando conectividad contra PostgreSQL
  **Cuando** se carga la configuración (`LoadConfig`), se abre el pool, se invoca `lexdagd healthcheck` o se recibe `SIGTERM`
  **Entonces**:
  1. `LoadConfig` aplica precedencia `LEXDAG_LISTEN_ADDR` > `":" + PORT` (validando entero `1..65535`) > `:8080`.
  2. Si el host de `LEXDAG_APP_DSN` o `LEXDAG_WORKER_DSN` contiene `-pooler.` (convención Neon PgBouncer) y `LEXDAG_DB_SIMPLE_PROTOCOL=false`, `LoadConfig` falla cerrado indicando que debe activarse `LEXDAG_DB_SIMPLE_PROTOCOL=true`.
  3. `LoadConfig` valida `LEXDAG_DB_MAX_CONNS` (default `10`, `1..25`), `LEXDAG_WORKER_DB_MAX_CONNS` (default `4`, `1..10`), `LEXDAG_DB_MAX_CONN_IDLE_TIME` (default `4m`, estrictamente `> 0` y `< 5m`), `LEXDAG_TRUSTED_PROXY_HOPS` (default `1`, `1..5`, propagado a `httpapi.ProxyConfig.TrustedHops`) y `LEXDAG_LOG_LEVEL` (`debug|info|warn|error`, default `info`).
  4. `postgres.NewPool` ejecuta hasta 3 intentos acotados en el `Ping` inicial (backoff `500ms`, `1s`, respetando cancelación de `ctx`) cuando detecta errores transitorios de conexión típicos de *cold start* de Neon Free, cerrando limpiamente el pool si agota intentos.
  5. `lexdagd healthcheck [--url <url>] [--timeout 3s]` resuelve por defecto `http://127.0.0.1:<puerto>/healthz` desde `LEXDAG_LISTEN_ADDR`/`PORT`, devuelve código de salida `0` si recibe HTTP `200` y código `1` en error o timeout.
  6. Ante `SIGTERM`, `Run` ejecuta el apagado en orden estricto: (a) `httpSrv.Shutdown`, (b) cancelación y espera de `workerPool` (liberando leases propios), (c) `otelProvider.Shutdown` (drenado de telemetría con timeout acotado), y (d) cierre de pools PostgreSQL.

**RF-6 — `Dockerfile` multi-stage, `.dockerignore`, `render.yaml`, `deploy/neon/roles-template.sql`, `grafana/otel-lgtm` local y guía `docs/DESPLIEGUE.md`.**

- **Dado** el repositorio `lexdag` en raíz
  **Cuando** se inspeccionan y validan los artefactos de empaquetado, observabilidad local y despliegue cloud
  **Entonces**:
  1. `Dockerfile` implementa dos etapas: `builder` (`golang:1.27.5-alpine`, caché `go.mod`/`go.sum`, `CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X main.version=${LEXDAG_VERSION}" ./cmd/lexdagd`) y runtime (`gcr.io/distroless/static-debian12:nonroot`, `USER nonroot:nonroot`, `EXPOSE 8080`, `HEALTHCHECK` invocando `["/usr/local/bin/lexdagd", "healthcheck"]`, `ENTRYPOINT ["/usr/local/bin/lexdagd"]`); `.dockerignore` excluye `.git`, `web/node_modules`, `spike`, `datasets`, `.env*` y artefactos locales.
  2. `docker-compose.yml` añade el servicio `otel-lgtm` (`grafana/otel-lgtm` con etiqueta de versión explícita, bajo `profiles: ["observability"]`, puertos configurables `3000`/`4317`/`4318` y healthcheck `/api/health`) sin afectar `just db-up` ni `just infra-up`; `justfile` expone `just obs-up`, `just obs-down` y `just docker-build`.
  3. `render.yaml` declara el servicio web Docker en plan `free` con `healthCheckPath: /healthz`, valores no secretos endurecidos para producción (`LEXDAG_DB_SIMPLE_PROTOCOL=true`, `LEXDAG_COOKIE_SECURE=true`, `LEXDAG_TRUST_PROXY_HEADERS=true`, `LEXDAG_TRUSTED_PROXY_HOPS=1`, `LEXDAG_ENABLE_DOCS=false`, `LEXDAG_S3_REGION=auto`, `LEXDAG_S3_AUTO_CREATE_BUCKET=false`, `LEXDAG_ALLOW_DEMO_SEED=false`, `LEXDAG_ALLOW_EVAL=false`) y todas las credenciales/secretos con `sync: false` (cero secretos embebidos).
  4. `deploy/neon/roles-template.sql` proporciona la creación idempotente de `lexdag_migrator`, `lexdag_app` y `lexdag_worker` (`NOSUPERUSER NOBYPASSRLS`) sin contraseñas hardcodeadas (vía variables `psql`), y `docs/DESPLIEGUE.md` documenta en español todo el flujo de provisión y verificación (Neon direct vs. pooled, Cloudflare R2, Render Free, proxy/rate-limit, *cold start* y Grafana local/Cloud).

**RF-7 — Integración extremo a extremo OTLP, `SimpleProtocol` (PgBouncer), Cloudflare R2, proxy Render/CF y reposo Neon Free.**

- **Dado** `lexdagd` levantado en integración contra PostgreSQL 17 real (`-race`), MinIO (emulando configuración R2) y un receptor OTLP/HTTP embebido (`httptest.Server`)
  **Cuando** se ejecuta tráfico real (autenticación, creación de PR, trabajo outbox RAG, invocación MCP, probe `/healthz`, ráfagas tras proxy Render/Cloudflare y apagado `SIGTERM`) con `LEXDAG_DB_SIMPLE_PROTOCOL=true`
  **Entonces**:
  1. El receptor OTLP/HTTP recibe lotes válidos en `/v1/traces`, `/v1/metrics` y `/v1/logs` con las rutas normalizadas `chi`, las métricas `lexdag_*` esperadas, `trace_id`/`span_id` correlacionados en logs y **0 ocurrencias** de contraseñas, cookies, tokens PAT (`lxd_pat_`/`lxd_agt_`), `LEXDAG_SIGNING_KEY`, emails o cuerpo de cláusulas.
  2. Las operaciones completas (incluyendo `FORCE RLS`, `outbox_jobs`, `pgvector` y `audit_logs`) operan sin errores bajo `LEXDAG_DB_SIMPLE_PROTOCOL=true`, y en reposo se verifica que `/healthz` y la lectura de métricas `pgxpool.Stat()` ejecutan **0 consultas SQL** y `workerPool.ActiveWakeupTimer() == false`.
  3. El rate limiter por IP aplica correctamente ambos modelos cloud: (a) tras proxy Cloudflare Pages Functions con `X-LexDAG-Proxy-Secret` válido usa `CF-Connecting-IP` e ignora *spoofing* cuando el secreto falta o difiere; (b) tras proxy Render con `LEXDAG_TRUST_PROXY_HEADERS=true` y `LEXDAG_TRUSTED_PROXY_HOPS=1` toma el salto derecho de `X-Forwarded-For` e ignora IPs falsificadas inyectadas por el cliente a la izquierda.
  4. `blobs.NewS3Store` con `Region: "auto"`, `AutoCreateBucket: false` y `UsePathStyle: true` (perfil Cloudflare R2) realiza `Put`, `Get` y `Delete` con verificación SHA-256 en servidor sin intentar `CreateBucket`.

**RF-8 — Validación de `docker build`, pipeline CI ampliado y cierre atómico.**

- **Dado** el entorno CI (`.github/workflows/ci.yml`) y local (`justfile`) con Docker disponible
  **Cuando** se construye la imagen Docker de `lexdagd` y se ejecutan las compuertas del repositorio
  **Entonces**:
  1. `docker build` completa sin errores produciendo una imagen multi-stage no-root (`nonroot`) cuyo binario responde correctamente a `lexdagd openapi` y `lexdagd healthcheck`.
  2. `.github/workflows/ci.yml` incluye verificación de construcción de `Dockerfile` además de los jobs existentes (`verify`, `integration-postgres`, `web`), y `.env.example` y `README.md` reflejan todas las variables nuevas y enlazan `docs/DESPLIEGUE.md`.
  3. `just ci`, `just test-integration` y `just web-ci` finalizan con código `0` (`check-spec`, `check-guardrails`, `sqlc vet`, `golangci-lint`, `go test -race`, `govulncheck`, pruebas de integración y sin drift en `openapi.json`).

## 4. Reglas de negocio

- **Cero impacto sobre el reposo de Neon Free (`docs/ARQUITECTURA.md` §6):** ninguna métrica, traza, log ni health check puede disparar consultas SQL periódicas. `pgxpool` se observa únicamente vía `pool.Stat()` en memoria; `/healthz` no toca la base de datos; el `WorkerPool` sigue con 0 timers en reposo.
- **Cardinalidad estricta de etiquetas OTel:** las etiquetas de métricas y nombres de spans usan únicamente conjuntos acotados (`method`, patrón de ruta `chi`, `status_class`/`status`, `job_type`, `outcome`, `mode`, `provider`, `model`, `kind`, nombre de herramienta o plantilla URI MCP, `pool`). Queda prohibido colocar `org_id`, `repo_id`, `pr_id`, `user_id`, `token_id`, `clause_id` o URLs sin parametrizar como etiquetas de métricas (en trazas y logs sí se permite `org_id` como UUID opaco, nunca PII).
- **Resiliencia ante fallos del colector OTLP:** la indisponibilidad del endpoint OTLP (`connection refused`, `5xx`, timeouts) jamás degrada ni bloquea peticiones HTTP, webhooks internos, outbox ni Merge Gates; los procesadores batch descartan lotes tras timeout acotado (`<= 5s`) y emiten diagnóstico acotado sin bucles infinitos.
- **Presupuesto de memoria Render Free (512 MB):** `LEXDAG_DB_MAX_CONNS <= 25`, `LEXDAG_WORKER_DB_MAX_CONNS <= 10`, `LEXDAG_ARGON2_MAX_CONCURRENT <= 8`, `LEXDAG_OUTBOX_CONCURRENCY <= 8`, intervalo de métricas de runtime Go `>= 15s` y `BatchSpanProcessor`/`BatchProcessor` con colas acotadas por defecto.
- **Migraciones siempre por conexión directa (`neon-postgres`):** `just migrate-up` se ejecuta contra `LEXDAG_MIGRATOR_DSN` directo (sin `-pooler.`), mientras `LEXDAG_APP_DSN` y `LEXDAG_WORKER_DSN` en producción usan el endpoint pooled (`-pooler.`) con `LEXDAG_DB_SIMPLE_PROTOCOL=true`. `goose` permanece aislado en `tools.mod` (`D-15`).

## 5. Contrato de API / Interfaces

### 5.1 Paquete `internal/observability`

```go
package observability

type Config struct {
	ServiceName          string        // default "lexdagd" (OTEL_SERVICE_NAME)
	ServiceVersion       string        // inyectado por -ldflags o default "0.4.0-dev"
	Environment          string        // deployment.environment.name (opcional)
	LogLevel             slog.Level    // default slog.LevelInfo (LEXDAG_LOG_LEVEL)
	OTLPEndpoint         string        // OTEL_EXPORTER_OTLP_ENDPOINT (vacío => OTLP desactivado)
	SDKDisabled          bool          // OTEL_SDK_DISABLED
	MetricExportInterval time.Duration // OTEL_METRIC_EXPORT_INTERVAL (default 30s, rango 5s..5m)
	RuntimeMetricsMinInt time.Duration // default 15s
}

type Provider struct { /* ... */ }

func Setup(ctx context.Context, cfg Config) (*Provider, error)
func (p *Provider) Enabled() bool
func (p *Provider) TracerProvider() trace.TracerProvider
func (p *Provider) MeterProvider() metric.MeterProvider
func (p *Provider) LoggerProvider() otellog.LoggerProvider // nil si OTLP desactivado
func (p *Provider) Shutdown(ctx context.Context) error

func NewLogger(w io.Writer, level slog.Level, provider *Provider) *slog.Logger
```

### 5.2 Catálogo de métricas OpenTelemetry

| Nombre de métrica | Tipo | Atributos (baja cardinalidad) | Origen |
| --- | --- | --- | --- |
| `http.server.request.duration` | Histogram (`s`) | Estándar `otelhttp` (`http.request.method`, `http.route`, `http.response.status_code`) | `internal/httpapi` |
| `lexdag_outbox_jobs_total` | Counter | `job_type`, `outcome` (`completed\|retry\|dead_letter\|lease_lost`) | `internal/outbox` |
| `lexdag_outbox_job_duration_seconds` | Histogram (`s`) | `job_type` | `internal/outbox` |
| `lexdag_rag_search_duration_seconds` | Histogram (`s`) | `mode` (`hybrid\|fts\|vector`) | `internal/rag` |
| `lexdag_ai_requests_total` | Counter | `provider` (`gemini\|fake`), `operation` (`embed\|detect`), `status` (`ok\|error`) | `internal/ai` |
| `lexdag_ai_tokens_total` | Counter | `provider`, `model`, `direction` (`input\|output`) | `internal/ai` |
| `lexdag_mcp_requests_total` | Counter | `kind` (`tool\|resource`), `name`, `outcome` (`ok\|tool_error\|error`) | `internal/mcpserver` |
| `lexdag_mcp_duration_seconds` | Histogram (`s`) | `kind`, `name` | `internal/mcpserver` |
| `lexdag_pr_merges_total` | Counter | `outcome` (`merged\|gate_blocked\|conflict\|non_fast_forward`) | `internal/pr` |
| `lexdag_db_pool_acquired_conns` | ObservableGauge | `pool` (`app\|worker`) | `internal/storage/postgres` |
| `lexdag_db_pool_idle_conns` | ObservableGauge | `pool` (`app\|worker`) | `internal/storage/postgres` |
| `lexdag_db_pool_total_conns` | ObservableGauge | `pool` (`app\|worker`) | `internal/storage/postgres` |

### 5.3 Variables de entorno nuevas/estandarizadas y subcomando `lexdagd healthcheck`

| Variable | Obligatoria | Default | Validación / Propósito |
| --- | --- | --- | --- |
| `PORT` | No | — | Puerto inyectado por Render/PaaS (`1..65535`); usado solo si `LEXDAG_LISTEN_ADDR` está vacía |
| `LEXDAG_LOG_LEVEL` | No | `info` | `debug`, `info`, `warn` o `error` |
| `LEXDAG_TRUSTED_PROXY_HOPS` | No | `1` | Entero `1..5`; saltos confiables desde la derecha en `X-Forwarded-For` |
| `LEXDAG_DB_MAX_CONNS` | No | `10` | Entero `1..25` para pool `lexdag_app` |
| `LEXDAG_WORKER_DB_MAX_CONNS` | No | `4` | Entero `1..10` para pool `lexdag_worker` |
| `LEXDAG_DB_MAX_CONN_IDLE_TIME` | No | `4m` | Duración estrictamente `> 0` y `< 5m` (Neon scale-to-zero) |
| `OTEL_SDK_DISABLED` | No | `false` | Booleano estándar OTel; `true` fuerza modo no-op |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | No | *(vacío)* | URL `http(s)://...` del colector (`http://localhost:4318` o Grafana Cloud `/otlp`) |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | No | `http/protobuf` | Protocolo OTLP HTTP (estándar soportado por SDK y Grafana Cloud) |
| `OTEL_EXPORTER_OTLP_HEADERS` | No | *(vacío)* | Cabeceras OTLP (p. ej. `Authorization=Basic ...` para Grafana Cloud; nunca logueado) |
| `OTEL_SERVICE_NAME` | No | `lexdagd` | Nombre de servicio en el `Resource` OTel |
| `OTEL_RESOURCE_ATTRIBUTES` | No | *(vacío)* | Atributos extra estándar (`deployment.environment.name=production,...`) |
| `OTEL_TRACES_SAMPLER` / `_ARG` | No | SDK default | Muestreo estándar OTel (p. ej. `parentbased_traceidratio` + `0.25` en `render.yaml`) |
| `OTEL_METRIC_EXPORT_INTERVAL` | No | `30s` | Duración `5s..5m` para `PeriodicReader` |

- **Subcomando `lexdagd healthcheck`:**
  - Firma: `lexdagd healthcheck [--url http://127.0.0.1:8080/healthz] [--timeout 3s]`.
  - Si `--url` se omite, deriva el puerto de `LEXDAG_LISTEN_ADDR` o `PORT` (fallback `8080`) apuntando siempre a `127.0.0.1`.
  - Código de salida `0` únicamente si la respuesta HTTP es `200 OK`; código `1` con mensaje breve en `stderr` en cualquier otro caso.
- **Códigos de error HTTP:** no añade códigos nuevos al catálogo de [`docs/ARQUITECTURA.md`](../ARQUITECTURA.md) §7; todos los middlewares y respuestas continúan usando RFC 9457 (`application/problem+json`).

## 6. Modelo de datos

No aplica — esta especificación no añade ni modifica tablas, columnas, índices, políticas RLS ni migraciones SQL (`0001..0013` permanecen intactas). `deploy/neon/roles-template.sql` es una plantilla operativa de provisión de roles PostgreSQL equivalente a `docker/postgres/init/01-roles.sql` adaptada al modelo sin superusuario de Neon Free.

## 7. Interfaz

- **Superficie operativa y CLI de servidor:**
  - `lexdagd` emite logs JSON estructurados hacia `stderr` con campos uniformes y mensajes en español, correlacionados con `trace_id`/`span_id`.
  - `lexdagd healthcheck` es silencioso en éxito (`exit 0`) y emite diagnóstico conciso en español hacia `stderr` en fallo (`exit 1`).
  - `just obs-up` levanta `grafana/otel-lgtm` en `http://localhost:3000` para inspeccionar trazas (Tempo), métricas (Mimir) y logs (Loki) en Grafana Explore; `docs/DESPLIEGUE.md` incluye consultas TraceQL, PromQL y LogQL listas para copiar.
- **UI Web (`web/`):** no aplica — sin cambios de pantallas ni del esquema OpenAPI (`openapi.json` sin drift).

## 8. Seguridad y privacidad

- **Cero PII ni secretos en logs y telemetría (`SECURITY.md` §2):**
  - El handler `slog` redacta defensivamente claves sensibles (`password`, `token`, `authorization`, `cookie`, `secret`, `signing_key`, `api_key`, `private_key`, `email`) y nunca registra cabeceras `Authorization`, `Cookie`, `X-LexDAG-Proxy-Secret`, `OTEL_EXPORTER_OTLP_HEADERS`, contraseñas, cuerpos HTTP ni texto de cláusulas.
  - Los atributos OTel en spans y métricas excluyen por diseño texto contractual, consultas de búsqueda del usuario y datos personales (solo IDs opacos UUID en spans/logs, nunca en etiquetas de métricas).
- **Contenedor endurecido (`Dockerfile` multi-stage):**
  - Imagen final `gcr.io/distroless/static-debian12:nonroot` sin shell, sin gestor de paquetes, ejecutando como usuario no-root (`nonroot`), con binario compilado estáticamente (`CGO_ENABLED=0`, `-trimpath`) y sin copiar `.env`, claves, migraciones de desarrollo ni `datasets/` en la imagen.
- **Anti-spoofing de IP y rate limiting cloud (`docs/ARQUITECTURA.md` §6):**
  - `CF-Connecting-IP` solo se acepta cuando `X-LexDAG-Proxy-Secret` coincide en tiempo constante (`subtle.ConstantTimeCompare`).
  - Tras el proxy de Render (`LEXDAG_TRUST_PROXY_HEADERS=true`, `LEXDAG_TRUSTED_PROXY_HOPS=1`), se toma el salto derecho confiable de `X-Forwarded-For`, neutralizando cabeceras falsificadas por el atacante al inicio de la cadena.
- **Fail-fast de seguridad en despliegue:**
  - `render.yaml` fuerza `LEXDAG_COOKIE_SECURE=true`, `LEXDAG_ENABLE_DOCS=false`, `LEXDAG_ALLOW_DEMO_SEED=false`, `LEXDAG_ALLOW_EVAL=false` y declara todos los secretos con `sync: false`.
  - `VerifyRoleSafety` sigue bloqueando el arranque si algún rol PostgreSQL en Neon tiene `SUPERUSER` o `BYPASSRLS`.

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria (`internal/observability`) | `RF-1: Setup en modo no-op sin red, modo OTLP/HTTP activo, validacion fail-fast de config, Shutdown acotado y pureza de internal/domain` |
| RF-2 | Unitaria (`internal/observability`) | `RF-2: NewLogger JSON correlacionado con trace_id/span_id, niveles LEXDAG_LOG_LEVEL, redaccion defensiva anti-PII/secretos y fan-out MultiHandler con otelslog` |
| RF-3 | Unitaria + Integración HTTP (`internal/httpapi`) | `RF-3: Middleware otelhttp con rutas chi de baja cardinalidad, exclusion de /healthz en trazas, RequestLogger sin PII y cero drift en openapi.json` |
| RF-4 | Unitaria (`internal/outbox`, `internal/rag`, `internal/ai`, `internal/mcpserver`, `internal/pr`, `internal/storage/postgres`) | `RF-4: Spans y metricas lexdag_* de baja cardinalidad en Outbox, RAG/IA, MCP, Merge Gates y pgxpool.Stat sin consultas SQL ni contenido contractual` |
| RF-5 | Unitaria + Integración (`cmd/lexdagd`, `internal/storage/postgres`) | `RF-5: Precedencia PORT en LoadConfig, rechazo fail-fast de DSN -pooler sin SimpleProtocol, reintento acotado de cold start en NewPool, LEXDAG_TRUSTED_PROXY_HOPS, lexdagd healthcheck y orden de apagado SIGTERM` |
| RF-6 | Validación estructural + Infraestructura | `RF-6: Validacion de Dockerfile multi-stage nonroot, .dockerignore, render.yaml sin secretos, deploy/neon/roles-template.sql, servicio otel-lgtm bajo perfil observability en docker-compose.yml y docs/DESPLIEGUE.md` |
| RF-7 | Integración PostgreSQL 17 + MinIO + OTLP/HTTP (`-race`) | `RF-7: Flujo extremo a extremo HTTP+Outbox+MCP exportando traces/metrics/logs OTLP sin PII ni secretos, operacion bajo SimpleProtocol, cero SQL en reposo, rate limit proxy Render y Cloudflare anti-spoofing, y perfil S3 Cloudflare R2 region=auto` |
| RF-8 | Build Docker + CI completo | `RF-8: Construccion docker build multi-stage nonroot con smoke test openapi/healthcheck, actualizacion .env.example/justfile/CI/README y verificacion en verde de just ci, just test-integration y just web-ci` |

## 10. Fuera de alcance y decisiones diferidas

- Despliegue del frontend `web/` en Cloudflare Pages y proxy Pages Functions `/api/*` (cookies *first-party*) → `SPEC-20`.
- Visor editorial completo, editor CodeMirror 6 y grafo `@xyflow/react` → `SPEC-18`, `SPEC-19`, `SPEC-20`.
- Pruebas de carga sintética `k6` o colector intermedio Grafana Alloy con *tail sampling* → opcional post-`v1.0`.
- Aprovisionamiento interactivo con credenciales personales de Render/Neon/R2/Grafana Cloud → checklist manual documentado en `docs/DESPLIEGUE.md` (sin dependencias externas en CI).

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión. *(Concreciones técnicas propuestas en esta spec para validación al aprobar: exportación OTLP desactivada por defecto cuando `OTEL_EXPORTER_OTLP_ENDPOINT` está vacía, subcomando `lexdagd healthcheck` para habilitar `HEALTHCHECK` en imagen distroless sin `curl`, precedencia `LEXDAG_LISTEN_ADDR > PORT > :8080`, rechazo fail-fast de DSN `-pooler.` sin `LEXDAG_DB_SIMPLE_PROTOCOL=true`, perfil Compose `observability` para `grafana/otel-lgtm` y despliegue real en cuentas cloud documentado como checklist manual en `docs/DESPLIEGUE.md`.)*

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-27 | Creación del borrador y pase a estado `En revisión` | Tarea `SPEC-17` del taskboard (inicio del hito `v1.0` — Observabilidad OTel y despliegue cloud) |
| 2026-12-27 | Aprobación humana directa y pase a estado `Aprobada` | Habilita inicio de `ENG-170..ENG-173` |
| 2026-12-27 | Implementación completa (`ENG-170..ENG-173`) y pase a estado `Implementada` | `internal/observability`, instrumentación OTel de baja cardinalidad, endurecimiento cloud (`PORT`, `-pooler.`, *cold start*, `healthcheck`), `Dockerfile` distroless `nonroot`, `render.yaml`, `deploy/neon/roles-template.sql`, `otel-lgtm`, `docs/DESPLIEGUE.md`, CI Docker, `just ci`/`just test-integration`/`just web-ci` en verde |
