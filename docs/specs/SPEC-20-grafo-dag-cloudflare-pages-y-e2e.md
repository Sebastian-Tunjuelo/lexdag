# SPEC-20 — Grafo Interactivo Merkle DAG (`@xyflow/react`), Despliegue Cloudflare Pages (+ Functions) y Suite E2E Playwright

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 20 — Hito `v1.0` (Grafo `@xyflow/react`, Cloudflare Pages + Functions y E2E Playwright) |
| Tareas | ENG-200, ENG-201, ENG-202, ENG-203 |
| Referencias | `.agents/CONTEXT.md` §2.3, §2.4, §4, §5, §6, §7, §9 (`D-02`, `D-04`, `D-05`, `D-10`, `D-14`, `D-17`), §11 · `GLOSSARY.md` · `SECURITY.md` · `docs/ARQUITECTURA.md` §1, §4, §6, §7 · `docs/DESPLIEGUE.md` §3, §4 · `ADR-0001` · `ADR-0003` · `ADR-0004` · `SPEC-12` · `SPEC-17` · `SPEC-18` · `SPEC-19` |
| Aprobada por / fecha | Líder humano / 2026-12-27 |

## 1. Contexto y objetivo

Con [`SPEC-17`](./SPEC-17-observabilidad-otel-y-despliegue-cloud.md), [`SPEC-18`](./SPEC-18-visor-editorial-warm-paper-e-historial.md) y [`SPEC-19`](./SPEC-19-editor-codemirror-y-resolucion-conflictos.md), `lexdag` dispone de backend endurecido para Render Free + Neon Free + Cloudflare R2 con observabilidad OpenTelemetry, visor editorial completo *Warm Paper*, editor CodeMirror 6 conectado a `POST /api/v1/parse` y `POST /api/v1/format`, gestión de evidencias/citas y resolutor visual de conflictos 3-way merge.

Para cerrar el hito `v1.0` conforme a [`planning/pbp-development.md`](../../planning/pbp-development.md) §2 y §4, restan tres capacidades complementarias sin modificar el backend REST de `lexdagd` ni el esquema `openapi.json`:

1. **Grafo interactivo Merkle DAG (`@xyflow/react`):** la vista de historial de `SPEC-18` muestra una lista cronológica acotada a una sola rama. Un revisor legal o de compliance necesita visualizar de un vistazo la topología multi-rama del repositorio (`C0` génesis, evolución de `main`, ramas de trabajo divergentes, confirmaciones de fusión/resolución de 2 padres e insignias `Compuerta atestada`) e inspeccionar/verificar firmas Ed25519 bajo demanda sobre cualquier nodo.
2. **Despliegue de `web/` en Cloudflare Pages con Pages Functions (`/api/*` y `/healthz`):** en producción, las cookies de sesión opaca (`lexdag_session`, `HttpOnly; Secure; SameSite=Lax`, [`ADR-0003`](../adr/0003-auth-hitl-y-modelo-de-tokens.md)) deben mantenerse **estrictamente *first-party*** bajo el origen de Cloudflare Pages, reenviando `/api/v1/*` hacia `lexdagd` en Render Free con la cabecera autenticada `X-LexDAG-Proxy-Secret` + `CF-Connecting-IP` esperada por `ResolveClientIP` (`docs/DESPLIEGUE.md` §4), preservando `Origin`, `X-LexDAG-CSRF`, `multipart/form-data`, descargas `Content-Disposition: attachment` y múltiples `Set-Cookie`, mientras los activos estáticos y el fallback SPA se sirven directo desde CDN sin invocar Functions.
3. **Suite E2E Playwright contra stack real y compuerta `check-e2e-quality`:** validar de extremo a extremo en navegador real (Chromium) contra `lexdagd` + PostgreSQL 17 + MinIO (`just seed`, cero mocks de API) el recorrido editorial, el grafo DAG, la resolución visual de conflictos y la barrera HITL real (`editor` vs. `approver`), respaldado por la compuerta automatizada `check-e2e-quality` en `cmd/guardrails`, `justfile` y GitHub Actions.

## 2. Alcance

- **Incluye:**
  - Dependencia `@xyflow/react` en `web/package.json` y algoritmo puro y determinístico de layout del Merkle DAG en `web/src/lib/dag-layout.ts` (sin dependencias de layout externas pesadas como `dagre`/`elkjs`).
  - Nodo personalizado *Warm Paper* `web/src/components/CommitDagNode.tsx` y página `web/src/pages/DagGraphPage.tsx` montada en `/orgs/$orgId/repos/$repoId/graph` (`branch?: string`, `commit?: string`) en `web/src/router.tsx`, con enlace **`Grafo DAG`** en `TopBar` y acceso directo **`Ver en Grafo DAG`** desde `CommitHistoryPage`.
  - Núcleo puro de proxy `web/functions/_lib/proxy.ts` (Web Standard Fetch API, testeado unitariamente con `Vitest`) + entrypoints Cloudflare Pages Functions `web/functions/api/[[path]].ts` y `web/functions/healthz.ts`.
  - Manifiestos y configuración de despliegue Cloudflare Pages: `web/public/_routes.json`, `web/public/_headers`, `web/wrangler.toml`, `web/.dev.vars.example`, reglas de exclusión en `.gitignore` (`web/.dev.vars`, `web/.wrangler/`, `web/playwright-report/`, `web/test-results/`) y actualización completa de [`docs/DESPLIEGUE.md`](../DESPLIEGUE.md) con despliegue Pages + Functions y checklist de producción.
  - Subcomando `check-e2e-quality` en `cmd/guardrails` (`cmd/guardrails/check_e2e_quality.go` + `cmd/guardrails/check_e2e_quality_test.go`), receta `just check-e2e-quality`, integración en `just web-ci` y en el job CI `web`, más actualización de `.agents/skills/lexdag-guardrails/SKILL.md`.
  - Configuración `@playwright/test` (`web/playwright.config.ts`, script `test:e2e`, receta `just web-e2e`) y suite E2E real en `web/e2e/` (4 escenarios secuenciales contra `lexdagd` + PostgreSQL 17 + MinIO + `just seed`, locators 100 % semánticos, cero mocks de API).
  - Instrumentación consistente de atributos `data-testid` en kebab-case estable en todas las pantallas (`web/src/pages/`) y componentes interactivos clave (`web/src/components/`), preservando los ya existentes (`active-role-badge`, `user-display-name`, `codemirror-editor`, `gate1..gate4`, `verify-result`) para complementar locators semánticos en Vitest y Playwright.
  - Job CI `e2e` en `.github/workflows/ci.yml` (PostgreSQL 17 + MinIO + `goose` + `lexdagd seed` + `lexdagd` `LEXDAG_AI_PROVIDER=fake` + Vite + Playwright Chromium + subida de artefactos solo en fallo) y actualización de `README.md`.
- **No incluye (y dónde se cubre):**
  - Nuevos endpoints REST, cambios en `internal/httpapi`, cambios en `web/src/lib/api/openapi.json` o `schema.d.ts`, nuevas migraciones SQL `goose` o nuevas consultas `sqlc` → no requeridos (`GET .../branches`, `GET .../commits?limit=100`, `GET .../commits/{hash}` y `GET .../commits/{hash}/verify` ya cubren el grafo DAG completo).
  - Reenvío del endpoint `/mcp` a través de Cloudflare Pages Functions → los agentes MCP consumen directamente el origen de `lexdagd` en Render con `Authorization: Bearer <PAT kind=agent>` (`D-18`); Pages Functions solo acepta `/api/v1/*` y `/healthz`.
  - Edición de nodos/aristas del DAG en el lienzo, reescritura de historial (`rebase`/`cherry-pick`), WebSockets / actualización en tiempo real o segundo parser Markdown en JS → fuera de alcance / bloqueado en `.agents/CONTEXT.md` §2.4.
  - Pruebas E2E multi-navegador (Firefox/WebKit) o pruebas de carga `k6` en CI → Chromium como navegador primario en `v1.0`; `k6` permanece opcional local.
  - Despliegue automático con credenciales reales hacia cuentas cloud desde GitHub Actions → el despliegue en Cloudflare Pages se configura por conexión Git/Wrangler del operador conforme a `docs/DESPLIEGUE.md` (sin secretos de cuenta en el repositorio).

## 3. Requisitos funcionales

**RF-1 — Layout determinístico puro del Merkle DAG y renderizado interactivo con `@xyflow/react`.**

- **Dado** un conjunto de confirmaciones (`CommitSummary[]`, hasta 100 por consulta) y ramas (`BranchSummary[]`) de un repositorio contractual (incluyendo génesis `C0`, commits lineales, ramas divergentes y commits de fusión/resolución con 2 padres)
  **Cuando** `buildDagLayout(commits, branches)` calcula el grafo y `DagGraphPage` lo renderiza mediante `@xyflow/react`
  **Entonces**:
  1. `buildDagLayout` es una función pura y determinística en `web/src/lib/dag-layout.ts`: ante las mismas entradas produce exactamente los mismos `nodes[]` (coordenadas `(x, y)` estables, `type: "commitDag"`) y `edges[]` (`parent_hash -> commit_hash`), asignando la cadena de primeros padres de `main` al carril `0`, los commits divergentes de otras ramas ordenadas alfabéticamente a carriles `>= 1` sin colisiones de coordenadas, y el eje horizontal por rango topológico desde las raíces (`C0` a la izquierda, `HEAD` a la derecha) con desempate estable `(server_received_at ASC, commit_hash ASC)`.
  2. Las aristas de primer padre se distinguen visualmente de las aristas de segundo padre (fusión/resolución 2-way/3-way, p. ej. trazo discontinuo y acento verde/azul de gobernanza). Si un padre queda fuera de la ventana de `limit=100` (o en un grafo defensivo con ciclo), `buildDagLayout` omite la arista huérfana sin lanzar excepción y expone una bandera `truncated` cuando `commits.length >= 100` para mostrar un aviso discreto en español.
  3. Cada nodo `CommitDagNode` renderiza en estética *Warm Paper*: punteros de rama cuyo `head_commit_hash` coincide (con icono de escudo en ramas protegidas), hash abreviado en `JetBrains Mono`, mensaje truncado, e insignias de `Génesis C0`, `Fusión` (`parent_hashes.length >= 2`), `Compuerta atestada` (`gate_attestation_hash`) y tipo de firmante (`Autor`/`Servidor`).
  4. `<ReactFlow>` opera en modo de inspección de solo lectura (`nodesDraggable={false}`, `nodesConnectable={false}`, `elementsSelectable={true}`, `fitView`) con `<Background>`, `<Controls showInteractive={false} />` y `<MiniMap />`, importando los estilos oficiales de `@xyflow/react/dist/style.css` y respetando los tokens *Warm Paper*.

**RF-2 — Navegación del Grafo DAG (`/orgs/$orgId/repos/$repoId/graph`), filtrado por rama y verificación Ed25519 bajo demanda.**

- **Dado** un usuario autenticado con acceso de lectura al repositorio (`viewer`, `editor`, `approver` u `owner`)
  **Cuando** abre **`Grafo DAG`** desde `TopBar` o desde el botón **`Ver en Grafo DAG`** en `CommitHistoryPage`, filtra por rama, selecciona un nodo (por clic en el lienzo o mediante la lista/selector accesible por teclado) o pulsa **`Verificar firma e integridad`**
  **Entonces**:
  1. La ruta `/orgs/$orgId/repos/$repoId/graph` acepta search params tipados `branch?: string` y `commit?: string`; por defecto (`branch` vacío, **`Todas las ramas`**) consulta `GET .../branches` y `GET .../commits?limit=100`, y al seleccionar una rama específica filtra consultando `GET .../commits?branch={branch}&limit=100` sincronizando `?branch=` en la URL.
  2. Seleccionar un nodo (desde el lienzo `@xyflow/react` o desde la lista/índice accesible por teclado) actualiza `?commit={hash}`, resalta el nodo activo y muestra el panel lateral de detalle (`GET .../commits/{hash}`) con `commit_hash` copiable, `repo_tree_hash`, `rules_hash`, `author_id`, `signer_type`/`signer_key_id`, `signature_hex`, `gate_attestation_hash` (si existe), padres navegables (al hacer clic seleccionan al padre en el grafo) y tabla de documentos enlazados al visor editorial.
  3. La verificación criptográfica histórica (`GET .../commits/{hash}/verify`, anti-*backdating* `D-17`) se ejecuta **exclusivamente bajo demanda** al pulsar **`Verificar firma e integridad`**, cancelando/ignorando respuestas obsoletas si el usuario cambia de nodo mientras verifica; al montar el grafo se realizan **0 llamadas** a `/verify` y **0 consultas por polling**.
  4. Ante errores de red/API (`404 RESOURCE_NOT_FOUND`, `401 UNAUTHORIZED` redirigiendo a login) o repositorio sin commits cargados, muestra estados accesibles en español (`role="alert"`, `Skeleton`, `aria-busy`).

**RF-3 — Proxy Cloudflare Pages Functions (`/api/*` y `/healthz`) con cookies *first-party*, anti-spoofing y *fail-closed*.**

- **Dado** una petición HTTP entrante al origen de Cloudflare Pages bajo `/api/*` o `/healthz` manejada por `web/functions/api/[[path]].ts` o `web/functions/healthz.ts` vía `web/functions/_lib/proxy.ts`
  **Cuando** la Pages Function valida la configuración, normaliza la ruta, construye la petición hacia `LEXDAG_API_ORIGIN` y procesa la respuesta del servidor `lexdagd`
  **Entonces**:
  1. **Validación *fail-closed* de entorno:** exige `LEXDAG_API_ORIGIN` (URL absoluta `https://` válida —o `http://localhost` / `http://127.0.0.1` exclusivamente para desarrollo local— sin path, query ni credenciales) y `LEXDAG_PROXY_SHARED_SECRET` no vacío; si falta cualquiera o es inválido, responde **`503 Service Unavailable`** con `Content-Type: application/problem+json`, código `SERVICE_UNAVAILABLE` y `Cache-Control: no-store`, sin emitir ninguna llamada saliente ni exponer secretos o URLs internas.
  2. **Allowlist estricta de rutas (anti-SSRF / anti-traversal):** normaliza el pathname decodificado y únicamente permite `/api/v1` + subrutas (`/api/v1/...`) y `/healthz`; cualquier intento fuera de esa lista (incluido `/mcp`, `/openapi.json`, `/docs` o traversal como `/api/../mcp`) se rechaza inmediatamente con **`404 Not Found`** (`RESOURCE_NOT_FOUND` en RFC 9457).
  3. **Cabeceras y anti-spoofing alineados con `ResolveClientIP` (`internal/httpapi/ip.go`):** elimina cabeceras *hop-by-hop* (`connection`, `keep-alive`, `proxy-authenticate`, `proxy-authorization`, `te`, `trailer`, `transfer-encoding`, `upgrade`, `host`), elimina cualquier `X-LexDAG-Proxy-Secret` suministrado por el cliente y fija `X-LexDAG-Proxy-Secret: env.LEXDAG_PROXY_SHARED_SECRET`, reenvía `CF-Connecting-IP` del edge de Cloudflare (sin confiar en `X-Forwarded-For` arbitrario del cliente), y preserva intactos `Cookie`, `Origin`, `X-LexDAG-CSRF`, `Content-Type` (incluido `multipart/form-data` con su `boundary`) y `Accept`.
  4. **Streaming, redirecciones y cookies *first-party*:** reenvía el cuerpo en streaming para métodos con payload (`POST`, `PATCH`, `PUT`, `DELETE`) usando `redirect: "manual"`, preserva íntegramente el código de estado, `Content-Type`, `Content-Disposition: attachment` (descargas de evidencias) y **todos los encabezados `Set-Cookie`** (vía `getSetCookie()` / `append`, sin colapsarlos en una sola cadena y eliminando cualquier atributo `Domain=` defensivo para garantizar cookies *host-only* *first-party* en el dominio de Pages).
  5. **Errores de red del upstream:** ante fallo de conexión o *timeout* hacia Render Free, responde **`502 Bad Gateway`** (`SERVICE_UNAVAILABLE` en RFC 9457, `Cache-Control: no-store`) en español sin filtrar detalles internos ni stack traces.

**RF-4 — Empaquetado Cloudflare Pages (`_routes.json`, `_headers`, `wrangler.toml`) y guía de despliegue completa (`docs/DESPLIEGUE.md`).**

- **Dado** el proyecto `web/` compilado con `npm --prefix web run build` hacia `web/dist/`
  **Cuando** Vite genera el paquete de producción y el operador despliega `web/` en Cloudflare Pages junto a `lexdagd` en Render Free
  **Entonces**:
  1. `web/public/_routes.json` declara explícitamente `"version": 1`, `"include": ["/api/*", "/healthz"]`, `"exclude": []`, de modo que las Pages Functions solo se invocan en `/api/*` y `/healthz` mientras todos los activos estáticos y rutas SPA (`/orgs/...`) se sirven directo desde CDN con fallback nativo a `index.html` (garantizando ausencia de `404.html` en raíz).
  2. `web/public/_headers` aplica cabeceras defensivas (`X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Permissions-Policy: camera=(), microphone=(), geolocation=()`), caché inmutable (`Cache-Control: public, max-age=31536000, immutable`) para `/assets/*` y `Cache-Control: no-cache` para `/index.html`.
  3. `web/wrangler.toml` configura `pages_build_output_dir = "dist"` y `compatibility_date` sin secretos incrustados; `web/.dev.vars.example` documenta `LEXDAG_API_ORIGIN` y `LEXDAG_PROXY_SHARED_SECRET` para pruebas locales con Wrangler; y `.gitignore` excluye `web/.dev.vars`, `web/.wrangler/`, `web/playwright-report/` y `web/test-results/`.
  4. `npm --prefix web run typecheck` valida tanto `web/src/` como `web/functions/` sin conflictos de tipos DOM/Workers, y [`docs/DESPLIEGUE.md`](../DESPLIEGUE.md) reemplaza la nota diferida de `SPEC-17` por la sección completa de despliegue en Cloudflare Pages + Pages Functions, alineación de `LEXDAG_ALLOWED_ORIGINS` y `LEXDAG_PROXY_SHARED_SECRET` con Render Free, verificación de cookie *first-party* y checklist de producción.

**RF-5 — Compuerta automatizada `check-e2e-quality` en `cmd/guardrails`, `justfile` y CI.**

- **Dado** el directorio de pruebas E2E `web/e2e/` y el binario `cmd/guardrails`
  **Cuando** se ejecuta `go run ./cmd/guardrails check-e2e-quality` (o `just check-e2e-quality`, también invocado en `just web-ci` y en el job CI `web`)
  **Entonces**:
  1. Escanea todos los archivos `.ts`/`.tsx` dentro de `web/e2e/` tras eliminar comentarios `//` y `/* ... */` (evitando falsos positivos en comentarios) y falla con salida distinta de `0` reportando archivo y regla ante cualquiera de las siguientes violaciones:
     - `e2e-sin-pruebas`: ausencia de archivos `*.spec.ts` en `web/e2e/`.
     - `e2e-wait-for-timeout-prohibido`: uso de `waitForTimeout(`.
     - `e2e-force-true-prohibido`: uso de `force: true` en acciones Playwright.
     - `e2e-only-o-skip-prohibido`: uso de `test.only(`, `test.describe.only(`, `test.skip(` o `test.fixme(`.
     - `e2e-networkidle-prohibido`: uso de `'networkidle'` o `"networkidle"`.
     - `e2e-selector-fragil-prohibido`: uso de `xpath=`, `locator('//` / `locator("//`, `:nth-child(` / `:nth-of-type(` o `page.evaluate(`.
     - `e2e-sin-asercion`: archivo `*.spec.ts` sin al menos una invocación a `expect(`.
  2. La suite unitaria Go `cmd/guardrails/check_e2e_quality_test.go` verifica tanto el caso limpio (salida `0`) como la detección exacta de cada una de las 7 reglas y el ignorado correcto de comentarios.
  3. `.agents/skills/lexdag-guardrails/SKILL.md` documenta `check-e2e-quality` junto a `check-spec` y `check-guardrails`.

**RF-6 — Suite E2E Playwright contra stack real (`lexdagd` + PostgreSQL 17 + MinIO + `just seed`).**

- **Dado** un entorno local o de CI en ejecución con PostgreSQL 17 (migraciones `goose` aplicadas), MinIO, dataset sembrado mediante `just seed` (`editor@demo.lexdag.local` y `approver@demo.lexdag.local`), `lexdagd` (`LEXDAG_AI_PROVIDER=fake`, `LEXDAG_COOKIE_SECURE=false`, `LEXDAG_ALLOWED_ORIGINS=http://127.0.0.1:5173`) y `web/` servido vía Vite en `http://127.0.0.1:5173` (con proxy `/api` → `lexdagd`)
  **Cuando** se ejecuta `just web-e2e` (`npm --prefix web run test:e2e`) en Chromium sin ningún mock de red ni de API
  **Entonces** pasan de forma determinística y secuencial (`workers: 1`) los 4 escenarios reales usando exclusivamente locators semánticos (`getByRole`, `getByLabel`, `getByText`, `getByPlaceholder`, `getByTestId`):
  1. **Escenario 1 (Lectura editorial + Grafo Merkle DAG `@xyflow/react`):** login como `editor@demo.lexdag.local`, inspección de documento canónico (`terms:` y cláusulas), apertura de **`Grafo DAG`** (`/graph`), verificación visible de `C0` (`Génesis C0`), `main` y `propuesta-sla-2026`, selección de nodo y verificación Ed25519 bajo demanda mostrando **`Válida`**.
  2. **Escenario 2 (Autoría CodeMirror 6 + Go `/parse`/`/format` + Evidencia multipart):** comprobación de bloqueo de edición directa en `main`, creación de una rama de trabajo única, edición en CodeMirror 6 con vista previa Go en vivo (`POST /api/v1/parse`) y **`Formatear IDs`** (`POST /api/v1/format`), confirmación del commit (CAS) y carga de una evidencia `attachment` (`multipart/form-data` + `X-LexDAG-CSRF: 1`) en `/evidence` verificando su `content_sha256`.
  3. **Escenario 3 (Ciclo HITL extremo a extremo + Fusión en Grafo DAG):** `editor` abre un PR desde la rama de trabajo hacia `main`, verifica Compuertas 1 y 2 bloqueando **`Fusionar en main`** (*fail-closed*), vincula las citas requeridas en `PRCitationsTab` (Compuerta 1 en verde) y comprueba la inhabilitación de autoaprobación; cierra sesión, inicia sesión como `approver@demo.lexdag.local`, aprueba el PR y confirma **`Fusionar en main`** vía `AlertDialog` comprobando estado **`Fusionada`** y `gate_attestation_hash`; abre **`Grafo DAG`** y verifica el nuevo nodo **`Fusión`** (`Compuerta atestada`) en `main` con verificación Ed25519 **`Válida`**.
  4. **Escenario 4 (Conflicto 3-way merge + Resolución visual `POST .../sync/resolve` + Barrera HITL):** desde una segunda rama creada sobre el ancestro previo al merge de Escenario 3 que modifica la misma cláusula de `sla-cloud`, abre PR, dispara `Sincronizar con main` obteniendo conflicto `409 MERGE_CONFLICT`, entra a **`Resolver conflictos visualmente`**, inspecciona `(Base, ours, theirs)`, reconcilia en CodeMirror 6, ejecuta **`Confirmar resolución y sincronizar`**, confirma Compuerta 3 en verde y verifica que el autor de la resolución permanece inhabilitado para autoaprobarse (`is_pure_sync = false`, `D-10`).

**RF-7 — Integración CI completa (`web`, `e2e`), regresiones y cierre atómico de `v1.0`.**

- **Dado** todos los cambios de `SPEC-20` integrados en el repositorio
  **Cuando** se ejecutan las compuertas locales y los pipelines de CI (`.github/workflows/ci.yml`)
  **Entonces**:
  1. `.github/workflows/ci.yml` incorpora `go run ./cmd/guardrails check-e2e-quality` en el job `web` y agrega el job `e2e` (PostgreSQL 17 + MinIO + `goose up` + `lexdagd seed` + `lexdagd` en segundo plano con verificación `/healthz` + Playwright Chromium + subida de `playwright-report`/`test-results` solo `if: failure()`).
  2. `just check-spec`, `just check-guardrails` (confirmando `0` parsers Markdown JS prohibidos), `just check-e2e-quality`, `just ci` (`sqlc-vet`, `golangci-lint`, `go test -race ./...`, `vuln`), `just test-integration`, `just web-ci` (`web-check-api-drift` en `0` diferencias, `typecheck`, `Vitest` con pruebas `SPEC-12`, `SPEC-18`, `SPEC-19` y `SPEC-20`, `check-e2e-quality`, `build`) y `just web-e2e` pasan en verde.
  3. `README.md`, `planning/taskboard.md`, `docs/specs/README.md` y `.agents/CONTEXT.md` quedan actualizados atómicamente reflejando la finalización del hito `v1.0`.

## 4. Reglas de negocio

- **Cero llamadas automáticas a `/verify` y cero polling en el grafo (`docs/ARQUITECTURA.md` §6):** `DagGraphPage` jamás dispara `GET .../commits/{hash}/verify` al montar ni al seleccionar un nodo; únicamente verifica cuando el usuario pulsa explícitamente **`Verificar firma e integridad`**, protegiendo CPU en Render Free y *scale-to-zero* en Neon Free.
- **Determinismo e inmutabilidad visual del DAG:** el grafo es estrictamente de lectura e inspección; `buildDagLayout` no usa posiciones aleatorias ni simulación física no determinística, garantizando capturas y pruebas reproducibles.
- **Cookies *first-party* y frontera estricta del proxy (`ADR-0003`, `D-04`, `D-18`):** Cloudflare Pages Functions actúa únicamente como BFF proxy del mismo origen para `/api/v1/*` y `/healthz`. Nunca reenvía `/mcp`, nunca confía en `X-LexDAG-Proxy-Secret` enviado por el navegador, y falla cerrado (`503`) si faltan `LEXDAG_API_ORIGIN` o `LEXDAG_PROXY_SHARED_SECRET`.
- **Idempotencia y aislamiento de escenarios E2E:** cada ejecución de `just web-e2e` utiliza nombres únicos de ramas/documentos/títulos (p. ej. con sufijo temporal o secuencial) sobre el dataset sembrado idempotentemente con `just seed`, sin depender de estado residual ni dejar `only`/`skip` en el repositorio.
- **Cero parsers Markdown JS y cero PII (`D-05`, `D-14`, `.agents/CONTEXT.md` §6):** `@xyflow/react` y `@playwright/test` no introducen ningún parser Markdown en `web/`; los escenarios E2E utilizan únicamente texto contractual sintético sin PII, y las Pages Functions jamás registran cookies, correos, cuerpos HTTP ni `LEXDAG_PROXY_SHARED_SECRET`.
- **Idioma 100 % español (`D-02`):** etiquetas del grafo DAG, controles, filtros, avisos de error del proxy (RFC 9457) y documentación de despliegue en español.

## 5. Contrato de API / Interfaces

### 5.1 Backend Go (`lexdagd`)

No se modifican ni añaden endpoints REST, esquemas OpenAPI ni migraciones SQL. `DagGraphPage` consume exclusivamente endpoints existentes de `SPEC-08` tipados en `web/src/lib/api/schema.d.ts`:

| Operación UI | Método y ruta existente | Uso en `SPEC-20` |
| --- | --- | --- |
| Listar ramas y punteros `HEAD` | `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches` | Etiquetas de rama en nodos y selector de filtro |
| Listar confirmaciones del DAG | `GET /api/v1/orgs/{orgId}/repos/{repoId}/commits?branch={b}&limit=100` | Construcción de nodos y aristas `parent_hashes` (sin `branch` = grafo multi-rama completo) |
| Detalle de confirmación | `GET /api/v1/orgs/{orgId}/repos/{repoId}/commits/{commitHash}` | Panel lateral del nodo seleccionado |
| Verificación Ed25519 histórica | `GET /api/v1/orgs/{orgId}/repos/{repoId}/commits/{commitHash}/verify` | Solo bajo clic explícito en `Verificar firma e integridad` |

### 5.2 Nueva ruta frontend (`web/src/router.tsx`)

| Ruta | Search params tipados | Vista / Comportamiento |
| --- | --- | --- |
| `/orgs/$orgId/repos/$repoId/graph` | `branch?: string`, `commit?: string` | Grafo interactivo Merkle DAG (`@xyflow/react`) + selector de rama + índice accesible + panel lateral de manifiesto y verificación Ed25519 bajo demanda |

*(Se preservan intactas las 13 rutas existentes de `SPEC-18`/`SPEC-19` y la redirección compatible de `SPEC-12`.)*

### 5.3 Interfaz del proxy Cloudflare Pages Functions (`web/functions/_lib/proxy.ts`)

```ts
export interface ProxyEnv {
  LEXDAG_API_ORIGIN?: string;
  LEXDAG_PROXY_SHARED_SECRET?: string;
}

export async function proxyApiRequest(
  request: Request,
  env: ProxyEnv,
  fetchImpl?: typeof fetch,
): Promise<Response>;
```

- **Entrypoints Cloudflare Pages:**
  - `web/functions/api/[[path]].ts`: exporta `onRequest` delegando a `proxyApiRequest(context.request, context.env)`.
  - `web/functions/healthz.ts`: exporta `onRequest` delegando a `proxyApiRequest(context.request, context.env)`.
- **Códigos de error RFC 9457 emitidos por el proxy (`docs/ARQUITECTURA.md` §7):**
  - `503 SERVICE_UNAVAILABLE`: configuración faltante o inválida (`LEXDAG_API_ORIGIN` / `LEXDAG_PROXY_SHARED_SECRET`).
  - `404 RESOURCE_NOT_FOUND`: ruta fuera de allowlist (`/api/v1/*` y `/healthz`) o intento de path traversal.
  - `502 SERVICE_UNAVAILABLE`: fallo de red o timeout al conectar con `LEXDAG_API_ORIGIN`.

### 5.4 Subcomando CLI de guardrails (`cmd/guardrails`)

```text
go run ./cmd/guardrails check-e2e-quality [--root .]
```

- Salida `0`: todas las reglas de calidad E2E pasan sobre `web/e2e/`.
- Salida `1`: lista `<archivo>: <regla>: <detalle>` en `stderr` con todas las violaciones encontradas.

## 6. Modelo de datos

No aplica — `SPEC-20` no agrega ni modifica tablas, columnas, índices, políticas RLS, migraciones `goose` ni consultas `sqlc`.

## 7. Interfaz

### 7.1 Integración en `TopBar` y `CommitHistoryPage`

1. **`TopBar`:** agrega la pestaña **`Grafo DAG`** (`/orgs/$orgId/repos/$repoId/graph`) junto a `Documentos`, `Propuestas (PRs)`, `Evidencias`, `Historial` y `Buscar` manteniendo `aria-current="page"`.
2. **`CommitHistoryPage`:** añade un botón secundario **`Ver en Grafo DAG`** en la cabecera que enlaza a `/orgs/$orgId/repos/$repoId/graph?branch={branch}&commit={activeCommitHash}`.

### 7.2 Pantalla `DagGraphPage` (*Warm Paper*)

1. **Barra superior del grafo:** título editorial en `Newsreader` (`Grafo Merkle DAG`), selector de filtro de rama (`Todas las ramas` + cada rama del repositorio), leyenda compacta (`Rama protegida`, `Fusión 2 padres`, `Compuerta atestada`), contador de confirmaciones visibles y aviso discreto si se alcanzó el límite de 100 confirmaciones.
2. **Lienzo `@xyflow/react` (columna principal, altura mínima `520px`):**
   - Fondo `#FAF8F4` con rejilla sutil de puntos `#D5CEC2`, nodos *Warm Paper* (`#FFFFFF`, borde `#C8C0B2`, borde activo `2px solid #1E3A5F`), aristas `#8F8677` (primer padre) y `#1E3A5F` discontinuas (segundo padre de fusión).
   - Controles `<Controls showInteractive={false} />` (zoom in/out, encuadrar vista) y `<MiniMap />` con paleta cálida y alto contraste AA.
   - Índice/selector accesible complementario (`<select>` o lista navegable por teclado con `aria-label="Seleccionar confirmación en el grafo"`) sincronizado con el nodo activo para garantizar operabilidad 100 % por teclado y lectores de pantalla sin depender de arrastre en SVG/canvas.
3. **Panel lateral de detalle del nodo seleccionado:**
   - Muestra exactamente los campos verificables del manifiesto (`commit_hash`, `repo_tree_hash`, `rules_hash`, `author_id`, `signer_type`/`signer_key_id`, `signature_hex`, `gate_attestation_hash`, fechas UTC/servidor, padres clicables que enfocan al padre en el grafo y tabla de documentos con enlace al visor).
   - Botón primario **`Verificar firma e integridad`** (bajo demanda) con alerta accesible `data-testid="verify-result"` (`Válida` / `Inválida` + aviso de clave revocada histórica `D-17`).

### 7.3 Convención obligatoria de atributos `data-testid`

Todas las pantallas de `web/src/pages/` y los controles interactivos clave de `web/src/components/` deben exponer atributos `data-testid` estables en **kebab-case** (ej. `login-form`, `nav-graph`, `dag-graph-canvas`, `verify-commit-button`, `pr-merge-confirm-button`) como complemento a los atributos ARIA y etiquetas accesibles (`getByRole`, `getByLabel`, `getByText`). Se preservan intactos los identificadores heredados (`active-role-badge`, `user-display-name`, `codemirror-editor`, `gate1..gate4`, `verify-result`).

## 8. Seguridad y privacidad

- **Cookies *first-party* y CSRF preservados en producción (`ADR-0003`):** al servir SPA y `/api/v1/*` bajo el mismo origen de Cloudflare Pages y reenviar `Origin`, `X-LexDAG-CSRF` y `Set-Cookie` sin `Domain`, la cookie `lexdag_session` (`HttpOnly; Secure; SameSite=Lax; Path=/`) funciona sin excepciones de cookies de terceros y sigue protegida por `RequireCSRF(LEXDAG_ALLOWED_ORIGINS)` en `lexdagd`.
- **Defensa anti-spoofing de IP y anti-SSRF en Pages Functions:** el proxy descarta cualquier `X-LexDAG-Proxy-Secret` enviado por el cliente antes de inyectar su propio secreto, solo permite rutas normalizadas `/api/v1/*` y `/healthz`, usa `redirect: "manual"` y valida `LEXDAG_API_ORIGIN` en modo *fail-closed* (`503`).
- **Aislamiento de `/mcp`:** `/mcp` no figura en `web/public/_routes.json` ni en la allowlist del proxy; permanece servido exclusivamente por `lexdagd` bajo autenticación `Bearer <PAT kind=agent>` (`D-18`).
- **Cero secretos en repositorio y en artefactos E2E:** `web/wrangler.toml` no contiene secretos; `web/.dev.vars` está en `.gitignore`; los tests Playwright leen `LEXDAG_SEED_PASSWORD` únicamente desde variable de entorno local/CI (con valor de desarrollo por defecto solo cuando corre localmente contra `just seed`) y los reportes/trazas se suben solo si falla un test sobre datos sintéticos CC BY 4.0 sin PII.
- **Cero XSS:** los nodos del grafo `@xyflow/react` y el panel de detalle renderizan exclusivamente JSX escapado sin `dangerouslySetInnerHTML`.

## 9. Pruebas

Cada requisito funcional se verifica individualmente con pruebas nombradas por su identificador `RF-n` (sin rangos):

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria + Componente (`Vitest`) | `RF-1: buildDagLayout deterministico asigna carriles, orden topologico, aristas de primer y segundo padre, tolerancia a padres fuera de ventana y renderizado de nodos CommitDagNode en ReactFlow` |
| RF-2 | Componente (`Vitest` + `createMemoryHistory`) | `RF-2: DagGraphPage navega desde TopBar y CommitHistoryPage, filtra por rama, sincroniza commit seleccionado por clic y teclado, y ejecuta verifyCommit exclusivamente bajo demanda sin polling` |
| RF-3 | Unitaria (`Vitest` sobre `web/functions/_lib/proxy.ts`) | `RF-3: proxyApiRequest falla cerrado 503 sin entorno valido, bloquea /mcp y traversal con 404, reemplaza X-LexDAG-Proxy-Secret, reenvia CF-Connecting-IP/Origin/CSRF/multipart y preserva multiples Set-Cookie first-party y descargas attachment` |
| RF-4 | Verificación estática + Build (`Vitest` / `tsc` / `vite build`) | `RF-4: manifiestos Cloudflare Pages (_routes.json, _headers, wrangler.toml sin secretos, sin 404.html raiz), typecheck unificado src+functions y guia docs/DESPLIEGUE.md completa` |
| RF-5 | Unitaria Go (`go test -race ./cmd/guardrails/...`) | `RF-5: check-e2e-quality aprueba suite valida, ignora comentarios y detecta e2e-sin-pruebas, waitForTimeout, force:true, only/skip, networkidle, selectores fragiles/evaluate y archivos sin expect` |
| RF-6 | E2E real (`Playwright` Chromium contra `lexdagd` + Postgres 17 + MinIO + `just seed`) | `RF-6: suite E2E Playwright verifica lectura Warm Paper, Grafo DAG con verificacion Ed25519, autoria CodeMirror 6 con Go parse/format y evidencia multipart, ciclo HITL completo editor-approver con nodo Fusion en DAG, y resolucion visual de conflicto sync con bloqueo de autoaprobacion` |
| RF-7 | Regresión + Guardrails + CI completo | `RF-7: just check-spec, check-guardrails, check-e2e-quality, ci, test-integration, web-ci (0 drift OpenAPI + Vitest), web-e2e y pipeline GitHub Actions (incl. job e2e) en verde con cierre atomico v1.0` |

## 10. Fuera de alcance y decisiones diferidas

- Edición gráfica del grafo (crear ramas/commits arrastrando nodos) o reescritura de historial (`rebase`) → fuera de v1 (historial estrictamente inmutable).
- Suite E2E multi-navegador (Firefox/WebKit) y pruebas de carga automatizadas `k6` en CI → opcionales locales post-`v1.0`.
- Despliegue continuo automático (CD) con tokens de Cloudflare/Render en GitHub Actions → el operador despliega con sus propios secretos de cuenta siguiendo [`docs/DESPLIEGUE.md`](../DESPLIEGUE.md).
- Tema oscuro y colaboración en tiempo real por WebSockets → fuera de v1 (`.agents/CONTEXT.md` §2.4 y `SPEC-12`).

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión. *(Concreciones técnicas propuestas en esta spec para validación al aprobar: (1) usar un algoritmo puro y determinístico propio en `web/src/lib/dag-layout.ts` para posicionar hasta 100 confirmaciones en `@xyflow/react` —`main` en carril `0` y ramas divergentes en carriles `>= 1`— en lugar de añadir `dagre`/`elkjs`, evitando dependencias CommonJS sin mantenimiento y manteniendo determinismo total en pruebas; (2) montar el grafo en la ruta dedicada de repositorio `/orgs/$orgId/repos/$repoId/graph` con enlace `Grafo DAG` en `TopBar` y acceso desde `CommitHistoryPage`, reutilizando los endpoints existentes de `SPEC-08` sin cambios en `lexdagd` ni en `openapi.json`; (3) aislar el núcleo del proxy Cloudflare Pages Functions en `web/functions/_lib/proxy.ts` usando exclusivamente Web Standard Fetch API para poder testearlo en `Vitest` con cobertura completa de anti-spoofing, anti-traversal, múltiples `Set-Cookie` y *fail-closed* `503`, restringiendo `_routes.json` a `/api/*` y `/healthz` sin exponer `/mcp`; (4) implementar `check-e2e-quality` como subcomando nativo de `cmd/guardrails` en Go —junto a `check-spec` y `check-guardrails`— para mantener todas las compuertas estáticas centralizadas, rápidas y probadas con `go test -race`; y (5) ejecutar los 4 escenarios E2E de Playwright en serie (`workers: 1`) contra `lexdagd` + PostgreSQL 17 + MinIO reales con `LEXDAG_AI_PROVIDER=fake` y `just seed`, tanto localmente vía `just web-e2e` como en un nuevo job `e2e` de `.github/workflows/ci.yml`.)*

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-27 | Creación del borrador y pase a estado `En revisión` | Tarea `SPEC-20` del taskboard (Hito `v1.0` — Grafo `@xyflow/react`, Cloudflare Pages + Functions y suite E2E Playwright) |
| 2026-12-27 | Aprobación humana e inclusión explícita del requisito `data-testid` en `web/` | Aprobación para implementar `SPEC-20` y garantizar selectores estables de testing en todas las pantallas y controles clave |
| 2026-12-27 | Implementación completada y verificada (`Implementada`) | `ENG-200..ENG-203` en verde: Grafo Merkle DAG `@xyflow/react`, Cloudflare Pages Functions + `docs/DESPLIEGUE.md`, `check-e2e-quality`, instrumentación `data-testid` en todo `web/` y suite E2E Playwright real (4/4 escenarios PASS en Chromium) |
