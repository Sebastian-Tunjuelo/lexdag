# SPEC-18 — Visor Editorial Completo *Warm Paper* e Historial (`web/`)

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 18 — Hito `v1.0` (Visor Editorial Completo *Warm Paper* e Historial) |
| Tareas | ENG-180, ENG-181, ENG-182, ENG-183 |
| Referencias | `.agents/CONTEXT.md` §2.3, §2.4, §3, §4, §5, §6, §9 (`D-02`, `D-04`, `D-05`, `D-06`, `D-07`, `D-08`, `D-10`, `D-11`, `D-13`, `D-14`, `D-16`, `D-17`), §11 · `GLOSSARY.md` · `SECURITY.md` · `docs/ARQUITECTURA.md` §1, §2, §4, §6, §7 · `ADR-0001` · `ADR-0002` · `ADR-0003` · `ADR-0004` · `SPEC-08` · `SPEC-11` · `SPEC-12` · `SPEC-14` |
| Aprobada por / fecha | Líder humano / 2026-12-27 |

## 1. Contexto y objetivo

La interfaz web mínima construida en [`SPEC-12`](./SPEC-12-ui-web-minima-gobernanza-hitl.md) cerró el ciclo de gobernanza HITL (`v0.2`) sobre una sola vista de Propuestas de Cambio gestionada con parámetros de consulta (`?org=&repo=&pr=`). Sin embargo, hoy un miembro de la organización (`owner`, `approver`, `editor` o `viewer`) no puede explorar desde el navegador sus repositorios contractuales, cambiar de rama, leer un documento canónico completo con sus términos de portada y referencias cruzadas, consultar el historial estructural/blame por cláusula, verificar criptográficamente una confirmación Ed25519 ni ejecutar búsquedas híbridas RAG para saltar a una cláusula concreta.

El objetivo de `SPEC-18` es evolucionar `web/` —**sin cambios en el backend Go, sin nuevas migraciones SQL y sin *drift* en `openapi.json`**— hacia un **workspace editorial completo en estética *Warm Paper*** (`.agents/CONTEXT.md` §5, inspirado en `Tribune`, `Outline` y `Docmost`) que integra:

1. **Enrutamiento tipado multi-vista con `@tanstack/react-router`:** árbol de rutas basado en código (100 % tipado, determinístico y fácil de probar con `createMemoryHistory`), navegación consistente entre secciones (`Documentos`, `Propuestas (PRs)`, `Historial`, `Buscar`) y redirección compatible de URLs heredadas de `SPEC-12`.
2. **Navegación editorial y lector canónico *Warm Paper*:** exploración de repositorios, ramas, manifiesto documental (`GET .../tree`), tabla de contenidos jerárquica (`H1..H6`), lectura tipográfica en `Newsreader` alimentada exclusivamente por el parser Go (`D-14`, cero librerías Markdown en JS), portada de `terms:`, preámbulo `#preambulo`, referencias cruzadas clicables y visor de `.lexdag/rules.yaml`.
3. **Atribución por cláusula (Blame), historial de confirmaciones y verificación Ed25519:** inspección de autoría e historial estructural invariante ante renumeración ordinal (`GET .../blame`), exploración cronológica de confirmaciones por rama (`GET .../commits`) y verificación criptográfica histórica anti-*backdating* bajo demanda (`GET .../commits/{commitHash}/verify`).
4. **Búsqueda híbrida de cláusulas (RAG) integrada y preservación total HITL:** acceso directo a `POST .../search` (`hybrid`/`fts`/`vector`) con salto profundo a documento + cláusula, conservando intactos todos los flujos de gobernanza y Merge Gates de `SPEC-12` (más la etiqueta en español para el check `rag_contradictions` de `SPEC-14`).

## 2. Alcance

- **Incluye:**
  - Dependencia `@tanstack/react-router` en `web/package.json` con árbol de rutas basado en código (`createRootRoute`, `createRoute`, `createRouter`, `RouterProvider`), validación tipada de *search params*, `notFoundComponent` en español y compatibilidad mediante redirección para URLs heredadas `/?org=...&repo=...&pr=...` (retirando `web/src/lib/url-state.ts`).
  - Ampliación del cliente HTTP tipado en `web/src/lib/api/client.ts` (sobre el `schema.d.ts` ya generado desde `openapi.json`, sin editar `schema.d.ts` a mano) para exponer: `listRepos(orgId, includeArchived)`, `getRepo`, `listBranches`, `getBranchTree`, `getBranchRules`, `getDocumentBlame`, `listCommits`, `getCommit`, `verifyCommit` y `searchClauses`.
  - Actualización de `web/src/lib/utils.ts` para incluir la etiqueta en español de `rag_contradictions` (`Detección asistida de contradicciones (RAG)`) y etiquetas legibles de eventos de blame (`added`, `modified`, `moved`, `level_changed`, `removed`) y tipo de firmante (`user`, `server`).
  - Shell editorial *Warm Paper*:
    - Barra superior persistente con selector de Organización (+ insignia de rol vivo), selector de Repositorio Contractual, navegación primaria (`Documentos`, `Propuestas (PRs)`, `Historial`, `Buscar`), nombre del usuario y `Cerrar sesión` (limpiando caché cross-tenant al cambiar de organización).
    - Vista índice de Repositorios Contractuales (`/orgs/$orgId/repos`) con filtro opcional `Incluir archivados`.
    - Barra lateral colapsable en el espacio documental con selector de Rama (badge `Protegida` en `main` y hash abreviado), lista de documentos del `TreeManifest`, acceso a `.lexdag/rules.yaml` (si `has_rules === true`) y tabla de contenidos jerárquica (`#preambulo` + cláusulas `H1..H6`).
  - Visor Editorial Completo *Warm Paper* (`/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey`):
    - Cabecera documental (`title`, `doc_key`, `doc_type`, `doc_tree_hash` copiable, `commit_hash` navegable al historial).
    - Tabla estructurada de términos de portada (`terms:` con valor canónico, unidad, dimensión y moneda).
    - Bloque de Preámbulo (`#preambulo`) parseado en Go vía `POST /api/v1/parse` **únicamente** cuando `doc.preamble_hash !== ""` (cacheado por `doc_tree_hash`), mostrando texto normalizado, `preamble_links` y avisos de referencias colgantes (`dangling_refs`).
    - Renderizado semántico de cláusulas (`level` 1..6, `raw_heading`, `#clause-id`, `clause_hash` abreviado, `normalized_body` en `Newsreader`, chips de referencias cruzadas clicables hacia el ancla destino y detección visual de enlaces rotos) con acción directa `Historial / blame` por cláusula y resaltado del parámetro `?clause=<id|preambulo>`.
  - Visor de Reglas Interdocumento (`/orgs/$orgId/repos/$repoId/branches/$branch/rules`): tabla legible de reglas (`id`, lado izquierdo, operador, lado derecho, mensaje, `rules_hash`) y bloque colapsable de YAML en solo lectura.
  - Vista de Atribución por Cláusula (Blame) e Historial Estructural (`?panel=blame` y detalle por `?clause=<id|preambulo>`): modo documento (origen vigente de `#preambulo` y cada cláusula) y modo cláusula (línea temporal de eventos estructurales y de contenido `added`/`modified`/`moved`/`level_changed`/`removed`).
  - Vista de Historial de Confirmaciones (`/orgs/$orgId/repos/$repoId/branches/$branch/history`) con detalle del manifiesto de cada confirmación (`?commit=<hash>`) y botón explícito bajo demanda **`Verificar firma e integridad`** (`GET .../commits/{commitHash}/verify`).
  - Vista de Búsqueda Híbrida de Cláusulas (`/orgs/$orgId/repos/$repoId/branches/$branch/search`) conectada a `POST .../search` (`hybrid`, `fts`, `vector`) con salto profundo hacia el visor editorial y la cláusula coincidente.
  - Preservación integral de las vistas HITL de `SPEC-12` bajo `/orgs/$orgId/repos/$repoId/prs` y `/orgs/$orgId/repos/$repoId/prs/$prId`, más pruebas `Vitest` + Testing Library con `createMemoryHistory` nombradas individualmente por `RF-1`..`RF-7` (ver §9).
- **No incluye (y dónde se cubre):**
  - Editor CodeMirror 6 en navegador, formateo en vivo `POST /api/v1/format`, creación de commits/ramas/PRs/evidencias desde web y resolución visual interactiva de conflictos `sync` → `SPEC-19` (`v1.0`).
  - Grafo interactivo Merkle DAG (`@xyflow/react`), despliegue en Cloudflare Pages + Pages Functions `/api/*` y suite E2E Playwright con `check-e2e-quality` → `SPEC-20` (`v1.0`).
  - Nuevos endpoints REST, cambios en `internal/httpapi`, nuevas migraciones PostgreSQL o cambios en `web/src/lib/api/openapi.json` → no requeridos (todos los endpoints ya están implementados y tipados en `openapi.json` desde `SPEC-08`, `SPEC-11` y `SPEC-14`).
  - Administración web de invitaciones, PATs o claves públicas Ed25519 → fuera de `SPEC-18` (disponibles hoy por API/CLI).
  - Librerías JS de parseo/render Markdown (`react-markdown`, `remark*`, `rehype*`, `marked`, `markdown-it`, `showdown`, `micromark`), `dangerouslySetInnerHTML`, WebSockets o tema oscuro → bloqueados en `.agents/CONTEXT.md` §2.4 y `SPEC-12`.
  - Renderizado HTML enriquecido de tablas Markdown, enlaces inline o formato de código inline dentro de `normalized_body` en el visor editorial (`v1.0`) → conforme a `D-14` (cero parsers Markdown en JS), el visor muestra `normalized_body` como texto canónico plano (`whitespace-pre-wrap`).

## 3. Requisitos funcionales

**RF-1 — Enrutamiento tipado con `@tanstack/react-router`, compatibilidad `SPEC-12` y aislamiento multi-tenant en el shell.**

- **Dado** la aplicación `web/` con `@tanstack/react-router` configurado mediante árbol de rutas basado en código (`createRootRoute`/`createRoute`/`createRouter`) y un usuario con o sin sesión humana opaca activa
  **Cuando** el usuario carga la raíz `/`, navega entre secciones (`Documentos`, `Propuestas (PRs)`, `Historial`, `Buscar`), abre una URL heredada de `SPEC-12` (`/?org=<orgId>&repo=<repoId>&pr=<prId>`), cambia de organización o ingresa una ruta desconocida o un recurso `404 RESOURCE_NOT_FOUND`
  **Entonces**:
  1. Sin sesión activa (`GET /api/v1/auth/me` devuelve `401`), renderiza `LoginView` sin exponer rutas ni datos del workspace; ante `401` en cualquier ruta autenticada, limpia la caché de TanStack Query y regresa al inicio de sesión con aviso en español.
  2. Una URL heredada `/?org=<orgId>&repo=<repoId>&pr=<prId>` redirige automáticamente a `/orgs/<orgId>/repos/<repoId>/prs/<prId>` (o a `/orgs/<orgId>/repos/<repoId>/prs` si falta `pr`), y la raíz `/` redirige a la organización y repositorio inicial válidos del usuario.
  3. Cambiar de Organización en la barra superior elimina las queries en caché asociadas a la organización previa (`removeQueries`) y navega a `/orgs/<nextOrgId>/repos`, garantizando cero residuos visuales entre tenants.
  4. Toda ruta inexistente muestra una vista `404` accesible en español (`notFoundComponent`) con acción para volver al workspace válido, y los *search params* tipados (`clause`, `panel`, `commit`, `status`) se validan y sanean sin lanzar excepciones ante valores malformados.
  5. La navegación del navegador (atrás/adelante) y la recarga completa preservan exactamente la vista, rama, documento, cláusula, PR o confirmación activa sin usar `localStorage` ni `sessionStorage`.

**RF-2 — Navegación de repositorios, ramas, árbol documental y visor de `.lexdag/rules.yaml`.**

- **Dado** un usuario autenticado dentro de una organización `orgA` con uno o más repositorios contractuales, ramas (`main` protegida y ramas de trabajo) y documentos en `HEAD`
  **Cuando** visita `/orgs/$orgId/repos`, selecciona un repositorio, cambia de rama en el sidebar colapsable o abre `.lexdag/rules.yaml`
  **Entonces**:
  1. `/orgs/$orgId/repos` lista los repositorios mediante `GET /api/v1/orgs/{orgId}/repos` (con control explícito `Incluir archivados` que pasa `include_archived=true`), exhibiendo nombre, `slug`, descripción, rama por defecto, `head_commit_hash` abreviado y accesos directos a `Documentos`, `Propuestas (PRs)` e `Historial`.
  2. El sidebar editorial (colapsable en escritorio mediante botón accesible `aria-expanded` y adaptable en móvil) carga las ramas desde `GET .../branches` distinguiendo visualmente las ramas protegidas (`is_protected === true`) con la insignia `Protegida`, y carga el manifiesto desde `GET .../branches/{branch}/tree`.
  3. Al cambiar de rama en el selector, navega hacia la nueva rama preservando la sección actual (`docs/$docKey`, `rules`, `history` o `search`); si un documento no existe en la nueva rama (`404`), muestra un aviso limpio en español con enlace al árbol documental disponible en esa rama.
  4. El sidebar enumera todos los documentos de `tree.documents[]` (`title`, `doc_key`, `doc_type`), muestra la entrada `Reglas (.lexdag/rules.yaml)` cuando `tree.has_rules === true`, y despliega la tabla de contenidos jerárquica (`#preambulo` si existe y `clauses[]` indentadas según `level` `1..6`) del documento activo.
  5. La ruta `/branches/$branch/rules` consulta `GET .../branches/{branch}/rules`, muestra `rules_hash` con `CopyButton`, una tabla estructurada de cada regla (`id`, `left.doc_key · left.term`, `op`, `right.doc_key · right.term`, `message`) y una sección colapsable de solo lectura con `rules_yaml` en `JetBrains Mono` (o un estado vacío claro si la rama devuelve `404` por no definir reglas).

**RF-3 — Visor editorial completo *Warm Paper* (fuente única Go, portada `terms:`, preámbulo y referencias cruzadas).**

- **Dado** un documento canónico existente en el `HEAD` de la rama seleccionada (`GET .../branches/{branch}/documents/{docKey}`) con portada `terms:`, preámbulo opcional, jerarquía de cláusulas y referencias cruzadas
  **Cuando** el usuario abre `/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey` (con o sin `?clause=<id|preambulo>`)
  **Entonces**:
  1. Presenta la cabecera editorial del documento (`title`, `doc_key`, badge `doc_type`, `doc_tree_hash` abreviado con copia y enlace al `commit_hash` en el historial) y una tabla estructurada de `terms:` mostrando clave, `canonical_value`, `canonical_unit`, `dimension` y `currency` (si aplica) en `JetBrains Mono`.
  2. Si `doc.preamble_hash !== ""`, consulta `POST /api/v1/parse` con `doc.raw_markdown` (cacheado por `doc_tree_hash` con `staleTime: Infinity`) para renderizar el preámbulo bajo el ancla `#preambulo` junto con `preamble_links` y cualquier `dangling_refs` devuelto por Go; si `doc.preamble_hash === ""`, **no invoca `POST /api/v1/parse`**.
  3. Renderiza cada cláusula de `doc.clauses[]` en orden canónico respetando su jerarquía (`level` 1..6), mostrando `raw_heading`, insignia `#clause-id`, `clause_hash` abreviado con copia, texto de `normalized_body` como texto canónico plano en tipografía serif `Newsreader` (`clause-prose`, `max-width: 75ch`, `line-height: 1.65`, `whitespace-pre-wrap`, sin renderizado enriquecido de tablas/enlaces/código inline Markdown en `v1.0` conforme a `D-14`) y un botón contextual `Atribución`, **sin `dangerouslySetInnerHTML` ni ningún parser Markdown JS**.
  4. Renderiza los enlaces internos (`links[]` y `preamble_links[]`) como controles navegables: al hacer clic sobre una referencia válida `#destino`, actualiza `?clause=<destino>`, desplaza el foco/scroll al destino y lo resalta visualmente; si una referencia apunta a un ID ausente en el documento (o aparece en `dangling_refs`), la marca con una insignia accesible de advertencia `Referencia rota`.
  5. Al abrir directamente una URL con `?clause=<id|preambulo>`, resalta la cláusula (o preámbulo) objetivo y la hace visible en pantalla; si el ID no existe en el documento actual, muestra un aviso discreto en español sin romper la lectura.

**RF-4 — Atribución por cláusula (Blame) e historial estructural invariante ante renumeración.**

- **Dado** un documento canónico con historial de confirmaciones en la rama activa (incluyendo cambios de contenido, reordenamientos, cambios de nivel o renumeraciones ordinales puras)
  **Cuando** el usuario activa el panel `Atribución (Blame)` (`?panel=blame`) o selecciona `Historial / blame` en una cláusula específica o en `#preambulo`
  **Entonces**:
  1. En modo documento (`GET .../branches/{branch}/documents/{docKey}/blame` sin `clause_id`), muestra la tabla de atribución vigente para `#preambulo` (si existe) y cada cláusula: `clause_id`, `raw_heading`, `clause_hash` abreviado, evento de origen (`Añadida` / `Modificada`), `commit_hash` abreviado con enlace al detalle en Historial, `author_id` (UUID opaco abreviado con copia, sin PII), `server_received_at`, `signer_type`/`signer_key_id` y `message`.
  2. Al seleccionar una cláusula o `#preambulo`, consulta `GET .../branches/{branch}/documents/{docKey}/blame?clause_id=<id|preambulo>&limit=50` (modo `clause`) y despliega la línea temporal estructural ordenada con cada evento (`Añadida`, `Modificada`, `Movida`, `Nivel cambiado`, `Eliminada`), metadatos estructurales (`parent_id`, `level`, `position`), `clause_hash` (cuando aplica), `commit_hash` navegable, firmante y mensaje.
  3. Incluye una nota editorial concisa explicando que la atribución se calcula por identidad semántica `{#clause-id}` y hash canónico, manteniéndose invariante ante renumeraciones ordinales (`D-06`).
  4. Permite alternar limpiamente entre `Lectura editorial` (`panel=reader`) y `Atribución (Blame)` (`panel=blame`) sin perder el documento ni la rama, y muestra estados de carga (`Skeleton`) o error `404` en español si el recurso no existe.

**RF-5 — Historial de confirmaciones por rama y verificación criptográfica histórica bajo demanda.**

- **Dado** un repositorio y una rama seleccionada con una o más confirmaciones en el DAG (incluyendo commit génesis `C0`, commits de autor Ed25519 y merges con atestación)
  **Cuando** el usuario abre `/orgs/$orgId/repos/$repoId/branches/$branch/history`, selecciona una confirmación y pulsa **`Verificar firma e integridad`**
  **Entonces**:
  1. Lista las confirmaciones de la rama vía `GET /api/v1/orgs/{orgId}/repos/{repoId}/commits?branch={branch}&limit=50`, mostrando por cada entrada: `commit_hash` abreviado con copia, `message`, fecha (`server_received_at`), insignias de topología (`Génesis C0` si `parent_hashes.length === 0`, `Fusión` si `parent_hashes.length >= 2`), firmante (`Autor Ed25519` / `Servidor Ed25519` + `signer_key_id` abreviado) e insignia `Compuerta atestada` cuando `gate_attestation_hash` no está vacío.
  2. Al seleccionar una confirmación (reflejada en `?commit=<commitHash>`), consulta `GET .../commits/{commitHash}` y muestra su ficha completa: `commit_hash`, `repo_tree_hash`, `rules_hash` (si existe), `parent_hashes` navegables dentro del historial, `author_id` opaco, `authored_at_rfc3339`, `server_received_at`, `signature_hex` copiable, `gate_attestation_hash` copiable (si aplica) y la lista de documentos del manifiesto (`documents[]`: `doc_key`, `title`, `doc_type`, `doc_tree_hash`).
  3. La verificación criptográfica `GET .../commits/{commitHash}/verify` **solo se ejecuta al pulsar explícitamente el botón `Verificar firma e integridad`** (nunca automáticamente al listar o seleccionar commits).
  4. Al completarse la verificación, presenta un panel accesible con resultado `Válida` (`valid === true`) o `Inválida` (`valid === false`), cantidad de `documents_verified`, `signer_type`, `signer_key_id`, fecha `server_received_at`, aviso contextual cuando `key_revoked === true` (explicando que la clave fue revocada posteriormente pero la confirmación se evalúa contra `server_received_at`, anti-*backdating* `D-17`), y `failure_code`/`failure_detail` cuando falla.

**RF-6 — Búsqueda híbrida de cláusulas (RAG) conectada al visor editorial.**

- **Dado** un repositorio con documentos indexables en la rama activa y el endpoint `POST /api/v1/orgs/{orgId}/repos/{repoId}/search` (`SPEC-14`)
  **Cuando** el usuario abre `/orgs/$orgId/repos/$repoId/branches/$branch/search`, ingresa una consulta, elige la modalidad (`hybrid`, `fts` o `vector`) y envía el formulario
  **Entonces**:
  1. La búsqueda **únicamente** se dispara al enviar explícitamente el formulario (nunca al montar la vista ni por cada pulsación de tecla), validando longitud de `1..500` caracteres en cliente antes de enviar.
  2. Ejecuta `POST /api/v1/orgs/{orgId}/repos/{repoId}/search` con `{ query, branch, mode, limit: 10 }`, `credentials: "include"` y `X-LexDAG-CSRF: 1`, mostrando estado de carga y el total de coincidencias junto con el `commit_hash` consultado y la modalidad ejecutada.
  3. Cada resultado (`SearchHit`) muestra `doc_key`, `#clause_id`, `heading`, `snippet` como texto escapado plano (cero `dangerouslySetInnerHTML`), `score` formateado y, cuando existan, insignias de rango `FTS #<fts_rank>` y `Vector #<vector_rank>`.
  4. Al hacer clic en un resultado, navega a `/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey?clause=$clauseId`, abriendo el documento y resaltando directamente la cláusula encontrada.
  5. Ante `0` resultados muestra un estado vacío orientativo; ante `429 RATE_LIMIT_EXCEEDED`, `503 SERVICE_UNAVAILABLE` o `404 RESOURCE_NOT_FOUND` exhibe el detalle RFC 9457 en español conservando el texto escrito en el campo.

**RF-7 — Preservación de gobernanza HITL (`SPEC-12`), accesibilidad *Warm Paper*, pruebas `Vitest` y compuertas CI.**

- **Dado** la migración del enrutamiento y la incorporación de las vistas editoriales y de historial en `web/`
  **Cuando** se ejecutan los flujos de Propuestas de Cambio (`PRs`), la suite de pruebas `Vitest` y las compuertas automatizadas del repositorio
  **Entonces**:
  1. `/orgs/$orgId/repos/$repoId/prs` y `/orgs/$orgId/repos/$repoId/prs/$prId` preservan intactas todas las capacidades de `SPEC-12` (filtros `open`/`merged`/`closed`/`all`, 4 Compuertas de Fusión *fail-closed*, diff accesible con `<del>`/`<ins>`, citas/descargas `attachment`, `checks/retry` explícito, `sync` con panel `409 MERGE_CONFLICT`, revisión y fusión HITL web-only con `AlertDialog` CAS, y polling condicional de 5 s exclusivamente mientras un PR abierto tenga checks `pending`/`running`).
  2. `checkTypeLabel` en `web/src/lib/utils.ts` traduce `rag_contradictions` a `"Detección asistida de contradicciones (RAG)"` y el panel de verificaciones muestra correctamente tanto verificaciones determinísticas como la verificación asistida RAG.
  3. Toda nueva pantalla aplica los tokens *Warm Paper* de `web/src/styles/globals.css`, contraste WCAG AA (≥ 4.5:1 en texto, ≥ 3:1 en bordes de control), landmarks semánticos (`<header>`, `<nav>`, `<aside>`, `<main>`), `aria-current="page"`/`"location"`, `aria-live` en avisos/errores y foco visible por teclado.
  4. La suite `Vitest` + Testing Library en `web/` verifica individualmente `RF-1`, `RF-2`, `RF-3`, `RF-4`, `RF-5`, `RF-6` y `RF-7` (usando `createMemoryHistory` de TanStack Router) manteniendo también en verde las pruebas de regresión HITL de `SPEC-12`.
  5. `just check-spec`, `just check-guardrails` (confirmando 0 parsers Markdown JS en `web/package.json`), `just web-ci` (`web-check-api-drift` en 0 diferencias, `typecheck`, `test`, `build`) y `just ci` terminan con código `0`, y se valida operativamente en local contra `lexdagd` + `just seed`.

## 4. Reglas de negocio

- **Fuente única de verdad en Go (`D-14`):** `web/` jamás importa ni implementa parsers Markdown en JavaScript. El contenido estructurado de documentos procede de `GET .../branches/{branch}/documents/{docKey}`, y el preámbulo/referencias de preámbulo proceden de `POST /api/v1/parse` invocado **únicamente** cuando `doc.preamble_hash !== ""` y cacheado de forma inmutable por `doc_tree_hash` (protegiendo `parseLimiter` y el presupuesto de Render Free).
- **Cero consultas innecesarias y respeto a Neon Free (`docs/ARQUITECTURA.md` §6):** ninguna vista de lectura editorial (`docs`, `rules`, `blame`, `history`, `search`) habilita polling (`refetchInterval: false`). La verificación criptográfica (`GET .../verify`) y la búsqueda RAG (`POST .../search`) solo se ejecutan por acción explícita del usuario. El polling cada 5 s permanece estrictamente restringido a un PR `open` con al menos un check en `pending` o `running`.
- **Autoridad del servidor y aislamiento cross-tenant:** cambiar de Organización invalida/remueve de inmediato todas las queries dependientes de la organización previa (`repos`, `branches`, `branch-tree`, `branch-doc`, `branch-rules`, `doc-blame`, `commits`, `commit-detail`, `commit-verify`, `prs`, `pr-detail`, `pr-diff`, `parse-preamble`) para impedir fugas visuales entre tenants.
- **Privacidad en URLs y atribución (Ley 1581, `.agents/CONTEXT.md` §6):** las URLs solo contienen identificadores técnicos opacos (`orgId`, `repoId`, `branch`, `docKey`, `prId`, `commitHash`, `clause`, `panel`, `status`); las consultas de búsqueda libre del usuario **no se serializan en la URL** ni se guardan en `localStorage`/`sessionStorage`. La autoría en blame e historial muestra exclusivamente el `author_id` opaco (UUID) y el firmante criptográfico (`signer_type`, `signer_key_id`), nunca correos ni PII.
- **Ramas de un solo segmento (`D-17`):** los nombres de rama siguen el formato `^[a-z0-9][a-z0-9._-]{0,127}$` (sin `/` ni `..`), por lo que `$branch` ocupa siempre un único segmento de ruta en TanStack Router.
- **Idioma 100 % español (`D-02`):** todas las rutas visibles en navegación, títulos, encabezados, tablas, insignias, ayudas, estados vacíos y mensajes de error se presentan en español.

## 5. Contrato de API / Interfaces

### 5.1 Árbol de rutas frontend (`@tanstack/react-router`, basado en código en `web/src/router.tsx`)

| Ruta | Search params tipados | Vista / Comportamiento |
| --- | --- | --- |
| `/` | `org?: string`, `repo?: string`, `pr?: string` | Redirige a URLs heredadas `SPEC-12` (`/orgs/$orgId/repos/$repoId/prs/$prId`) o al workspace de la organización/repositorio por defecto |
| `/orgs/$orgId/repos` | `archived?: boolean` | Índice de Repositorios Contractuales de la organización |
| `/orgs/$orgId/repos/$repoId` | — | Redirige a `/orgs/$orgId/repos/$repoId/branches/$defaultBranch/docs` |
| `/orgs/$orgId/repos/$repoId/branches/$branch/docs` | — | Workspace documental (redirige al primer documento del `TreeManifest` o muestra estado vacío si la rama no tiene documentos) |
| `/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey` | `clause?: string`, `panel?: "reader" \| "blame"` | Visor editorial completo *Warm Paper* y panel de Atribución / Historial estructural por cláusula |
| `/orgs/$orgId/repos/$repoId/branches/$branch/rules` | — | Visor de reglas interdocumento (`.lexdag/rules.yaml`) |
| `/orgs/$orgId/repos/$repoId/branches/$branch/history` | `commit?: string` | Historial de confirmaciones de la rama, detalle del manifiesto y verificación Ed25519 bajo demanda |
| `/orgs/$orgId/repos/$repoId/branches/$branch/search` | `mode?: "hybrid" \| "fts" \| "vector"` | Búsqueda híbrida RAG con envío explícito por formulario (consulta en estado local, no en URL) |
| `/orgs/$orgId/repos/$repoId/prs` | `status?: "open" \| "merged" \| "closed" \| "all"` | Listado de Propuestas de Cambio (`SPEC-12`) |
| `/orgs/$orgId/repos/$repoId/prs/$prId` | `status?: "open" \| "merged" \| "closed" \| "all"` | Gobernanza HITL de PR (`SPEC-12` preservada) |

### 5.2 Endpoints REST existentes consumidos por `web/` (0 cambios en `lexdagd` ni en `openapi.json`)

| Operación UI | Método y ruta | Mutación / CSRF | Códigos de error relevantes (`docs/ARQUITECTURA.md` §7) |
| --- | --- | --- | --- |
| Listar repositorios (incl. archivados) | `GET /api/v1/orgs/{orgId}/repos?include_archived=...` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Detalle de repositorio | `GET /api/v1/orgs/{orgId}/repos/{repoId}` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Listar ramas | `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Manifiesto del árbol (`HEAD`) | `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/tree` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Documento canónico completo | `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/documents/{docKey}` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Parseo de preámbulo (fuente única Go) | `POST /api/v1/parse` | `X-LexDAG-CSRF: 1` | `400 INVALID_FRONTMATTER`, `401 UNAUTHORIZED`, `413 INVALID_REQUEST`, `429 RATE_LIMIT_EXCEEDED` |
| Reglas interdocumento | `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/rules` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Atribución e historial por cláusula | `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/documents/{docKey}/blame?clause_id=...&limit=...` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND`, `422 INVALID_COMMIT_GRAPH`, `422 VALIDATION_ERROR` |
| Historial de confirmaciones | `GET /api/v1/orgs/{orgId}/repos/{repoId}/commits?branch=...&limit=...` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Detalle de confirmación | `GET /api/v1/orgs/{orgId}/repos/{repoId}/commits/{commitHash}` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Verificación histórica Ed25519 | `GET /api/v1/orgs/{orgId}/repos/{repoId}/commits/{commitHash}/verify` | Lectura (bajo demanda) | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Búsqueda híbrida RAG | `POST /api/v1/orgs/{orgId}/repos/{repoId}/search` | `X-LexDAG-CSRF: 1` | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND`, `422 VALIDATION_ERROR`, `429 RATE_LIMIT_EXCEEDED`, `503 SERVICE_UNAVAILABLE` |
| Gobernanza HITL (`SPEC-12`) | Endpoints `/auth/*`, `/prs/*`, `/evidence/*/download` | Ver `SPEC-12` §5.2 | Ver `SPEC-12` §5.2 |

## 6. Modelo de datos

No aplica — `SPEC-18` opera exclusivamente sobre `web/` consumiendo los endpoints y tipos OpenAPI 3.1 ya provistos por `lexdagd` (`SPEC-06..SPEC-14`). No introduce migraciones `goose`, tablas SQL ni consultas `sqlc`.

## 7. Interfaz

### 7.1 Composición del workspace editorial (*Warm Paper / Calm Editorial*)

Retomando los tokens de `web/src/styles/globals.css` (`.agents/CONTEXT.md` §5: `#FAF8F4` lienzo, `#F3EFE7` superficie lateral, `#FFFFFF` hoja documental, `#1E2028` tinta principal, `#545863` tinta secundaria, `#1E3A5F` acento de gobernanza, `Newsreader` para lectura contractual, `DM Sans` para UI, `JetBrains Mono` para hashes/IDs/términos):

1. **Barra superior (`TopBar` evolucionada):**
   - Izquierda: marca `lexdag` (enlace al workspace), selector de Organización + insignia de rol vivo, selector de Repositorio Contractual.
   - Centro (cuando hay repositorio activo): navegación por pestañas de sección con `aria-current="page"`: `Documentos`, `Propuestas (PRs)`, `Historial`, `Buscar`.
   - Derecha: nombre visible del usuario y botón `Cerrar sesión`.
2. **Espacio Documental (layout editorial de dos columnas en escritorio, colapsable):**
   - **Sidebar izquierdo (`<aside>`, 280 px, colapsable):** selector de Rama (con badge `Protegida` en `main` y hash corto), lista de documentos del árbol, acceso a `.lexdag/rules.yaml` (si existe) y Tabla de Contenidos jerárquica del documento abierto (`#preambulo` + árbol `H1..H6`).
   - **Lienzo principal (`<main>`):**
     - Barra contextual del documento: miga de pan (`repo / rama / doc_key`), alternador segmentado `Lectura editorial` | `Atribución (Blame)` y enlace rápido `Historial de rama`.
     - **Modo Lectura Editorial:** hoja centrada sobre `#FFFFFF` con borde `#C8C0B2`, portada con metadatos y tabla tipada de `terms:`, bloque opcional `#preambulo` (parseado en Go), y flujo secuencial de cláusulas (`Newsreader`, `max-width: 75ch`, `line-height: 1.65`) con ancla `#clause-id`, `clause_hash` corto, chips de referencias cruzadas navegables (o badge `Referencia rota`) y botón `Historial / blame`. La cláusula activa (`?clause=`) recibe borde izquierdo acentuado `#1E3A5F` y fondo cálido `#F3EFE7`.
     - **Modo Atribución (Blame):** vista tabular de atribución vigente por cláusula y panel/desglose de línea temporal estructural para la cláusula seleccionada (`?clause=`), mostrando eventos con icono + etiqueta textual (nunca solo color).
3. **Vista de Reglas Interdocumento (`rules`):** tarjeta con `rules_hash` copiable, tabla clara de invariantes (`Izquierda` · `Operador` · `Derecha` · `Mensaje`) y bloque `<details>` colapsable con el YAML bruto en `JetBrains Mono`.
4. **Vista de Historial de Confirmaciones (`history`):** layout maestro-detalle (lista cronológica de confirmaciones a la izquierda + ficha de confirmación a la derecha con manifiesto documental, padres navegables y botón explícito **`Verificar firma e integridad`** que muestra el resultado de verificación histórica Ed25519).
5. **Vista de Búsqueda Híbrida (`search`):** formulario explícito en cabecera (consulta + selector `Híbrida (RRF)` / `Texto exacto (FTS)` / `Semántica (Vector)` + botón `Buscar`) y tarjetas de coincidencias con extracto escapado, rangos `FTS`/`Vector` y acción directa `Abrir en el documento`.
6. **Vista de Propuestas de Cambio (`prs` / `prs/$prId`):** conserva el layout de dos paneles de `SPEC-12` dentro del mismo `TopBar` unificado.

## 8. Seguridad y privacidad

- **Cero XSS por contenido contractual o snippets RAG:** todo texto proveniente de documentos (`raw_heading`, `normalized_body`, `preamble`, `rules_yaml`), mensajes de commit y `snippet` de búsqueda se renderiza exclusivamente como texto React escapado; queda prohibido `dangerouslySetInnerHTML`, HTML crudo o enlaces con esquemas distintos a anclas internas del visor (`D-07`).
- **Cookies *first-party* y CSRF (`ADR-0003`):** toda petición de lectura y mutación (`POST /api/v1/parse`, `POST .../search`, y mutaciones HITL de `SPEC-12`) continúa ejecutándose mediante el cliente único `web/src/lib/api/client.ts` con `credentials: "include"`, `X-LexDAG-CSRF: 1` en mutaciones y eliminación estricta de cualquier cabecera `Authorization`.
- **Cero PII en URLs, caché residual o almacenamiento local:** `web/` no almacena tokens, contraseñas, correos ni consultas de búsqueda en `localStorage`, `sessionStorage` ni URLs. Al cambiar de organización o cerrar sesión, la caché de TanStack Query se depura de inmediato. Los registros de blame e historial muestran solo `author_id` opaco (UUID) y `signer_key_id`.
- **Protección contra abuso de endpoints costosos:** `POST /api/v1/parse` solo se llama si `doc.preamble_hash !== ""` y se cachea por `doc_tree_hash`; `POST .../search` y `GET .../verify` solo se ejecutan bajo acción explícita del usuario.

## 9. Pruebas

Cada requisito funcional se verifica individualmente con pruebas nombradas por su identificador `RF-n` (sin rangos):

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Componente / Integración UI (`Vitest` + `createMemoryHistory`) | `RF-1: enrutamiento TanStack Router, redireccion compatible SPEC-12, aislamiento de cache entre organizaciones, 404 y manejo 401` |
| RF-2 | Componente (`Vitest` + `createMemoryHistory`) | `RF-2: indice de repositorios con filtro archivados, sidebar colapsable de ramas protegidas y arbol documental, y visor de rules.yaml` |
| RF-3 | Componente (`Vitest` + `createMemoryHistory`) | `RF-3: visor editorial Warm Paper con tabla terms, parseo Go solo cuando existe preambulo, referencias cruzadas navegables, enlaces rotos y foco por ?clause=` |
| RF-4 | Componente (`Vitest` + `createMemoryHistory`) | `RF-4: panel de atribucion blame en modo documento y linea temporal estructural en modo clausula/preambulo con enlace a historial` |
| RF-5 | Componente (`Vitest` + `createMemoryHistory`) | `RF-5: historial de confirmaciones por rama, detalle de manifiesto y verificacion criptografica historica Ed25519 solo bajo demanda` |
| RF-6 | Componente (`Vitest` + `createMemoryHistory`) | `RF-6: busqueda hibrida RAG con envio explicito, modalidades hybrid/fts/vector, salto profundo a documento+clausula y manejo de 429/503` |
| RF-7 | Regresión HITL + Guardrails + CI + Operativa local | `RF-7: preservacion HITL SPEC-12 con etiqueta rag_contradictions, accesibilidad Warm Paper, check-guardrails sin parsers Markdown JS, web-ci sin drift y verificacion operativa contra lexdagd+seed` |

## 10. Fuera de alcance y decisiones diferidas

- Editor CodeMirror 6 conectado a `POST /api/v1/parse` y `POST /api/v1/format` con *debounce*, creación de ramas/commits/PRs/evidencias desde web y resolución visual interactiva de conflictos `sync` → `SPEC-19` (`v1.0`).
- Grafo interactivo Merkle DAG con `@xyflow/react`, despliegue en Cloudflare Pages + Pages Functions `/api/*` (cookies *first-party* en producción) y suite Playwright con `check-e2e-quality` → `SPEC-20` (`v1.0`).
- Consola web administrativa para invitaciones, emisión/revocación de PATs o registro/revocación de claves Ed25519 → fuera de `SPEC-18` (cubierto por API y CLI en `SPEC-07`, `SPEC-08` y `SPEC-11`).
- Exportación a `.docx`/PDF, edición colaborativa en tiempo real (WebSockets) o tema oscuro → bloqueados en `.agents/CONTEXT.md` §2.4 y `SPEC-12`.

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión. *(Concreciones técnicas propuestas en esta spec para validación al aprobar: (1) usar `@tanstack/react-router` en modo basado en código (`createRootRoute`/`createRoute`) sin plugin de codegen en Vite para mantener builds y tests con `createMemoryHistory` 100 % determinísticos; (2) mantener redirección compatible desde URLs heredadas `/?org=&repo=&pr=` de `SPEC-12` y retirar `web/src/lib/url-state.ts`; (3) invocar `POST /api/v1/parse` desde el visor únicamente cuando `doc.preamble_hash !== ""` y cacheado por `doc_tree_hash` para respetar `D-14` sin sobrecargar `parseLimiter` ni tocar el backend Go; (4) incluir la vista de búsqueda híbrida RAG `POST .../search` con envío explícito por formulario y consulta en estado local —fuera de la URL— para conectar directamente con el visor editorial y proteger `searchLimiter`/privacidad; y (5) exigir clic explícito en `Verificar firma e integridad` para `GET .../commits/{commitHash}/verify`.)*

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-27 | Creación del borrador y pase a estado `En revisión` | Tarea `SPEC-18` del taskboard (Hito `v1.0` — Visor Editorial Completo *Warm Paper* e Historial) |
| 2026-12-27 | Aprobación por el líder humano | Inicio de implementación (`ENG-180..ENG-183`) |
| 2026-12-27 | Implementación completa (`ENG-180..ENG-183`) y pase a estado `Implementada` | Cierre de Etapa 18 (`web/` con `@tanstack/react-router`, visor editorial *Warm Paper*, blame, historial Ed25519 y búsqueda RAG) |
