# SPEC-12 — UI Web Mínima de Gobernanza HITL (*Warm Paper* Base)

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 12 — Hito `v0.2` (UI Web Mínima de Gobernanza HITL) |
| Tareas | ENG-120, ENG-121, ENG-122, ENG-123 |
| Referencias | `.agents/CONTEXT.md` §2.2, §2.4, §3, §4, §5, §6, §9 (`D-02`, `D-04`, `D-05`, `D-10`, `D-11`, `D-14`, `D-16`), §11 · `GLOSSARY.md` · `SECURITY.md` · `docs/ARQUITECTURA.md` §1, §2, §4, §6, §7 · `ADR-0003` · `ADR-0004` · `SPEC-07` · `SPEC-08` · `SPEC-09` · `SPEC-10` · `SPEC-11` |
| Aprobada por / fecha | Líder del proyecto / 2026-12-25 |

## 1. Contexto y objetivo

Con el backend multi-tenant `lexdagd` y la CLI remota completados en `SPEC-06..SPEC-11`, todo el flujo de autoría, evidencias y propuestas de cambio funciona desde terminal, pero las acciones finales *human-in-the-loop* (HITL) —**aprobar/solicitar cambios y fusionar una Propuesta de Cambio en `main`**— están bloqueadas deliberadamente para PATs y excluidas del CLI (`D-04`, `ADR-0003`).

El objetivo de `SPEC-12` es construir la **interfaz web mínima de gobernanza (`web/`)** que cierra el hito `v0.2` de extremo a extremo en desarrollo local:

1. Bootstrap limpio del paquete `web/` (React 19 + Vite con `server.proxy` local + TypeScript estricto + Tailwind CSS v4 + `shadcn/ui` + TanStack Query v5 + `openapi-typescript`), conectado a `lexdagd` mediante cookies *first-party* (`HttpOnly`, `SameSite=Lax`) y protección CSRF (`Origin` + `X-LexDAG-CSRF: 1`).
2. Autenticación de sesión humana opaca (`login` / `me` / `logout`) con selector de Organización y visualización del rol vivo (`owner`, `approver`, `editor`, `viewer`).
3. Vista de gobernanza de Propuesta de Cambio (PR) en estética base *Warm Paper* y accesible para daltonismo: estado de las **4 Compuertas de Fusión** *fail-closed*, diff estructural y textual alimentado exclusivamente por el parser Go del servidor (`D-14`, cero librerías Markdown en JS), citas con descarga segura de evidencias, verificaciones con re-disparo explícito (`POST .../checks/retry`) y sincronización explícita (`POST .../sync`).
4. Controles web-only de decisión humana (`Aprobar`, `Solicitar cambios` y `Fusionar en main` con confirmación explícita e idempotencia CAS) que acreditan el cierre de `v0.2` y habilitan la promoción de `ADR-0003` y `ADR-0004` de `proposed` a `accepted`.

## 2. Alcance

- **Incluye:**
  - Subcomando liviano y offline `lexdagd openapi [--out <ruta>]` en `cmd/lexdagd` que serializa el esquema OpenAPI 3.1 completo de `Huma v2` sin conectar a PostgreSQL ni a MinIO y sin exigir secretos, alimentando la generación tipada `openapi-typescript` en `web/src/lib/api/schema.d.ts` (con chequeo de *no-drift* en CI).
  - Bootstrap mínimo de `web/` gestionado con `npm` (`package-lock.json`, `npm ci`): React 19, Vite (con `server.proxy` local para `/api` y `/healthz`), TypeScript `strict`, Tailwind CSS v4, componentes base de `shadcn/ui`, `@tanstack/react-query` v5, `openapi-typescript` + `openapi-fetch`, fuentes *Warm Paper* autoalojadas (`@fontsource-variable/*` para operar 100 % offline sin fugas a CDNs) y suite `Vitest` + `@testing-library/react`.
  - Cliente HTTP tipado en `web/src/lib/api/` que envía `credentials: "include"`, añade automáticamente `X-LexDAG-CSRF: 1` en mutaciones (`POST`, `PATCH`, `PUT`, `DELETE`) y decodifica respuestas de error RFC 9457 (`ProblemDetails`, incluyendo `conflicts[]` y `failed_gates[]`).
  - Flujo mínimo de pantallas 100 % en español:
    - Inicio de sesión (`POST /api/v1/auth/login`) con disclaimer técnico visible (`.agents/CONTEXT.md` §1) y cierre de sesión (`POST /api/v1/auth/logout`).
    - Selección de Organización y Repositorio Contractual, y listado filtrable de Propuestas de Cambio (`open`, `merged`, `closed`, `all`) sincronizado con parámetros de URL (`?org=...&repo=...&pr=...`, sin TanStack Router).
    - Vista de Gobernanza de PR: panel de 4 Compuertas de Fusión, Diff Estructural y Textual accesible (`−` + `<del>` / `+` + `<ins>`, etiquetas ortogonales por cláusula y términos), panel de Citas y Evidencias (con cobertura Gate 1, SHA-256 y enlace de descarga `attachment`), panel de Verificaciones (`checks` + botón explícito `Re-ejecutar verificaciones`), acción explícita `Sincronizar con main` (`sync` + vista de solo lectura ante `409 MERGE_CONFLICT`), y panel HITL (`Aprobar`, `Solicitar cambios` y `Fusionar en main` con diálogo de confirmación).
  - Refuerzo de `cmd/guardrails check-guardrails` para prohibir también `marked`, `markdown-it`, `showdown` y `micromark` en `web/package.json` además de `react-markdown`/`remark*`/`rehype*`.
  - Recetas portables en `justfile` (`web-install`, `web-gen-api`, `web-dev`, `web-test`, `web-build`, `web-ci`), job `web` en `.github/workflows/ci.yml`, pruebas unitarias/componentes en `web/` nombradas por `RF-n`, verificación operativa E2E local contra `lexdagd` + `just seed` y promoción de `ADR-0003` y `ADR-0004` a `accepted`.
- **No incluye (y dónde se cubre):**
  - Enrutamiento completo multi-vista con TanStack Router, visor editorial completo de documentos, navegación de ramas e historial/blame web → `SPEC-18` (`v1.0`).
  - Editor CodeMirror 6 en navegador, creación de PRs/evidencias desde web y resolución visual interactiva de conflictos `sync` → `SPEC-19` (`v1.0`).
  - Grafo Merkle DAG interactivo (`@xyflow/react`), despliegue en Cloudflare Pages + Pages Functions `/api/*` y suite Playwright con `check-e2e-quality` → `SPEC-20` (`v1.0`).
  - Administración web de invitaciones, PATs o claves Ed25519 (cubiertas hoy por API/CLI en `SPEC-07`, `SPEC-08` y `SPEC-11`; eventual UI en `v1.0`).
  - Segundo parser Markdown en `web/` (`react-markdown`, `remark`, `rehype`, `marked`, `markdown-it`), WebSockets o almacenamiento de sesiones en `localStorage` → bloqueado en `.agents/CONTEXT.md` §2.4 y `ADR-0003`.
  - Nuevas migraciones PostgreSQL ni cambios en el modelo de datos de `lexdagd` → no requeridos (todos los endpoints REST ya existen desde `SPEC-07..SPEC-10`).

## 3. Requisitos funcionales

**RF-1 — Exportación determinística de OpenAPI 3.1 (`lexdagd openapi`), bootstrap `web/` y proxy local de Vite.**

- **Dado** el servidor HTTP `internal/httpapi` de `lexdagd` y el repositorio sin directorio `web/` previo
  **Cuando** se ejecuta `go run ./cmd/lexdagd openapi --out web/src/lib/api/openapi.json`, se generan los tipos TypeScript con `openapi-typescript` y se valida el paquete `web/` (`npm run typecheck`, `npm run build` y `just check-guardrails`)
  **Entonces**:
  1. `lexdagd openapi` genera un documento OpenAPI 3.1 válido con todas las operaciones Huma v2 (`Auth`, `Repositorios`, `Ramas`, `Confirmaciones`, `Evidencias`, `Propuestas de Cambio` y `Parser`) sin abrir conexión a PostgreSQL ni a MinIO y sin requerir variables de entorno secretas.
  2. `web/src/lib/api/schema.d.ts` se genera íntegramente desde ese archivo OpenAPI mediante `openapi-typescript` sin editar definiciones a mano.
  3. `web/vite.config.ts` configura `server.proxy` para `/api` y `/healthz` apuntando a `VITE_API_TARGET` (por defecto `http://127.0.0.1:8080`), preservando la cabecera `Origin` del navegador (`http://localhost:5173`) y las cookies `Set-Cookie` en el mismo origen (*first-party*).
  4. `web/package.json` no declara ningún parser Markdown JS prohibido (`react-markdown`, `remark*`, `rehype*`, `marked`, `markdown-it`, `showdown`, `micromark`) y `just check-guardrails` termina con código `0`.

**RF-2 — Cliente HTTP tipado, protección CSRF automática y ciclo de sesión humana opaca.**

- **Dado** un navegador conectado a `web/` sobre `http://localhost:5173` y `lexdagd` operando con `LEXDAG_ALLOWED_ORIGINS=http://localhost:5173`
  **Cuando** el usuario carga la aplicación sin sesión, inicia sesión con correo y contraseña, cambia de organización o cierra sesión (o su sesión expira/es revocada en el servidor)
  **Entonces**:
  1. Al arrancar, `web/` consulta `GET /api/v1/auth/me` con `credentials: "include"`; si recibe `401 UNAUTHORIZED`, muestra la vista de inicio de sesión en español junto con el aviso técnico legal (`.agents/CONTEXT.md` §1).
  2. Al enviar el formulario de acceso, ejecuta `POST /api/v1/auth/login` con `credentials: "include"` y `X-LexDAG-CSRF: 1`; ante `401 UNAUTHORIZED`, `429 RATE_LIMIT_EXCEEDED` o `503 SERVICE_UNAVAILABLE`, presenta el mensaje RFC 9457 en español conservando el correo escrito y sin imprimir jamás la contraseña en consola ni persistirla en el navegador.
  3. Toda mutación (`POST`, `PATCH`, `PUT`, `DELETE`) emitida por el cliente HTTP de `web/` incluye automáticamente `credentials: "include"` y la cabecera `X-LexDAG-CSRF: 1`, y jamás lee ni escribe tokens de sesión en `localStorage`, `sessionStorage` ni headers `Authorization`.
  4. Con sesión activa, la barra superior muestra `display_name`, el selector de Organización (si el usuario pertenece a más de una), el rol vivo (`owner`, `approver`, `editor`, `viewer`) en la organización activa y el botón `Cerrar sesión` (`POST /api/v1/auth/logout`), que invalida y limpia toda la caché de TanStack Query antes de volver al inicio de sesión.
  5. Si cualquier petición autenticada recibe `401 UNAUTHORIZED`, la aplicación limpia el estado de sesión en memoria y regresa al inicio de sesión mostrando un aviso claro en español de sesión expirada o revocada.

**RF-3 — Selección de Repositorio Contractual y listado filtrable de Propuestas de Cambio.**

- **Dado** un usuario humano autenticado con membresía activa en una organización `orgA` (y un repositorio con PRs en distintos estados o sin PRs)
  **Cuando** selecciona una organización, elige un repositorio y filtra el listado de Propuestas de Cambio o recarga la página con `?org=<orgId>&repo=<repoId>&pr=<prId>`
  **Entonces**:
  1. Carga `GET /api/v1/orgs/{orgId}/repos` y lista los repositorios contractuales disponibles (seleccionando automáticamente el primero si no hay `?repo=` en la URL o validando el `repoId` de la URL).
  2. Carga `GET /api/v1/orgs/{orgId}/repos/{repoId}/prs?status=<filtro>` con pestañas/filtros `Abiertas` (`open`, valor por defecto), `Fusionadas` (`merged`), `Cerradas` (`closed`) y `Todas` (`all`), mostrando `#pr_number`, título, `source_branch` → `target_branch`, estado, hash abreviado de `head_commit_hash` y fecha legible.
  3. Sincroniza la selección `(org, repo, pr)` con los parámetros de consulta de la URL (`history.pushState`/`replaceState` + `popstate`) para permitir recarga y navegación hacia atrás/adelante sin incorporar TanStack Router.
  4. Ante listados vacíos o respuestas `404 RESOURCE_NOT_FOUND` (por recurso inexistente o acceso cross-tenant), muestra un estado vacío/error informativo en español con acción directa para volver al listado válido.

**RF-4 — Vista de Propuesta de Cambio: 4 Compuertas de Fusión *fail-closed* y Diff Estructural Accesible (fuente única Go).**

- **Dado** una Propuesta de Cambio seleccionada en un repositorio con cambios en cláusulas, términos de portada, metadatos, preámbulo o `.lexdag/rules.yaml` (con o sin conflictos 3-way)
  **Cuando** el usuario abre la vista de gobernanza del PR
  **Entonces**:
  1. Consulta `GET .../prs/{prId}` y `GET .../prs/{prId}/diff` mediante TanStack Query (manteniendo polling condicional cada 5 s *únicamente* mientras `pr.status === "open"` y algún check figure en `pending` o `running`, deteniendo el polling automáticamente en cualquier otro estado) y ofrece un botón manual `Actualizar`.
  2. Muestra el panel de las **4 Compuertas de Fusión** (`Citas verificables`, `Aprobación humana`, `Conflictos 3-way`, `Verificaciones`) reflejando exactamente el objeto `gates` devuelto por `lexdagd` (*fail-closed*, sin recalcular elegibilidad ni reglas en cliente) y listando cada entrada de `gates.failed_gates[]`.
  3. Renderiza el Diff Estructural en estética *Warm Paper* y accesible para daltonismo:
     - Documentos añadidos, eliminados y modificados, más indicador de cambio en `.lexdag/rules.yaml` (`rules_changed`).
     - Cambios en `terms:` y metadatos (`title`, `doc_type`) diferenciando valor anterior (`−` + `<del>`) y valor nuevo (`+` + `<ins>`).
     - Cambios por cláusula con etiquetas ortogonales visibles (`Añadida`, `Eliminada`, `Modificada`, `Movida`, `Nivel cambiado`) y metadatos de posición/padre (`old_parent` → `new_parent`, `old_level` → `new_level`).
  4. Para PRs abiertos cuya rama origen existe (`!source_branch_missing`), obtiene el contenido estructurado de cada documento afectado desde Go vía `GET .../branches/{branch}/documents/{docKey}` (y únicamente cuando `preamble_changed === true`, invoca `POST /api/v1/parse` sobre el `raw_markdown` correspondiente para extraer el texto del preámbulo parseado en Go), mostrando el texto anterior y nuevo de las cláusulas/preámbulo con `−` + `<del>` y `+` + `<ins>` sin usar `dangerouslySetInnerHTML` ni ningún parser Markdown JS. Para PRs `merged`/`closed` o con `source_branch_missing === true`, muestra el diff estructural completo sin disparar errores `404` por la rama eliminada.
  5. Si `diff.has_conflicts === true`, resalta cada conflicto `(doc_key, kind, target, base, ours, theirs)` en un bloque accesible de solo lectura.

**RF-5 — Panel de Citas y Evidencias, Verificaciones (`checks/retry`) y Sincronización (`sync`).**

- **Dado** una Propuesta de Cambio abierta con cambios sustantivos (cubiertos o pendientes de cita), verificaciones determinísticas y eventual divergencia frente a `main`
  **Cuando** el usuario inspecciona las pestañas/secciones de Citas, Verificaciones o ejecuta las acciones explícitas `Re-ejecutar verificaciones` o `Sincronizar con main`
  **Entonces**:
  1. La sección de **Citas y Evidencias** exhibe la cobertura de Compuerta 1 (`covered_target_keys` y `missing_target_keys` de `gates.gate1_citations`) y cada cita existente (`target_key`, `evidence_kind`, `evidence_title`, `evidence_sha256` con acción para copiar el hash completo, `note`). Cuando `evidence_kind` es `attachment` o `external_url`, ofrece un enlace de descarga segura hacia `/api/v1/orgs/{orgId}/repos/{repoId}/evidence/{evidenceId}/download` (con atributo `download` y sin vista incrustada insegura). Cuando existen `missing_target_keys`, lista cada clave faltante junto con la guía del comando CLI (`lexdag pr citation add`).
  2. La sección de **Verificaciones** muestra cada check (`check_type`, `status`, `critical_count`, `warning_count`, `summary` y tabla de `findings[]` con severidad, código, documento y cláusula/regla). Jamás dispara re-ejecuciones al abrir la pantalla ni mediante `GET`.
  3. El botón explícito `Re-ejecutar verificaciones` (visible solo si el PR está `open` y el rol vivo es `editor`, `approver` u `owner`) envía `POST .../prs/{prId}/checks/retry` con `X-LexDAG-CSRF: 1`, invalida las queries del PR al completarse y muestra un aviso legible ante `429 RATE_LIMIT_EXCEEDED`.
  4. El botón explícito `Sincronizar con main` (visible solo si el PR está `open` y el rol vivo tiene `repo:write`, esto es `editor`, `approver` u `owner`) envía `POST .../prs/{prId}/sync` con `X-LexDAG-CSRF: 1`: ante `200 OK` con `synced === true` actualiza el PR e informa en español que el `head_commit_hash` avanzó y exige nueva aprobación humana (`D-10`); ante `409 MERGE_CONFLICT`, muestra en un panel estructurado todos los elementos de `conflicts[]` (`doc_key`, `kind`, `target`, `base`, `ours`, `theirs`) junto con la indicación de resolución en CLI (`lexdag pr sync` / `lexdag commit --sign`).

**RF-6 — Gobernanza HITL exclusiva web: Revisión (`Aprobar` / `Solicitar cambios`) y Fusión CAS (`Fusionar en main`).**

- **Dado** un usuario humano autenticado por sesión opaca revisando una Propuesta de Cambio en estado `open`
  **Cuando** intenta aprobar, solicitar cambios o fusionar el PR según su rol vivo (`viewer`, `editor`, `approver`, `owner`) y el estado de las 4 Compuertas de Fusión
  **Entonces**:
  1. Para `viewer` o `editor` (sin `pr:review` ni `pr:merge`), la sección HITL muestra el historial de revisiones y un aviso explícito en español indicando que aprobar y fusionar requieren rol `approver` u `owner` en sesión web, sin ofrecer controles activos de aprobación o fusión.
  2. Para `approver` u `owner`, la sección HITL muestra las revisiones vigentes sobre `head_commit_hash` (distinguiendo visualmente revisiones de commits anteriores como `Histórica — commit anterior`), un campo de comentario opcional (máx. 2,000 caracteres) y los botones `Aprobar revisión` y `Solicitar cambios`, que invocan `POST .../prs/{prId}/reviews` enviando `{ commit_hash: pr.head_commit_hash, decision, comment }`.
  3. Ante `201 Created`, invalida las queries del PR para reflejar inmediatamente el nuevo estado de Compuerta 2; ante `403 FORBIDDEN` (p. ej. autoaprobación prohibida por haber firmado un commit no-sync en el PR) o `409 CONFLICT` (el `head_commit_hash` cambió concurrentemente), presenta el detalle RFC 9457 en español y habilita refrescar el PR.
  4. El botón `Fusionar en main` solo aparece habilitado cuando `pr.status === "open"`, el rol vivo es `approver` u `owner` y `gates.ready_to_merge === true`. Si alguna compuerta está bloqueada, el botón permanece deshabilitado con explicación textual accesible de los bloqueos.
  5. Al pulsar `Fusionar en main`, se abre un diálogo modal accesible (`AlertDialog`) con el resumen de verificación (título, `#pr_number`, `source_branch` → `main`, `head_commit_hash` abreviado, estado verde de las 4 compuertas y mensaje opcional de fusión). Al confirmar, ejecuta `POST .../prs/{prId}/merge` deshabilitando el botón mientras la mutación está en curso para evitar doble envío.
  6. Ante `200 OK` (tanto en fusión nueva como en `idempotent_replay === true`), invalida PR y listado, actualiza la vista a estado `Fusionado` y exhibe `merge_commit_hash` y `gate_attestation_hash` con acción de copia. Ante `422 MERGE_GATE_BLOCKED`, `409 MERGE_CONFLICT` o `409 NON_FAST_FORWARD`, muestra `failed_gates[]` o `conflicts[]` en español y refresca el estado del PR.

**RF-7 — Accesibilidad *Warm Paper*, suite de pruebas automatizadas, CI y cierre del hito `v0.2` (`ADR-0003` y `ADR-0004` → `Accepted`).**

- **Dado** la interfaz web implementada en `web/`, la configuración de `justfile` y `.github/workflows/ci.yml`, y un entorno local de `lexdagd` sobre PostgreSQL 17 + MinIO sembrado con `just seed`
  **Cuando** se ejecutan las pruebas automatizadas (`web-test`, `web-build`, `just ci`), la verificación operativa local de extremo a extremo y la auditoría de cierre del hito `v0.2`
  **Entonces**:
  1. La interfaz aplica la paleta semántica *Warm Paper* (`.agents/CONTEXT.md` §5: `#FAF8F4` lienzo, `#1E2028` tinta, contraste WCAG AA ≥ 4.5:1 en texto y ≥ 3:1 en bordes de control, foco visible con teclado, estructura semántica `<header>`/`<main>`/`<section>`, `aria-live` para estados/errores y diff accesible sin depender únicamente del color).
  2. La suite `Vitest` + Testing Library en `web/` cubre individualmente `RF-1`..`RF-6` con pruebas nombradas por `RF-n` y termina con `0` fallos.
  3. El pipeline CI (`.github/workflows/ci.yml`) incorpora un job `web` que verifica ausencia de *drift* en `web/src/lib/api/openapi.json` respecto a `go run ./cmd/lexdagd openapi`, ejecuta `npm ci`, `npm run typecheck`, `npm test` y `npm run build`, y el job Go `verify` sigue pasando `check-spec`, `check-guardrails`, `sqlc vet`, `golangci-lint`, `go test -race ./...` y `govulncheck`.
  4. Se acredita manualmente (en el entorno local real `lexdagd` + PostgreSQL 17 + MinIO + `just seed` + `just web-dev`) el flujo HITL completo de `v0.2`: inicio de sesión como `approver@demo.lexdag.local`, inspección de PR sobre `propuesta-sla-2026`, revisión `approved` y fusión `POST .../merge` obteniendo `merge_commit_hash` y `gate_attestation_hash`.
  5. Al cerrar `ENG-123`, `docs/adr/0003-auth-hitl-y-modelo-de-tokens.md` y `docs/adr/0004-aislamiento-multi-tenant-y-rls.md` pasan de `status: proposed` a `status: accepted`, y se actualizan atómicamente `README.md`, `planning/taskboard.md`, `docs/specs/README.md` y `.agents/CONTEXT.md`.

## 4. Reglas de negocio

- **Fuente única de verdad de reglas y parsing:** `web/` jamás calcula elegibilidad de aprobadores, ni evalúa compuertas de fusión localmente, ni parsea Markdown en JavaScript (`D-10`, `D-14`). Toda decisión de negocio proviene de `GET .../prs/{prId}`, `GET .../prs/{prId}/diff`, `GET .../branches/{branch}/documents/{docKey}` y `POST /api/v1/parse`.
- **Bloqueo defensivo de acciones HITL:** los botones `Aprobar revisión`, `Solicitar cambios` y `Fusionar en main` reflejan las capacidades del rol vivo en la organización activa (`owner` y `approver` tienen `pr:review` y `pr:merge`; `editor` tiene `repo:write` y `pr:draft`; `viewer` solo `repo:read`), pero el servidor siempre conserva la autoridad final (`403 FORBIDDEN`, `422 MERGE_GATE_BLOCKED`).
- **Invariante de `head_commit_hash` en revisiones:** toda revisión enviada desde la UI adjunta el `head_commit_hash` exacto mostrado en pantalla al revisor. Si la rama avanzó en el servidor (`409 CONFLICT`), la UI nunca reintenta silenciosamente con el nuevo hash; obliga al humano a revisar el nuevo diff antes de volver a aprobar (`D-10`).
- **Cero efectos secundarios en `GET` y polling acotado:** `web/` nunca invoca `POST .../checks/retry` ni `POST .../sync` automáticamente al cargar la vista. El polling de TanStack Query (`refetchInterval: 5000`) solo permanece activo cuando `pr.status === "open"` y existe al menos un check en estado `pending` o `running`; en cualquier otro caso devuelve `false` para no despertar innecesariamente Neon Free ni saturar Render Free.
- **Sin secretos en cliente ni tráfico cross-origin inseguro:** el navegador nunca maneja ni almacena PATs ni cookies por JS (`HttpOnly`). Todas las llamadas HTTP salen hacia rutas relativas `/api/v1/...` a través del proxy local de Vite en desarrollo (y en `SPEC-20` a través de Cloudflare Pages Functions `/api/*`).
- **Idioma único:** el 100 % de etiquetas, estados, botones, ayudas, placeholders y errores visibles en `web/` se redactan en español (`.agents/CONTEXT.md` §11, `D-02`).

## 5. Contrato de API / Interfaces

### 5.1 Subcomando Go offline para contrato OpenAPI (`cmd/lexdagd`)

- `lexdagd openapi [--out <ruta>]`
  - Sin `--out`: escribe el JSON OpenAPI 3.1 en `stdout` terminado en `\n`.
  - Con `--out <ruta>`: escribe atómicamente el JSON OpenAPI 3.1 formateado (indentado 2 espacios) en `<ruta>`.
  - No requiere `LEXDAG_APP_DSN`, `LEXDAG_SIGNING_KEY` ni conectividad de red.

### 5.2 Endpoints REST existentes consumidos por `web/` (sin cambios de contrato en `lexdagd`)

| Operación UI | Método y ruta | Mutación / CSRF | Códigos de error relevantes (`docs/ARQUITECTURA.md` §7) |
| --- | --- | --- | --- |
| Estado de sesión | `GET /api/v1/auth/me` | Lectura | `401 UNAUTHORIZED` |
| Inicio de sesión | `POST /api/v1/auth/login` | `X-LexDAG-CSRF: 1` | `401 UNAUTHORIZED`, `403 CSRF_VALIDATION_FAILED`, `429 RATE_LIMIT_EXCEEDED`, `503 SERVICE_UNAVAILABLE` |
| Cierre de sesión | `POST /api/v1/auth/logout` | `X-LexDAG-CSRF: 1` | `401 UNAUTHORIZED`, `403 CSRF_VALIDATION_FAILED` |
| Listar repositorios | `GET /api/v1/orgs/{orgId}/repos` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Listar PRs | `GET /api/v1/orgs/{orgId}/repos/{repoId}/prs?status=...` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Detalle de PR + compuertas | `GET /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Diff estructural y conflictos | `GET /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/diff` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND`, `409 MULTIPLE_LCA_DETECTED`, `409 NO_COMMON_ANCESTOR` |
| Cláusulas parseadas en Go | `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/documents/{docKey}` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Parseo de preámbulo (fuente única Go) | `POST /api/v1/parse` | `X-LexDAG-CSRF: 1` | `400 INVALID_FRONTMATTER`, `401 UNAUTHORIZED`, `413 INVALID_REQUEST`, `429 RATE_LIMIT_EXCEEDED` |
| Descarga segura de evidencia | `GET /api/v1/orgs/{orgId}/repos/{repoId}/evidence/{evidenceId}/download` | Lectura (descarga `attachment`) | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Re-ejecutar checks | `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/checks/retry` | `X-LexDAG-CSRF: 1` | `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `409 CONFLICT`, `429 RATE_LIMIT_EXCEEDED` |
| Sincronizar rama con `main` | `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/sync` | `X-LexDAG-CSRF: 1` | `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `409 MERGE_CONFLICT`, `409 NON_FAST_FORWARD` |
| Emitir revisión HITL | `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/reviews` | `X-LexDAG-CSRF: 1` | `403 FORBIDDEN`, `403 HUMAN_SESSION_REQUIRED`, `404 RESOURCE_NOT_FOUND`, `409 CONFLICT`, `422 VALIDATION_ERROR` |
| Fusionar PR en `main` (CAS) | `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/merge` | `X-LexDAG-CSRF: 1` | `403 FORBIDDEN`, `403 HUMAN_SESSION_REQUIRED`, `404 RESOURCE_NOT_FOUND`, `409 MERGE_CONFLICT`, `409 NON_FAST_FORWARD`, `422 MERGE_GATE_BLOCKED` |

### 5.3 Scripts de `web/package.json` y recetas `justfile`

- En `web/package.json`: `dev`, `build`, `preview`, `typecheck` (`tsc --noEmit`), `test` (`vitest run`), `gen:api` (`openapi-typescript ./src/lib/api/openapi.json -o ./src/lib/api/schema.d.ts`).
- En `justfile`: `web-install`, `web-gen-api`, `web-dev`, `web-test`, `web-build`, `web-ci`.

## 6. Modelo de datos

No aplica — `SPEC-12` consume exclusivamente las tablas y contratos REST implementados en `SPEC-06..SPEC-10`; no introduce nuevas migraciones `goose`, tablas SQL ni consultas `sqlc`.

## 7. Interfaz

### 7.1 Identidad visual base (*Warm Paper / Calm Editorial*)

Siguiendo `.agents/CONTEXT.md` §5:

- **Paleta semántica (Tailwind v4 `@theme` / CSS custom properties):**
  - Lienzo principal: `#FAF8F4` (`--background`), superficies elevadas cálidas `#F3EFE7` / `#FFFFFF` (`--card`), bordes sutiles con contraste ≥ 3:1 en controles (`#C8C0B2` / `#9E9587`).
  - Tinta principal: `#1E2028` (`--foreground`, contraste > 14:1 sobre `#FAF8F4`), tinta secundaria `#545863` (`--muted-foreground`, contraste > 6.5:1).
  - Acento editorial de gobernanza: azul pizarra profundo `#1E3A5F` (acciones primarias) y estados semánticos sobrios con icono + texto (verde bosque `#1D6B44` para compuerta aprobada / adición, borgoña `#9B2C2C` para bloqueo / eliminación, ámbar oscuro `#92570A` para pendiente / advertencia).
- **Tipografías autoalojadas (offline):**
  - Texto de cláusulas y títulos contractuales: `Newsreader` (serif editorial, `line-height: 1.65`, longitud de línea ≤ 75 caracteres).
  - Interfaz y controles: `DM Sans` (sans-serif legible, `sentence case`, sin abusar de mayúsculas sostenidas).
  - Hashes SHA-256, `doc_key`, `clause_id`, `target_key` y nombres de rama: `JetBrains Mono`.
- **Accesibilidad daltonismo en Diff:** toda eliminación se marca con prefijo explícito `−` + etiqueta semántica `<del>` (tachado) y fondo suave rosado-papel; toda adición se marca con prefijo `+` + etiqueta `<ins>` (subrayado) y fondo suave salvia-papel. Nunca se depende únicamente del color para distinguir estados de compuertas o cambios.

### 7.2 Mapa de vistas y estados

1. **Pantalla de Inicio de Sesión:** tarjeta centrada sobre lienzo `#FAF8F4`, marca `lexdag`, campos `Correo electrónico` y `Contraseña` (`FieldGroup`/`Field` con `aria-invalid` y `FieldError`), botón `Iniciar sesión` (con estado de carga y `disabled` mientras envía), alerta RFC 9457 si falla y pie discreto con el disclaimer legal.
2. **Barra de Contexto Superior (autenticada):** identidad `lexdag`, selector de Organización (si tiene > 1 membresía) con insignia de rol vivo, selector de Repositorio Contractual, nombre de usuario y botón `Cerrar sesión`.
3. **Espacio de Gobernanza (dos paneles en escritorio, apilado en móvil):**
   - **Panel izquierdo (Lista de PRs):** filtro por estado (`Abiertas`, `Fusionadas`, `Cerradas`, `Todas`), listado seleccionable con teclado, estado vacío limpio y estado de carga con `Skeleton`.
   - **Panel principal (Detalle de PR):**
     - Cabecera: `#pr_number`, título, estado (`Abierta` / `Fusionada` / `Cerrada`), `source_branch` → `main`, `head_commit_hash` abreviado con botón copiar, botones `Actualizar` y (si aplica) `Sincronizar con main`.
     - Barra de **4 Compuertas de Fusión** siempre visible en la parte superior del detalle (estado verde/rojo/ámbar con icono + etiqueta textual y resumen de `failed_gates[]`).
     - Pestañas (`Tabs`):
       1. `Cambios` — Diff estructural y textual por documento/término/cláusula (y bloque de conflictos si existen).
       2. `Citas y evidencias` — Cobertura Gate 1 (`required`/`covered`/`missing`), tabla de citas con SHA-256 y enlace seguro de descarga.
       3. `Verificaciones` — Lista de checks, hallazgos y botón explícito `Re-ejecutar verificaciones`.
       4. `Revisión y fusión (HITL)` — Historial de revisiones, formulario `Aprobar revisión` / `Solicitar cambios`, botón `Fusionar en main` con diálogo `AlertDialog` de confirmación y, una vez fusionado, bloque de atestación verificable (`merge_commit_hash` y `gate_attestation_hash`).

## 8. Seguridad y privacidad

- **Cookies *first-party* y CSRF:** `web/` no lee ni manipula la cookie `lexdag_session` (`HttpOnly`). El proxy local de Vite conserva el origen `http://localhost:5173`, el cliente envía `credentials: "include"` y `X-LexDAG-CSRF: 1` en toda mutación, y `lexdagd` valida `Origin` contra `LEXDAG_ALLOWED_ORIGINS` (`ADR-0003`).
- **Cero XSS por contenido contractual:** el texto de cláusulas, preámbulos, nombres de repositorio, comentarios de revisión y mensajes de error se renderizan exclusivamente como nodos de texto React escapados por defecto; queda prohibido `dangerouslySetInnerHTML`, la inyección de HTML crudo o enlaces con esquemas no `http:`/`https:` (`D-07`).
- **Descarga segura de evidencias:** las evidencias adjuntas nunca se incrustan en `<iframe>`, `<object>` ni `<img src>` dentro de la app; solo se enlazan hacia `/api/v1/orgs/{orgId}/repos/{repoId}/evidence/{evidenceId}/download` donde `lexdagd` fuerza `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff` y `Content-Security-Policy: default-src 'none'; sandbox`.
- **Cero PII o secretos en almacenamiento local y consola:** `web/` no guarda contraseñas, correos, cookies ni tokens en `localStorage`, `sessionStorage` ni `console.log`. Los parámetros de URL solo contienen UUIDs opacos (`org`, `repo`, `pr`).
- **Aislamiento multi-tenant y auditoría:** al cambiar de organización en el selector, `web/` limpia el `repo`/`pr` seleccionado e invalida las queries dependientes de la organización previa para no mostrar datos residuales en caché entre tenants. Toda acción HITL (`reviews`, `merge`), `sync` y `checks/retry` sigue quedando firmada y encadenada en `audit_logs` por `lexdagd` (`ADR-0004`).

## 9. Pruebas

Cada requisito funcional se verifica individualmente con pruebas nombradas por su identificador `RF-n`:

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria Go + Build/Guardrail | `RF-1: lexdagd openapi genera OpenAPI 3.1 determinístico offline, openapi-typescript compila sin drift y check-guardrails bloquea parsers Markdown JS` |
| RF-2 | Unitaria / Componente (`Vitest`) | `RF-2: cliente HTTP adjunta credentials y X-LexDAG-CSRF en mutaciones, login/logout/401 gestionan sesión opaca sin localStorage` |
| RF-3 | Componente (`Vitest`) | `RF-3: selector de organización/repositorio, filtro de PRs por estado, sincronización URL y manejo de 404 anti-IDOR` |
| RF-4 | Componente (`Vitest`) | `RF-4: panel de 4 Merge Gates fail-closed, diff estructural accesible con del/ins y fuente única Go sin parser Markdown JS` |
| RF-5 | Componente (`Vitest`) | `RF-5: cobertura Gate 1 con descarga segura de evidencia, checks con retry explícito (nunca en GET) y sync con vista 409 MERGE_CONFLICT` |
| RF-6 | Componente (`Vitest`) | `RF-6: controles HITL según rol vivo, revisión sobre head vigente, fusión con diálogo de confirmación, idempotencia y manejo de 422/409` |
| RF-7 | Integración operativa + CI | `RF-7: verificación accesibilidad Warm Paper, CI web+Go en verde, prueba operativa HITL real contra lexdagd+seed y promoción ADR-0003/ADR-0004 a accepted` |

## 10. Fuera de alcance y decisiones diferidas

- TanStack Router, lectura editorial completa del repositorio y vista de historial/blame por cláusula → `SPEC-18` (`v1.0`).
- Editor CodeMirror 6 conectado a `POST /parse` y `POST /format` con *debounce*, creación de PRs/evidencias desde web y resolución visual de conflictos `sync` → `SPEC-19` (`v1.0`).
- Grafo interactivo `@xyflow/react`, despliegue en Cloudflare Pages + Pages Functions `/api/*` y pruebas E2E Playwright (`check-e2e-quality`) → `SPEC-20` (`v1.0`).
- Selector de tema oscuro o personalización de paleta → fuera de alcance en v1 (solo estética *Warm Paper* editorial).

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-25 | Creación de `SPEC-12` y paso a estado `En revisión` | Tarea `SPEC-12` del taskboard para cerrar el hito `v0.2` |
| 2026-12-25 | Aprobación humana de `SPEC-12` | Autorización para iniciar `ENG-120..ENG-123` y cerrar el hito `v0.2` |
| 2026-12-25 | Implementación completa de `SPEC-12` (`ENG-120..ENG-123`) y paso a `Implementada` | `lexdagd openapi`, bootstrap `web/` *Warm Paper*, `Vitest` `RF-2..RF-6`, CI `web`, verificación E2E HITL real (`approver@demo.lexdag.local` → aprobar → fusionar PR #1) y promoción de `ADR-0003`/`ADR-0004` a `accepted` |
