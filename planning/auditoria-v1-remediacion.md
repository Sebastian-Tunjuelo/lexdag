# `lexdag` — Plan de Remediación de Auditoría Integral (`v1.0`)

> **Propósito.** Documento maestro y ejecutable para resolver en sesiones posteriores todos los hallazgos de la auditoría integral realizada el **2026-12-27** tras completar `SPEC-01..SPEC-20`. Cada ítem incluye archivos y líneas exactas, causa raíz, solución concreta, pruebas esperadas y comandos de verificación para que cualquier agente o colaborador pueda retomarlo sin releer conversaciones previas.
>
> **Regla SDD:** antes de modificar cualquier comportamiento cubierto por un ADR o decisión `D-01..D-18` (p. ej. `AUD-15` o `AUD-20`), validar primero las decisiones humanas de la §2 y actualizar `.agents/CONTEXT.md` si aplica.

---

## 1. Línea base verificada (2026-12-27)

Resultados reales ejecutados contra el código y entorno local (`PostgreSQL 17` en `:5434`, `MinIO` en `:9002`, `lexdagd` + `Vite` + Chromium):

| Verificación | Estado base | Notas relevantes |
| --- | --- | --- |
| `just check-spec` | PASS | 20/20 specs válidas |
| `just check-guardrails` | PASS | 0 violaciones |
| `just sqlc-vet` + `just lint` | PASS | 0 issues (`golangci-lint` v2 + `depguard`) |
| `just test` (`go test -race ./...`) | PASS | Todos los paquetes en verde |
| `just vuln` (`govulncheck ./...`) | PASS | 0 vulnerabilidades en Go |
| `just test-integration` | PASS | 13 paquetes con `-race` contra PG 17 + MinIO |
| `just eval-rag` (`--provider fake --check-thresholds`) | PASS | `Recall@8 = 1.000` en `dev`/`held_out`, `0` críticos `D-13` |
| `just bench` | PASS | Parse+Hash+Diff: `~10.3 ms` (1k) / `~103 ms` (10k); 3-Way Merge: `~3.8 ms` (1k) / `~51 ms` (10k) |
| `just web-ci` | PASS | 31/31 Vitest PASS, OpenAPI sin drift, chunk JS único `1,503.54 kB` (`486.58 kB` gzip) |
| `npm --prefix web audit` | ALERTA (solo dev) | 5 vulns en `devDependencies` (`tinypool`, `parse5`/`jsdom`, `@vitest/mocker`); **0 en runtime** |
| Playwright E2E (`web/e2e/lexdag-v1.spec.ts`) | PASS (4/4 en 14s) | Requirió contraseña sembrada por `seed_integration_test.go` (`AUD-22`) |
| Inspección visual en vivo (`127.0.0.1:5173`) | OK con bugs UI | 0 errores de consola, 100 % `200 OK` post-login; bugs visuales documentados en `AUD-14` y `AUD-15` |

---

## 2. Decisiones humanas pendientes antes de ejecutar ciertos ítems

Resolver estas 3 preguntas antes de abordar los ítems marcados con *(requiere confirmación)*:

1. **Renderizado de Markdown en el Visor Editorial (`AUD-15`):** por `D-14` (`web/` sin parser JS), las tablas Markdown (`| ... |`), enlaces inline (`[texto](#id)`) y código inline (`` `lexdag` ``) se muestran como texto plano literal. ¿Se mantiene como texto canónico en `v1.0` o se extiende `POST /api/v1/parse` en Go para emitir bloques estructurados seguros (tablas, enlaces internos, código inline)?
2. **Decimales ISO-4217 de `CLP` (`AUD-20`):** *(Resuelto el 2026-12-28: se corrigió a `0` decimales en `terms.go`, `dag_test.go` y `SPEC-03`.)*
3. **Retiro del directorio `spike/` (`AUD-23`):** *(Resuelto el 2026-12-28: se eliminó `spike/` y se limpiaron sus enlaces/menciones obsoletas.)*

---

## 3. Protocolo de ejecución por sesión

Para trabajar cualquier sesión de este plan:

1. Elegir una sesión completa de la §4 (o un subconjunto explícito) y marcar los ítems en curso.
2. Escribir o ajustar pruebas primero (TDD) reproduciendo cada hallazgo antes de aplicar el parche.
3. Si se tocan consultas SQL, regenerar con `just sqlc-gen` y validar con `just sqlc-vet`.
4. Si se tocan rutas/esquemas HTTP en `internal/httpapi`, regenerar OpenAPI y tipos con `just web-gen-api`.
5. Al cerrar cada sesión, correr las compuertas correspondientes (`just ci`, `just web-ci`, `just test-integration`, `just web-e2e`) y marcar `[x]` en la §4 y en la matriz de la §5.

---

## 4. Plan de Remediación por Sesiones

---

### Sesión 1 — P0: Seguridad Backend, MCP y Concurrencia Crítica

> **Objetivo:** cerrar vulnerabilidades de seguridad de severidad Alta/Media en la API Go y MCP, blindar el logging anti-PII y corregir condiciones de carrera en PRs y `apiclient`.

#### [x] `AUD-01` [Alto] Bypass de rate limit y DoS cross-tenant por parámetros de ruta sin normalizar
- **Archivos:**
  - `internal/httpapi/handlers_search.go:43`
  - `internal/httpapi/handlers_prs.go:161`
  - `internal/httpapi/ratelimit.go:49-65`
- **Causa raíz:** `humaSearchRateLimit` y `humaChecksRetryRateLimit` construyen la clave de bucket con `ctx.Param("orgId")` y `ctx.Param("prId")` crudos sin validar ni canonizar UUID. Variar mayúsculas/llaves/`urn:uuid:` evade el límite (habilitando llamadas ilimitadas a Gemini) y enviar 10,000 `prId` aleatorios llena el mapa global (`maxEntries = 10000`, fail-closed) provocando **DoS cross-tenant**.
- **Solución:**
  1. Obtener `orgCtx.OrganizationID.String()` desde `OrgContextFromContext(ctx.Context())` en ambos middlewares.
  2. En `humaChecksRetryRateLimit`, validar/canonizar `prId` con `uuid.Parse` antes de consultar el limiter, o eliminar `prId` de la clave del bucket y limitar por `"checks-retry:" + orgID + ":" + actorKey` para impedir cardinalidad controlada por el atacante.
  3. (Defensa adicional en `ratelimit.go`): evaluar eviction LRU/expirados antes de rechazar cuando `len(entries) >= maxEntries`, evitando bloqueo global indefinido hasta que expiren entradas.
- **Pruebas:** tests unitarios en `internal/httpapi` verificando que variantes de formato UUID comparten bucket y que `prId` aleatorios no saturan `checksRetryLimiter` para otra organización.

#### [x] `AUD-02` [Medio] Spoofing de IP cuando hay múltiples cabeceras `X-Forwarded-For`
- **Archivo:** `internal/httpapi/ip.go:39-53`
- **Causa raíz:** `r.Header.Get("X-Forwarded-For")` en Go solo devuelve la **primera** cabecera. Si el atacante envía un `X-Forwarded-For` falsificado y el proxy añade una segunda cabecera en vez de concatenarla con coma, `ResolveClientIP` ignora la cabecera real del proxy y permite evadir el rate limit por IP en `/api/v1/auth/login` e invitaciones.
- **Solución:** reemplazar `r.Header.Get("X-Forwarded-For")` por `strings.Join(r.Header.Values("X-Forwarded-For"), ",")` antes de hacer `strings.Split(..., ",")` y contar `TrustedHops` desde la derecha.
- **Pruebas:** agregar caso en `internal/httpapi/httpapi_unit_test.go` con múltiples entradas `r.Header.Add("X-Forwarded-For", ...)`.

#### [x] `AUD-03` [Medio] Campos controlados por usuarios/documentos sin envolver en MCP (*indirect prompt injection*)
- **Archivos:**
  - `internal/mcpserver/tools.go:398-404` (`get_clause`: `Blame[i].Message`)
  - `internal/mcpserver/tools.go:425-437` (`get_pr_status`: `PR.Title`, `PR.Description`, `Citations[i].EvidenceTitle`, `Citations[i].Note`, `Checks[i].Summary`)
  - `internal/mcpserver/resources.go:129-145` (`tree`: `Documents[i].Title`)
  - `internal/mcpserver/resources.go:88-115, 165` *(Info: doble `url.PathUnescape`)*
- **Causa raíz:** esos campos contienen texto de usuario o frontmatter contractual y se serializan sin `WrapUntrustedContractData`. Adicionalmente, `readTemplateResource` hace `url.PathUnescape` sobre segmentos ya decodificados por `url.Parse`.
- **Solución:**
  1. Envolver con `WrapUntrustedContractData` todos los campos listados arriba.
  2. Separar segmentos desde `u.EscapedPath()` y hacer un único `url.PathUnescape` por segmento.
- **Pruebas:** ampliar `internal/mcpserver/mcpserver_test.go` verificando delimitadores `<untrusted_contract_data>` en todos esos campos y secuencias `%25` en URIs de recursos.

#### [x] `AUD-04` [Medio] Flood no autenticado contra PostgreSQL antes de aplicar rate limit
- **Archivos:**
  - `internal/httpapi/middleware.go:240-315`
  - `internal/httpapi/mcp.go:18-62`
- **Causa raíz:** `RequireAuth`, `HumaRequireAuth` y `RequireMCPAgentAuth` consultan `GetPATByTokenHash` / `GetSessionByTokenHash` en PostgreSQL antes de pasar por ningún rate limiter, permitiendo que ráfagas no autenticadas con tokens aleatorios despierten Neon o saturen el pool sin recibir `429`.
- **Solución:** aplicar un rate limiter por IP previo (o un limiter dedicado para fallos `401` / pre-auth con techo holgado para tráfico legítimo, ej. 120 req/min por IP en rutas autenticadas y 60 req/min en `/mcp` para fallos de auth).
- **Pruebas:** test verificando que una ráfaga de tokens inválidos desde la misma IP recibe `429 TOO_MANY_REQUESTS` sin seguir golpeando BD.

#### [x] `AUD-05` [Medio] `slog.Default()` y logger de arranque omiten `SanitizeAttr` y exportación OTLP
- **Archivos:**
  - `cmd/lexdagd/server.go:97-99`
  - `cmd/lexdagd/main.go:24, 63, 68`
  - `internal/auth/service.go:1090`
  - `internal/pr/helpers.go:131`
  - `internal/repo/service.go:205`
- **Causa raíz:** `server.go` construye `observability.NewLogger(...)` pero no llama `slog.SetDefault(logger)`; los servicios que usan `slog.Default()` / `slog.Error()` pierden la redacción anti-PII y la correlación de trazas OTel. En `main.go:24`, el handler inicial no usa `SanitizeAttr` y puede imprimir errores de `pgxpool` con credenciales del DSN.
- **Solución:**
  1. Llamar `slog.SetDefault(logger)` tras inicializar `observability.NewLogger` en `cmd/lexdagd/server.go` (y opcionalmente inyectar `*slog.Logger` en los servicios).
  2. Inicializar el logger de `cmd/lexdagd/main.go` usando `observability.NewLogger(os.Stderr, slog.LevelInfo, nil)` y redactar/sanitizar mensajes de error de conexión BD antes de loguearlos.
- **Pruebas:** test verificando que errores emitidos vía `slog.Default()` aplican `SanitizeAttr` y no filtran `password=` ni DSNs.

#### [x] `AUD-06` [Bajo] Endurecimiento de defaults de arranque y scopes de revocación/listado de PATs y claves
- **Archivos:**
  - `cmd/lexdagd/config.go:205, 265-271`
  - `internal/httpapi/handlers_pats.go:88-145`
  - `internal/httpapi/handlers_keys.go:112-141`
- **Causa raíz:**
  1. `LEXDAG_AI_PROVIDER` cae silenciosamente a `"fake"` si no está definido (riesgo de desplegar producción con el fake de CI).
  2. `LEXDAG_ENABLE_DOCS` tiene default `true` (expone `/docs` y `/openapi.json` si no se desactiva).
  3. `DELETE /api/v1/orgs/{orgId}/pats/{patId}` y `POST /api/v1/orgs/{orgId}/keys/{keyId}/revoke` permiten ejecución con un `pat_personal` solo lectura (`repo:read`); `GET /api/v1/orgs/{orgId}/pats` permite a `pat_agent` listar metadatos de los PATs del usuario.
- **Solución:**
  1. Hacer `LEXDAG_AI_PROVIDER` obligatorio en `LoadConfig` (fail-fast si viene vacío, actualizando tests/CI/`.env.example` donde falte).
  2. Evaluar cambiar el default de `LEXDAG_ENABLE_DOCS` a `false` (manteniéndolo `true` en `.env.example` para dev local).
  3. Exigir `WithRequireHumanSession()` en `DELETE /pats/{patId}` y `GET /pats` (o bloquear `pat_agent` en `GET /pats`), y exigir `ScopeRepoWrite` o sesión humana en `POST /keys/{keyId}/revoke`.
- **Pruebas:** actualizar tests de `cmd/lexdagd/server_test.go`, `internal/httpapi/integration_test.go` y `repo_integration_test.go`.

#### [x] `AUD-07` [Medio] Bloqueo `FOR UPDATE` faltante en `CreateReview`, `AddCitation`, `DeleteCitation` y TOCTOU en `pr.Service.Create`
- **Archivo:** `internal/pr/service.go:108-205, 651-698, 748-785, 977-1024`
- **Causa raíz:** bajo `READ COMMITTED`, `CreateReview` no relee ni bloquea `pull_requests` dentro de la TX de escritura, y `AddCitation`/`DeleteCitation` usan `SELECT` sin `FOR UPDATE`, permitiendo mutar un PR que se fusionó o cerró concurrentemente. En `pr.Service.Create`, `sourceBranch` puede moverse o borrarse entre la lectura inicial y el `INSERT`.
- **Solución:**
  1. En `CreateReview`, `AddCitation` y `DeleteCitation`, llamar `GetPullRequestByOrgRepoAndIDForUpdate` al inicio de la TX y devolver `409 CONFLICT` si `pr.Status != StatusOpen`.
  2. En `pr.Service.Create`, tras `LockRepositoryForUpdate`, revalidar `GetBranch(sourceBranch)` y verificar que `HeadCommitHash == sourceHead` (devolviendo `409 NON_FAST_FORWARD` si cambió).
- **Pruebas:** tests de concurrencia con `-race` en `internal/httpapi/pr_integration_test.go` (carrera `Merge` vs `CreateReview`/`AddCitation`).

#### [x] `AUD-08` [Medio] Carrera de cierre de archivo y posible fuga de goroutine en `apiclient.UploadEvidenceFile`
- **Archivo:** `internal/apiclient/methods.go:252-312`
- **Causa raíz:** si `http.NewRequestWithContext` o `httpClient.Do` retornan error antes de consumir `io.PipeReader`, `defer f.Close()` cierra `f` mientras la goroutine de copia multipart sigue leyendo de `f` (race condition) o queda bloqueada escribiendo en `pw`.
- **Solución:** asegurar `defer pr.Close()` y un canal `done := make(chan struct{})` cerrado por la goroutine; garantizar orden de `defer` tal que `pr.Close()` y `<-done` ejecuten **antes** que `f.Close()`.
- **Pruebas:** test con `-race` en `internal/apiclient/client_test.go` usando un `RoundTripper` que falla inmediatamente sin leer `req.Body`.

**Verificación de cierre de Sesión 1:**
```powershell
just check-guardrails
just lint
just test
just test-integration
```

---

### Sesión 2 — P0/P1: Seguridad Frontend/Proxy, Estado React y UI/UX en Vivo

> **Objetivo:** endurecer las cabeceras de seguridad y el proxy de Cloudflare Pages, corregir fugas de caché/estado en `web/` y resolver los bugs visuales y de accesibilidad detectados en el navegador.

#### [x] `AUD-09` [Alto] Añadir `Content-Security-Policy` (CSP) y `Strict-Transport-Security` (HSTS)
- **Archivo:** `web/public/_headers:1-5`
- **Causa raíz:** la UI web es la superficie exclusiva HITL con cookies `HttpOnly` y actualmente no declara CSP ni HSTS.
- **Solución:** añadir en `web/public/_headers`:
  ```text
  Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'
  Strict-Transport-Security: max-age=31536000; includeSubDomains
  ```
- **Pruebas:** verificar en `web/src/__tests__/spec20-dag-and-proxy.test.tsx` que `_headers` contiene CSP y HSTS, y comprobar en navegador real que CodeMirror 6, `@xyflow/react` y `@fontsource-variable/*` cargan sin violaciones CSP en consola.

#### [x] `AUD-10` [Medio] Timeout upstream y `nosniff` en proxy Cloudflare Pages Functions
- **Archivo:** `web/functions/_lib/proxy.ts:20-38, 177-189`
- **Causa raíz:** `fetchImpl` carece de timeout (en *cold starts* o cuelgues de Render el Function cuelga hasta 524 sin RFC 9457) y `problemResponse()` no incluye `X-Content-Type-Options: nosniff` (las reglas de `_headers` no se aplican a Functions).
- **Solución:**
  1. Agregar `X-Content-Type-Options: nosniff` en `problemResponse()`.
  2. Componer un `AbortSignal` con timeout (p. ej. `25_000 ms`, configurable vía parámetro opcional para tests) y devolver RFC 9457 `504 GATEWAY_TIMEOUT` si se dispara timeout.
- **Pruebas:** añadir caso de timeout y validación de `X-Content-Type-Options: nosniff` en `web/src/__tests__/spec20-dag-and-proxy.test.tsx`.

#### [x] `AUD-11` [Medio] Purga incompleta de caché cross-tenant y grafo DAG desactualizado tras commits
- **Archivos:**
  - `web/src/App.tsx:21-36` (`ORG_SCOPED_QUERY_KEYS`)
  - `web/src/pages/DocumentViewerPage.tsx:244`
  - `web/src/pages/NewDocumentPage.tsx:108`
  - `web/src/pages/RulesViewerPage.tsx:148`
  - `web/src/pages/PRConflictsPage.tsx:238`
  - `web/src/pages/DagGraphPage.tsx:76`
- **Causa raíz:** `ORG_SCOPED_QUERY_KEYS` omite `"evidence"` y `"dag-commits"`, reteniendo caché de otra organización al cambiar en `TopBar`. Además, las mutaciones de commit/resolución invalidan `["commits", orgId, repoId]` pero no `["dag-commits", orgId, repoId]`.
- **Solución:** añadir `"evidence"` y `"dag-commits"` a `ORG_SCOPED_QUERY_KEYS` (o unificar el prefijo de `DagGraphPage` a `["commits", orgId, repoId, "dag", branch ?? "all"]` para que todas las invalidaciones de `["commits", orgId, repoId]` lo cubran automáticamente).
- **Pruebas:** test Vitest verificando limpieza de `"evidence"` y `"dag-commits"` al cambiar de organización.

#### [x] `AUD-12` [Medio] Estado residual en CodeMirror 6 (`Ctrl+Z` entre docs) y `PRConflictsPage`
- **Archivos:**
  - `web/src/pages/DocumentViewerPage.tsx:480-485`
  - `web/src/components/CodeMirrorEditor.tsx:129-175`
  - `web/src/pages/PRConflictsPage.tsx:78-86`
  - `web/src/router.tsx:557`
- **Causa raíz:** `<MarkdownSplitEditor>` sin `key={docIdentity}` reutiliza la misma instancia de `EditorView` al cambiar de documento en modo edición (permitiendo deshacer con `Ctrl+Z` hacia el documento anterior y conservando `ariaLabel`/`formatNotice`). `PRConflictsPage` no reinicia su estado local al cambiar `prId`.
- **Solución:** pasar `key={docIdentity}` a `<MarkdownSplitEditor>` y `key={`${orgId}:${repoId}:${prId}`}` (o `useEffect` de reset) en `PRConflictsPage`.
- **Pruebas:** tests Vitest cambiando documento en modo edición y cambiando `prId` en `PRConflictsPage`.

#### [x] `AUD-13` [Medio] Polling sin backoff/corte en `PRDetailView` y `setTimeout` sin limpiar en `CopyButton`
- **Archivos:**
  - `web/src/components/PRDetailView.tsx:128-132`
  - `web/src/components/CopyButton.tsx:22`
- **Causa raíz:** `refetchInterval` en `PRDetailView` consulta cada 5 s indefinidamente incluso cuando el servidor falla (`500`/`503`) o un check queda atascado; `CopyButton` no limpia su `setTimeout` al desmontar o hacer clic rápido.
- **Solución:**
  1. En `PRDetailView`, detener polling si `query.state.fetchFailureCount >= 3`, aplicar backoff progresivo (`5s -> 10s -> 20s`) y un límite máximo de intentos con aviso para recargar manualmente.
  2. En `CopyButton`, guardar el timer ID en `useRef` y limpiarlo en re-clic y `useEffect` cleanup.
- **Pruebas:** test Vitest simulando error consecutivo en polling de `PRDetailView`.

#### [x] `AUD-14` [Medio / UI] Correcciones visuales, contraste AA y consistencia 100 % español (hallazgos de navegador en vivo)
- **Archivos:**
  - `web/src/pages/DagGraphPage.tsx:287-318` (y CSS de controles ReactFlow en `web/src/styles/`)
  - `web/src/components/TopBar.tsx`
  - `web/src/pages/EvidencePage.tsx`
  - `web/src/pages/SearchClausesPage.tsx:251`
  - `web/src/components/PRDetailView.tsx:419, 425`
  - `web/src/components/PRGovernanceTab.tsx:161`
- **Problemas observados en Chromium (`1280×900` y `1015×938`):**
  1. **Contraste AA en `DagGraphPage`:** los botones `<Controls>` de ReactFlow usan iconos oscuros sobre fondo oscuro (`slate-950`), quedando casi invisibles. Estilizar botones de control con fondo claro/borde definido y color de icono alto contraste (`>= 4.5:1`), y pasar `aria-label` en español.
  2. **Viewport y solapamiento en `DagGraphPage`:** al cargar o cambiar el filtro de rama (`#dag-branch-filter`), el nodo más a la derecha se recorta y se solapa con `<MiniMap>`. Re-ejecutar `fitView({ padding: 0.25 })` al cambiar `branch`/`layout.nodes.length` (vía componente hijo con `useReactFlow()` o `key={branch ?? "all"}`) y reservar margen inferior/derecho para el minimapa.
  3. **Recorte en `<select>` de `TopBar` y `DagGraphPage`:** textos largos saltan a 2 líneas dentro de `<select>` de `32px` y se recortan. Aplicar `truncate` / `whitespace-nowrap` / `leading-normal` y ancho mínimo/máximo adecuado (`min-w-0 max-w-...`).
  4. **Columna `Fecha` en `EvidencePage`:** añadir `whitespace-nowrap` para evitar el salto huérfano `p.` / `m.`.
  5. **Consistencia 100 % español:** reemplazar `Score` por `Puntaje`, añadir glosa en español junto a `ours`/`theirs` en `PRDetailView`, traducir `aria-label` de ReactFlow (`Acercar`, `Alejar`, `Ajustar vista`, `Minimapa`) y suavizar etiquetas técnicas crudas visibles al usuario final (`Aprobador`, `Propietario`, `Atribución`, etc.).
- **Pruebas:** `just web-ci` + `just web-e2e` + inspección visual rápida en navegador (`1280×900` y `1024×768`).

#### [x] `AUD-15` [Decisión humana] Renderizado estructurado de Markdown en Visor Editorial *(resuelto con Opción B: documentado en `README.md` y `SPEC-18`)*
- **Archivos (si se aprueba extender Go `/parse`):** `internal/domain/clause/`, `internal/httpapi/handlers_parse.go`, `web/src/pages/DocumentViewerPage.tsx`
- **Problema:** tablas Markdown (`| Nivel | ... |`), enlaces inline (`[Tabla](#tabla-terminos-clave)`) y código inline (`` `lexdag` ``) se muestran como sintaxis Markdown cruda en el visor.
- **Opciones:**
  - **Opción A (recomendada si se prioriza UX editorial `v1.0`):** emitir desde `goldmark` en Go un AST de bloques seguros (`paragraph`, `table`, `list`, `code_block`, `inline_link`, `inline_code`, `strong`, `em`) en `POST /api/v1/parse` y renderizarlo con componentes React puros (mantiene 100 % la regla `D-14` de cero parsers Markdown en JS y cero `dangerouslySetInnerHTML`).
  - **Opción B:** documentar explícitamente en `README.md` y `SPEC-18` que el visor muestra texto canónico plano sin formateo de tablas/enlaces inline en `v1.0`.

**Verificación de cierre de Sesión 2:**
```powershell
just web-ci
just web-e2e
```

---

### Sesión 3 — P1: Optimización de Rendimiento (Backend RAG/Repo/PR y Bundle Web)

> **Objetivo:** reducir latencia y round-trips SQL/HTTP críticos para Neon Free y Render Free, y dividir el bundle monolítico de `web/`.

#### [x] `AUD-16` [Medio] Eliminar llamadas seriales a `EmbedTexts` en snapshots ya indexados y N+1 `INSERT` en RAG
- **Archivos:**
  - `internal/rag/retriever.go:201-214`
  - `internal/rag/index.go:125-177`
  - `internal/storage/postgres/queries/embeddings.sql`
- **Causa raíz:**
  1. `ensureIndexedWithVectors` solo rellena `cachedVecs` para chunks recién insertados; si las cláusulas ya existían en `embeddings` (p. ej. `checks/retry` o `eval-rag`), `RetrieveForClause` llama a `EmbedTexts` 1 vez por cláusula en serie (hasta 25 llamadas HTTP secuenciales a Gemini).
  2. `InsertEmbeddingChunk` se ejecuta en un bucle `for` dentro de TX 2 (200 round-trips SQL sobre Neon para 200 chunks).
- **Solución:**
  1. Al verificar chunks existentes, leer o reutilizar el vector ya almacenado para `(clause_hash, chunk_index = 0)` (o hacer un único `EmbedTexts` en lote para todas las cláusulas faltantes antes del bucle de recuperación).
  2. Reemplazar el bucle de `InsertEmbeddingChunk` por una consulta masiva `INSERT INTO embeddings (...) SELECT ... FROM UNNEST(...) ON CONFLICT DO NOTHING` compatible con `SimpleProtocol`.
- **Pruebas:** `just sqlc-gen`, `just sqlc-vet`, `go test -race ./internal/rag/...` y `just eval-rag` verificando reducción de `Llamadas Embed` y latencia de indexación.

#### [x] `AUD-17` [Medio] Eliminar consultas N+1 y decodificación JSON dentro de TX abierta en `repo` y `pr`
- **Archivos:**
  - `internal/repo/service.go:354-366` (`ListRepositories`: N llamadas a `GetBranch`)
  - `internal/repo/commits.go:884-907` (`ListCommits`: hasta 100 `GetCommit` secuenciales + ordenación BFS en DAG con merges)
  - `internal/repo/blame.go:318-344` (`GetDocumentBlame`: decodifica `clauses_json` de todo el historial dentro de `WithTenantTx`)
  - `internal/pr/helpers.go:536-559` (`resolveReviewerRoles`: N llamadas a `GetMembership` + repite query si el miembro fue removido)
- **Solución:**
  1. `ListRepositories`: consulta SQL con `LEFT JOIN branches` sobre `(organization_id, repo_id, name = default_branch)`.
  2. `ListCommits` con `filter.Branch != ""`: usar CTE recursivo `WITH RECURSIVE ancestors ... ORDER BY server_received_at DESC, commit_hash ASC LIMIT $limit` (elimina el N+1 y garantiza ordenación correcta en DAGs con merges profundos).
  3. `GetDocumentBlame`: cerrar `WithTenantTx` inmediatamente tras las lecturas SQL y ejecutar el `json.Unmarshal` + cálculo de blame en memoria fuera de la transacción.
  4. `resolveReviewerRoles`: consulta batch `WHERE organization_id = $1 AND user_id = ANY($2::uuid[])` o como mínimo mapa `checked` para no repetir lecturas fallidas.
- **Pruebas:** `just sqlc-gen`, `just sqlc-vet` y `just test-integration` (incluyendo test de `ListCommits` en DAG con merge y ramas de distinta profundidad).

#### [x] `AUD-18` [Bajo] Cachear instrumentos OpenTelemetry en hot paths
- **Archivos:**
  - `internal/outbox/worker.go:480-496`
  - `internal/pr/sync_merge.go:30-34`
  - `internal/rag/search.go:346-348`
  - `internal/ai/telemetry.go:30-59`
- **Causa raíz:** los métodos resuelven `Meter(...).Int64Counter(...)` / `Float64Histogram(...)` en cada operación en vez de inicializarlos una vez.
- **Solución:** almacenar los instrumentos en el struct del servicio/worker al construirlo (preservando soporte a reemplazo del provider en tests si hace falta mediante opción o helper).

#### [x] `AUD-19` [Medio] Code-splitting por ruta en `web/` (bundle actual `1.50 MB`)
- **Archivos:** `web/src/router.tsx`, `web/vite.config.ts`
- **Causa raíz:** `CodeMirror 6` (`@codemirror/*`) y `@xyflow/react` se empaquetan de forma síncrona en `dist/assets/index-*.js` (`1,503.54 kB`), penalizando el tiempo de carga inicial en Login y Visor Editorial.
- **Solución:** cargar de forma diferida (`React.lazy` + `Suspense` con fallback accesible *Warm Paper*) `DagGraphPage`, `PRConflictsPage` y `MarkdownSplitEditor`, y/o configurar `build.rollupOptions.output.manualChunks` en `web/vite.config.ts`.
- **Pruebas:** `just web-ci` verificando que el chunk principal cae por debajo de `500 kB` (desaparece el warning de Vite) y `just web-e2e` en verde.

**Verificación de cierre de Sesión 3:**
```powershell
just ci
just test-integration
just eval-rag
just bench
just web-ci
```

---

### Sesión 4 — P2: Higiene de Dominio, CI/DX, Limpieza y Release `v1.0.0`

> **Objetivo:** alinear versiones a `1.0.0`, cerrar brechas de CI/reproducibilidad, actualizar `devDependencies` vulnerables, retirar código muerto y dejar listo el chequeo real de producción.

#### [x] `AUD-20` [Bajo] Ajustes menores de dominio y `outbox`
- **Archivos:**
  - `internal/domain/clause/format.go:103-112` — quitar hashes ATX de cierre antes de concatenar `{#id}` (`## 1. Objeto ##` -> `## 1. Objeto {#objeto}`).
  - `internal/domain/dag/terms.go:35` — cambiar `"CLP": 2` a `"CLP": 0` *(solo tras confirmar §2.2)*.
  - `internal/outbox/worker.go:124-126` — permitir desactivar jitter explícitamente (`DisableJitter bool` o `*float64`).
- **Pruebas:** unit tests + `rapid` en `clause`, `dag` y `outbox`.

#### [x] `AUD-21` [Alto / Release] Alinear cadenas de versión a `1.0.0`
- **Archivos:**
  - `cmd/lexdagd/main.go:13` (`0.4.0-dev` -> `1.0.0-dev` / inyectable por `-ldflags`)
  - `cmd/lexdag/main.go:9` (`0.3.0-dev` -> `1.0.0-dev`)
  - `internal/apiclient/client.go:18` (`lexdag-cli/0.2` -> derivado de versión CLI o `lexdag-cli/1.0`)
  - `Dockerfile:13` (`ARG LEXDAG_VERSION=1.0.0`)
  - `web/package.json:4` (`"version": "1.0.0"`) y `web/package-lock.json`

#### [x] `AUD-22` [Medio] Fortalecer CI, reproducibilidad Docker, `npm audit` y DX local
- **Archivos:**
  - `.github/workflows/ci.yml:87, 105, 112-151, 212`
  - `docker-compose.yml:20`
  - `Dockerfile:3, 20`
  - `justfile:10, 62-72`
  - `internal/seed/seed_integration_test.go:99-102`
  - `web/package.json` (`vitest`, `jsdom`)
- **Acciones:**
  1. En `ci.yml` (`web` job): verificar drift de `web/src/lib/api/schema.d.ts` (no solo `openapi.json`) y añadir `npm --prefix web audit --omit=dev --audit-level=high` (y actualizar `vitest`/`jsdom` para resolver las 5 vulnerabilidades de dev).
  2. En `ci.yml` (`integration-postgres`): incluir `./internal/mcpserver/...` (o ejecutar `./internal/... ./cmd/lexdagd/...`) y añadir paso `go run ./cmd/lexdagd eval-rag --provider fake --check-thresholds`.
  3. Fijar versión/digest de `pgsty/minio` en `docker-compose.yml` y `ci.yml`, y digests `@sha256:...` en `Dockerfile`.
  4. Corregir bucket por defecto de `just seed` a `lexdag-evidence-dev` para coincidir con `.env.example` (manteniendo `lexdag-evidence-test` solo en `test-integration`).
  5. Evitar que `seed_integration_test.go` contamine la contraseña de `acme-legal-demo` usada por `just seed` local (usar la contraseña por defecto `LexdagDemo2026!` en el test o limpiar/advertir cuando `lexdagd seed` encuentra usuarios ya existentes con otro hash).

#### [x] `AUD-23` [Bajo] Limpieza de código muerto, `spike/` y actualización documental
- **Archivos:**
  - Revisar y eliminar o integrar símbolos no usados reportados por `go tool -modfile tools.mod deadcode ./...`:
    - `internal/httpapi/middleware.go:158` (`RateLimitByIP`)
    - `internal/httpapi/middleware.go:268` (`OptionalAuth`)
    - `internal/pr/outbox_rag.go:48` (`NoopRAGAnalyzer.Analyze`)
    - `internal/observability/provider.go:186, 215` (`Provider.Enabled`, `Provider.ForceFlush`)
  - Retirar `spike/` *(tras confirmar §2.3)*.
  - Actualizar `SECURITY.md` (documentar frontera Cloudflare Pages Functions, `X-LexDAG-Proxy-Secret`, exclusión de `/mcp` en Pages y CSRF `X-LexDAG-CSRF: 1`).
  - Actualizar `planning/pbp-development.md` (reflejar `v0.1..v1.0` completados en consonancia con `README.md` y `.agents/CONTEXT.md`).

#### [x] `AUD-24` [Pre-release] Validación real fuera de entorno offline *(resuelto el 2026-12-30)*
- **Evidencia verificada:**
  1. `lexdagd eval-rag --provider gemini --check-thresholds` (`gemini-3.5-flash-lite` + `gemini-embedding-001`) ejecutado contra Neon Free (`-pooler.` + `SimpleProtocol`): **PASS** en todas las compuertas de no-regresión; reporte archivado en [`planning/eval-rag-gemini-v1.md`](./eval-rag-gemini-v1.md) (`Recall@8 = 1.000`, `MRR = 1.000`, `FPR = 0.000`, `0` críticos `D-13`, y en `stress` 30 docs: **93.5 %** ahorro de tokens LLM In vs. `full_context` con Recall `0.952` vs. `0.619`).
  2. Despliegue completo en producción verificado extremo a extremo:
     - **Cloudflare Pages (+ Functions):** `https://lexdag.pages.dev` (`CSP`, `HSTS`, `nosniff`, `DENY`, `/healthz` `200`, `/api/mcp` `404 RESOURCE_NOT_FOUND`, cookies `HttpOnly; Secure; SameSite=Lax` *host-only* sin `Domain=`).
     - **Render Free (Docker non-root):** `https://lexdagd.onrender.com` (`/healthz` `200`, `/docs` `404`).
     - **Neon Free (PG 17 + `pgvector`):** `dawn-king-94676247` (`-pooler.` + `SimpleProtocol`, 13 migraciones `goose`, roles sin `SUPERUSER`/`BYPASSRLS`).
     - **Cloudflare R2:** `lexdag-evidence-prod` (`Content-Disposition: attachment` + SHA-256 verificado).
     - **Ciclo HITL real:** login `editor` → PR `propuesta-sla-2026 → main` → check RAG asíncrono Gemini real `passed` → 4 citas Gate 1 con evidencia R2 → login `approver` → aprobación (`201`) → fusión CAS (`200`, `merge_commit=19c77185b7cf...`, `gate_attestation=d508bf970111...`) → verificación Ed25519 (`valid: true`, `documents_verified: 4`).

---

## 5. Matriz de Seguimiento Rápido

| ID | Severidad | Sesión | Área | Estado |
| --- | --- | --- | --- | --- |
| `AUD-01` | Alto | Sesión 1 | Seguridad / Rate Limit DoS | Resuelto |
| `AUD-02` | Medio | Sesión 1 | Seguridad / `X-Forwarded-For` | Resuelto |
| `AUD-03` | Medio | Sesión 1 | Seguridad / MCP Prompt Injection | Resuelto |
| `AUD-04` | Medio | Sesión 1 | Seguridad / Pre-auth DB Flood | Resuelto |
| `AUD-05` | Medio | Sesión 1 | Observabilidad / PII `slog.Default` | Resuelto |
| `AUD-06` | Bajo | Sesión 1 | Seguridad / Config y Scopes PAT/Keys | Resuelto |
| `AUD-07` | Medio | Sesión 1 | Concurrencia / `FOR UPDATE` en PR | Resuelto |
| `AUD-08` | Medio | Sesión 1 | Concurrencia / `apiclient` Pipe Race | Resuelto |
| `AUD-09` | Alto | Sesión 2 | Seguridad Web / CSP y HSTS | Resuelto |
| `AUD-10` | Medio | Sesión 2 | Proxy CF / Timeout y `nosniff` | Resuelto |
| `AUD-11` | Medio | Sesión 2 | Frontend / Caché Cross-Tenant y DAG | Resuelto |
| `AUD-12` | Medio | Sesión 2 | Frontend / CodeMirror y `PRConflictsPage` | Resuelto |
| `AUD-13` | Medio | Sesión 2 | Frontend / Polling y `CopyButton` | Resuelto |
| `AUD-14` | Medio | Sesión 2 | UI/UX / Contraste DAG, `TopBar`, ES | Resuelto |
| `AUD-15` | Decisión | Sesión 2 | UX / Render Markdown en Visor | Resuelto (Opción B) |
| `AUD-16` | Medio | Sesión 3 | Rendimiento / RAG Embeds y Bulk Insert | Resuelto |
| `AUD-17` | Medio | Sesión 3 | Rendimiento / N+1 SQL y Blame TX | Resuelto |
| `AUD-18` | Bajo | Sesión 3 | Rendimiento / Instrumentos OTel | Resuelto |
| `AUD-19` | Medio | Sesión 3 | Rendimiento / Code-Splitting `web/` | Resuelto |
| `AUD-20` | Bajo | Sesión 4 | Dominio / `FormatIDs`, `CLP`, Outbox | Resuelto |
| `AUD-21` | Alto | Sesión 4 | Release / Alineación Versiones `1.0.0` | Resuelto |
| `AUD-22` | Medio | Sesión 4 | CI / Docker / `npm audit` / DX Seed | Resuelto |
| `AUD-23` | Bajo | Sesión 4 | Higiene / `deadcode`, `spike/`, Docs | Resuelto |
| `AUD-24` | Pre-release | Sesión 4 | Cloud / Eval Gemini + Smoke Prod | Resuelto |
