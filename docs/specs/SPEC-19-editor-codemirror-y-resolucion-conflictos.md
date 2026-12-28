# SPEC-19 — Editor CodeMirror 6, Mutaciones Editoriales y Resolución Visual de Conflictos (`web/`)

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 19 — Hito `v1.0` (Editor CodeMirror 6 y Resolución Visual de Conflictos) |
| Tareas | ENG-190, ENG-191, ENG-192, ENG-193 |
| Referencias | `.agents/CONTEXT.md` §2.3, §2.4, §3, §4, §5, §6, §9 (`D-02`, `D-04`, `D-05`, `D-07`, `D-08`, `D-09`, `D-10`, `D-11`, `D-14`, `D-17`), §11 · `GLOSSARY.md` · `SECURITY.md` · `docs/ARQUITECTURA.md` §1, §2, §4, §5, §6, §7 · `ADR-0001` · `ADR-0002` · `ADR-0003` · `ADR-0004` · `SPEC-08` · `SPEC-09` · `SPEC-10` · `SPEC-12` · `SPEC-18` |
| Aprobada por / fecha | Líder humano / 2026-12-27 |

## 1. Contexto y objetivo

Con [`SPEC-18`](./SPEC-18-visor-editorial-warm-paper-e-historial.md), `web/` dispone de un workspace editorial completo de lectura, historial Ed25519, atribución por cláusula y búsqueda híbrida RAG junto a la gobernanza HITL de [`SPEC-12`](./SPEC-12-ui-web-minima-gobernanza-hitl.md). Sin embargo, un miembro con permisos de escritura (`editor`, `approver`, `owner`) todavía depende de la CLI (`lexdag`) para crear una rama de trabajo, editar un documento canónico o `.lexdag/rules.yaml`, abrir una Propuesta de Cambio (PR), cargar evidencias trazables, vincular citas de la Compuerta 1 y resolver conflictos 3-way merge cuando `POST .../prs/{prId}/sync` devuelve `409 MERGE_CONFLICT`.

Además, al auditar el backend existente para resolución de conflictos se identificó una condición estructural del Merkle DAG: `POST .../branches/{branch}/commits` emite confirmaciones lineales de **un solo padre** (`[expected_parent_hash]`), mientras `POST .../prs/{prId}/sync` solo emite confirmaciones de **dos padres** (`[source_head, target_head]`, `is_pure_sync = true`) cuando existen `0` conflictos. Si un usuario resuelve un conflicto eligiendo `ours` o redactando un texto reconciliado mediante un commit de un solo padre, el `LCA(source_head, target_head)` no avanza y el 3-way merge volvería a fallar con `409 MERGE_CONFLICT`.

El objetivo de `SPEC-19` es habilitar el ciclo completo de autoría editorial y resolución visual de conflictos en `web/` —con un único endpoint mínimo habilitador en `lexdagd` y **sin nuevas migraciones SQL ni nuevas consultas `sqlc`**— integrando:

1. **Habilitador mínimo de resolución de conflictos en el DAG (`POST .../prs/{prId}/sync/resolve`):** persiste un commit de resolución de dos padres `[expected_source_head, expected_target_head]` firmado por servidor con `is_pure_sync = false` (inhabilitando autoaprobación del autor en Compuerta 2, `D-10`), CAS sobre `source_branch` y `main`, verificación de cobertura total de conflictos, re-ejecución de checks determinísticos, encolado `rag_contradictions` y auditoría Ed25519.
2. **Editor CodeMirror 6 *Warm Paper* conectado a la fuente única Go (`D-14`):** edición de documentos canónicos Markdown y `.lexdag/rules.yaml` con vista previa estructurada en vivo alimentada exclusivamente por `POST /api/v1/parse` (con *debounce* y cancelación de solicitudes en vuelo) y formateo determinístico de `{#clause-id}` vía `POST /api/v1/format`, sin ningún parser Markdown de vista previa en JavaScript.
3. **Mutaciones editoriales en ramas de trabajo y flujo completo de PRs/Evidencias/Citas desde `web/`:** creación de repositorios y ramas de trabajo (manteniendo bloqueada la escritura directa en `main`), creación/edición/baja de documentos y reglas con CAS, apertura y cierre de PRs, catálogo y carga de evidencias (`clause_ref`, `attachment`, `external_url` vía `multipart/form-data`) y alta/baja de citas directamente en `PRCitationsTab`.
4. **Resolutor visual interactivo de conflictos `sync`:** inspección clara de `(Base LCA, Nuestra rama — ours, Rama main — theirs)` sin diff3 intra-cláusula (`D-05`), carga asistida de `ours`/`theirs` o edición manual en CodeMirror 6 validada en Go, y confirmación atómica contra `POST .../prs/{prId}/sync/resolve`.

## 2. Alcance

- **Incluye:**
  - Extensión pura en `internal/domain/dag`: helper `ThreeWayMergeTreesForResolution(...)` (conservando intacto el contrato existente de `ThreeWayMergeTrees` donde `Documents == nil` cuando hay conflictos) que devuelve, además de `Conflicts[]`, los documentos y reglas **no conflictivos** ya fusionados 3-way para construir el árbol base de resolución sin perder cambios limpios de `main`.
  - Método `ResolveSyncConflicts` en `internal/pr` y endpoint `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/sync/resolve` en `internal/httpapi` (`Huma v2`, `ScopeRepoWrite`, CSRF en cookie, CAS sobre `source_branch` y `main`, `is_pure_sync = false`, auditoría `pr.conflicts_resolved` sin PII), más regeneración atómica de `web/src/lib/api/openapi.json` y `web/src/lib/api/schema.d.ts` (`just web-gen-api`) y pruebas unitarias/integración Go en PostgreSQL 17 real con `-race`.
  - Dependencias mínimas de CodeMirror 6 en `web/package.json` (`@codemirror/state`, `@codemirror/view`, `@codemirror/commands`, `@codemirror/language`, `@codemirror/search`, `@codemirror/lang-markdown`, `@codemirror/lang-yaml`, `@lezer/highlight`) montadas en un componente ligero `CodeMirrorEditor` con tema *Warm Paper* (resaltado sintáctico únicamente; cero parseo AST/preview en JS).
  - Ampliación del cliente HTTP tipado en `web/src/lib/api/client.ts` (sobre `schema.d.ts` regenerado, más helper dedicado `multipart/form-data` con `credentials: "include"` y `X-LexDAG-CSRF: 1` para `POST .../evidence/files`): `formatMarkdown`, `createRepo`, `createBranch`, `createCommit`, `createPR`, `updatePR`, `listEvidence`, `createClauseRefEvidence`, `uploadEvidenceFile`, `addPRCitation`, `deletePRCitation` y `resolvePRSyncConflicts`.
  - Editor Markdown en vista dividida (`CodeMirrorEditor` + Vista Previa Go vía `POST /api/v1/parse` con *debounce* 400 ms y `AbortController` + botón `Formatear IDs` vía `POST /api/v1/format`) para:
    - Editar documentos existentes (`/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey?panel=edit`),
    - Crear documentos nuevos (`/orgs/$orgId/repos/$repoId/branches/$branch/docs/new`),
    - Eliminar documentos existentes con confirmación explícita (`AlertDialog`),
    - Editar, crear o eliminar `.lexdag/rules.yaml` (`/orgs/$orgId/repos/$repoId/branches/$branch/rules?mode=edit`).
  - Mutaciones de repositorio y ramas en `web/`: creación de repositorio en `/orgs/$orgId/repos` (`POST .../repos`), creación de rama de trabajo desde `EditorialSidebar` y desde el aviso en ramas protegidas (`POST .../branches`), y confirmación de cambios con `expected_parent_hash` CAS y firma servidor (`POST .../branches/{branch}/commits`).
  - Creación y cierre de Propuestas de Cambio (`POST .../prs` desde `/prs` y acceso rápido desde ramas de trabajo; `PATCH .../prs/{prId}` `{ status: "closed" }` con confirmación en `PRDetailView`).
  - Catálogo y alta de Evidencias Trazables (`/orgs/$orgId/repos/$repoId/evidence` y selector reutilizable en `PRCitationsTab` soportando `clause_ref`, `attachment` y `external_url`) + alta (`POST .../citations`) y baja (`DELETE .../citations/{citationId}`) interactiva de citas de Compuerta 1 directamente desde `PRCitationsTab`.
  - Workspace visual de resolución de conflictos `sync` (`/orgs/$orgId/repos/$repoId/prs/$prId/conflicts`) enlazado desde `PRDetailView` cuando existen conflictos 3-way, con paneles `(Base, ours, theirs)`, carga de `ours`/`theirs` o edición en CodeMirror 6 + validación Go + envío a `POST .../prs/{prId}/sync/resolve`.
  - Pruebas Go (`RF-1`) y pruebas `Vitest` + Testing Library en `web/` nombradas individualmente por `RF-2`..`RF-7`, preservando todas las pruebas existentes de `SPEC-12` y `SPEC-18`, más validación operativa local contra `lexdagd` + `just seed`.
- **No incluye (y dónde se cubre):**
  - Grafo interactivo Merkle DAG (`@xyflow/react`), despliegue en Cloudflare Pages + Pages Functions `/api/*` y suite E2E Playwright con `check-e2e-quality` → `SPEC-20` (`v1.0`).
  - Firma Ed25519 en navegador con claves privadas de usuario (la clave privada de autor nunca entra al navegador; las confirmaciones creadas desde `web/` se firman con `LEXDAG_SIGNING_KEY` del servidor y las firmas con clave de autor continúan en `lexdag commit --sign` de `SPEC-11`).
  - Diff3 intra-cláusula automático, edición de `.docx`/PDF, WebSockets / colaboración en tiempo real o segundo parser Markdown de vista previa en JS (`react-markdown`, `remark*`, `rehype*`, `marked`, `markdown-it`, `showdown`, `micromark`) → bloqueados en `.agents/CONTEXT.md` §2.4.
  - Nuevas migraciones PostgreSQL `goose`, nuevas tablas SQL o nuevas consultas `sqlc` → no requeridos (`commits`, `commit_documents`, `branches`, `pull_requests`, `pr_checks`, `outbox_jobs` y `audit_logs` ya soportan commits de 2 padres con `is_pure_sync = false`).
  - Administración web de invitaciones, PATs o claves públicas Ed25519 → fuera de `SPEC-19` (disponibles por API/CLI).

## 3. Requisitos funcionales

**RF-1 — Endpoint de resolución de conflictos en el DAG (`POST .../prs/{prId}/sync/resolve`) y contrato OpenAPI sin drift.**

- **Dado** un PR abierto `source_branch → main` donde `main` avanzó causando conflictos 3-way merge (`409 MERGE_CONFLICT` en `POST .../sync`) sobre una o más cláusulas, documentos (`doc_add_add`, `doc_delete_modify`) o `.lexdag/rules.yaml` (`rules_conflict`)
  **Cuando** un principal autorizado con `repo:write` invoca `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/sync/resolve` con `expected_source_head`, `expected_target_head`, `message` y las resoluciones explícitas (`documents`, `deleted_doc_keys`, `rules_yaml`/`delete_rules`)
  **Entonces**:
  1. `dag.ThreeWayMergeTreesForResolution` (100 % puro en `internal/domain/dag`, protegido por `depguard`) calcula determinísticamente los conflictos `Conflicts[]` **y** el conjunto de documentos y reglas no conflictivos ya fusionados 3-way, sin mutar las entradas ni alterar el comportamiento de `dag.ThreeWayMergeTrees`.
  2. Si el PR no está `open` o `source_branch` fue eliminada, responde `409 CONFLICT`; si `expected_source_head` o `expected_target_head` no coinciden con las cabezas vivas de `source_branch` o `main`, responde `409 NON_FAST_FORWARD`; si `LCA == target_head` o si `ThreeWayMergeTreesForResolution` devuelve `0` conflictos, responde `409 CONFLICT` (indicando usar `POST .../sync` para `is_pure_sync = true`).
  3. Valida que **todo objetivo en conflicto** esté cubierto explícitamente (cada `doc_key` conflictivo debe aparecer en `documents` o `deleted_doc_keys`; un conflicto en `.lexdag/rules.yaml` exige `rules_yaml` o `delete_rules`), devolviendo `422 VALIDATION_ERROR` si falta resolver alguno; parsea y hashea todos los documentos/reglas enviados fuera de transacción con `goldmark` + `HashDocV1` + `ParseRules` + `HashTreeV1` (propagando códigos estables del catálogo §7 de `docs/ARQUITECTURA.md`) y conserva intactos los documentos/reglas no conflictivos ya fusionados 3-way.
  4. Firma el commit de resolución con `LEXDAG_SIGNING_KEY` (`signer_type = "server"`, `parent_hashes = [expected_source_head, expected_target_head]`, **`is_pure_sync = false`**), actualiza `source_branch` con `UpdateBranchHeadCAS` verificando dentro de `WithTenantTx` que `main` sigue en `expected_target_head` (rollback y `409 NON_FAST_FORWARD` ante carrera), actualiza `pull_requests` (`base_commit_hash`, `head_commit_hash`), recalcula checks determinísticos (`dangling_refs`, `term_rules`), encola `rag_contradictions` en `outbox_jobs` (notificando post-TX), audita `pr.conflicts_resolved` sin PII ni texto contractual en `audit_logs` y responde `200 OK` con `SyncResult` (`synced: true`, `status: "resolved"`, `is_pure_sync: false`).
  5. Tras la resolución: (a) `FindLCA(new_source_head, target_head) == target_head` y Compuerta 3 pasa a verde con `0` conflictos; (b) toda aprobación anterior al commit de resolución deja de contar en Compuerta 2 (`D-10`) y el autor de la resolución queda inhabilitado para autoaprobarse (`is_pure_sync = false`); (c) el acceso cross-tenant responde `404 RESOURCE_NOT_FOUND`; y (d) `just web-gen-api` actualiza `web/src/lib/api/openapi.json` y `web/src/lib/api/schema.d.ts` con `0` drift.

**RF-2 — Editor CodeMirror 6 *Warm Paper* con vista previa Go debounced (`POST /api/v1/parse`) y formateo (`POST /api/v1/format`).**

- **Dado** un usuario con rol de escritura (`editor`, `approver`, `owner`) abriendo un documento canónico en modo edición o creando un documento nuevo en una rama de trabajo no protegida
  **Cuando** escribe o modifica texto Markdown en el editor CodeMirror 6, detiene la escritura o pulsa **`Formatear IDs`**
  **Entonces**:
  1. Monta CodeMirror 6 en un componente React limpio con tema *Warm Paper* (`JetBrains Mono`, alto contraste AA, foco visible `#1E3A5F`, soporte teclado y `aria-label` accesible) usando `@codemirror/lang-markdown` (y `@codemirror/lang-yaml` para reglas) **únicamente para resaltado sintáctico**, sin ningún parser Markdown de vista previa en JavaScript (`D-14`).
  2. Al editar, espera un *debounce* de **400 ms** tras la última pulsación antes de invocar `POST /api/v1/parse` (`credentials: "include"`, `X-LexDAG-CSRF: 1`), cancelando cualquier solicitud previa en vuelo mediante `AbortController` para evitar respuestas desordenadas o sobrecarga de `parseLimiter`.
  3. El panel de vista previa editorial renderiza exclusivamente la respuesta de Go (`meta`, `terms:`, `preamble`, `clauses[]` en `Newsreader`, `doc_tree_hash` abreviado y `dangling_refs[]`), **sin `dangerouslySetInnerHTML`**; si Go responde con error de dominio (`400`/`422`, p. ej. `MISSING_CLAUSE_ID`, `RAW_HTML_FORBIDDEN`, `UNSUPPORTED_TERM_UNIT`, `INVALID_FRONTMATTER`), exhibe el código y detalle RFC 9457 en una alerta accesible (`role="alert"`) y deshabilita el botón de guardar confirmación hasta corregir el error.
  4. Al pulsar **`Formatear IDs`**, invoca `POST /api/v1/format` con `X-LexDAG-CSRF: 1`: si `changed === true`, actualiza el contenido del editor preservando el historial de deshacer/rehacer y dispara un nuevo análisis en Go; si `changed === false`, informa en español que los encabezados `{#clause-id}` ya están formateados canónicamente.
  5. Ante `429 RATE_LIMIT_EXCEEDED` o `413 INVALID_REQUEST` (o contenido que supere el umbral preventivo de tamaño en cliente), muestra un aviso claro en español sin perder lo editado, pausa el auto-parseo en `429` y ofrece un botón explícito **`Reintentar vista previa`**.

**RF-3 — Mutaciones editoriales desde `web/`: crear repositorio/rama, editar/crear/eliminar documentos y `.lexdag/rules.yaml` con CAS.**

- **Dado** un usuario autenticado observando un repositorio, una rama protegida (`main`) o una rama de trabajo no protegida
  **Cuando** intenta crear un repositorio, crear una rama de trabajo, o confirmar cambios (edición, alta o baja de un documento, o edición/creación/baja de `.lexdag/rules.yaml`)
  **Entonces**:
  1. Para `viewer`, no se muestran botones de creación, edición ni eliminación (la interfaz permanece en solo lectura); para `editor`, `approver` u `owner` (`canWriteRole`), se habilitan los controles editoriales mientras el servidor conserva la autoridad RBAC final.
  2. Sobre una rama protegida (`is_protected === true`, p. ej. `main`), los botones `Editar documento`, `Nuevo documento`, `Eliminar documento` y `Editar reglas` no permiten confirmar directamente en `main`; en su lugar, muestran un aviso claro y el botón **`Crear rama de trabajo`** (evitando `403 PROTECTED_BRANCH_WRITE_FORBIDDEN`).
  3. El formulario **`Crear rama`** (disponible en `EditorialSidebar` y en el aviso de rama protegida) valida en cliente el patrón de un solo segmento `^[a-z0-9][a-z0-9._-]{0,127}$` sin `/` ni `..` ni punto final (`D-17`), envía `POST .../branches` con `{ name, from_branch }` y, tras `201 Created`, invalida `branches` y navega a la nueva rama. En `/orgs/$orgId/repos`, los roles de escritura pueden crear un repositorio vía `POST .../repos` (`slug`, `name`, `description`).
  4. Al confirmar cambios desde el editor de documento (existente o nuevo) o desde el editor YAML de `.lexdag/rules.yaml`, exige un mensaje de confirmación (`1..500` caracteres, con aviso visible de no incluir PII) y muestra una nota informativa transparente indicando que las confirmaciones creadas desde la web se firman con la clave Ed25519 del servidor (`signer_type: "server"`). Envía `POST .../branches/{branch}/commits` con `expected_parent_hash = tree.head_commit_hash` (CAS) y `signature` omitido.
  5. La eliminación de un documento (`deleted_doc_keys: [docKey]`) o de `.lexdag/rules.yaml` (`delete_rules: true`) exige confirmación explícita mediante `AlertDialog` con mensaje de confirmación. Ante `409 NON_FAST_FORWARD`, conserva intacto el borrador del editor, exhibe la alerta RFC 9457 y ofrece recargar el `HEAD` actual; tras `201 Created`, invalida `branches`, `branch-tree`, `branch-doc`, `branch-rules`, `commits`, `prs` y `pr-detail`/`pr-diff` y navega a la vista de lectura resultante.

**RF-4 — Creación y cierre de Propuestas de Cambio (PRs) desde `web/`.**

- **Dado** un repositorio con al menos una rama de trabajo no protegida con cambios respecto a `main` y un usuario con rol `editor`, `approver` u `owner`
  **Cuando** abre el formulario **`Nueva propuesta (PR)`** (desde `/orgs/$orgId/repos/$repoId/prs` o desde el acceso rápido de una rama de trabajo), envía los datos o cierra un PR abierto
  **Entonces**:
  1. El formulario **`Nueva propuesta (PR)`** lista únicamente las ramas con `is_protected === false` (preseleccionando la rama activa si se abrió desde el workspace de una rama), valida título (`1..200` chars) y descripción opcional (`0..4000` chars, sin PII) y envía `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs` con `X-LexDAG-CSRF: 1`.
  2. Ante `201 Created`, invalida `prs` y navega inmediatamente a `/orgs/$orgId/repos/$repoId/prs/$newPrId`, mostrando el estado de las 4 Compuertas de Fusión y el polling condicional de checks pendientes/en ejecución (`SPEC-12`).
  3. Ante `409 CONFLICT` (ya existe un PR abierto para esa rama) o `422 VALIDATION_ERROR` (sin cambios respecto a `main`), muestra el detalle RFC 9457 en español conservando los campos ingresados.
  4. En `PRDetailView`, un PR en estado `open` muestra para `canWriteRole` el botón **`Cerrar propuesta`** protegido por `AlertDialog`, que envía `PATCH .../prs/{prId}` con `{ status: "closed" }`, invalida `pr-detail` y `prs`, y actualiza el estado visual a `Cerrada` (nunca expone transición a `merged` por `PATCH`).

**RF-5 — Catálogo y carga de Evidencias Trazables (`clause_ref`, `attachment`, `external_url`) y gestión de Citas (Compuerta 1) en `web/`.**

- **Dado** un repositorio contractual con cambios sustantivos pendientes de cita en la Compuerta 1 de un PR abierto
  **Cuando** el usuario con rol `editor`, `approver` u `owner` accede a `/orgs/$orgId/repos/$repoId/evidence` o opera dentro de la pestaña `Citas y evidencias` de `PRDetailView`
  **Entonces**:
  1. La vista **`Evidencias`** (`/orgs/$orgId/repos/$repoId/evidence`, accesible desde `TopBar`) lista el catálogo del repositorio vía `GET .../evidence?kind=...` con filtro (`Todas`, `Cláusula interna`, `Adjunto`, `URL externa`), mostrando título, tipo, `content_sha256` copiable, referencia interna o `content_type`/`byte_size` y enlace seguro `download` para `attachment`/`external_url`.
  2. Ofrece un formulario por pestañas/selector para registrar cualquiera de los 3 tipos de evidencia (`SPEC-09`):
     - `clause_ref` → `POST .../evidence/clause-refs` (`title`, `description`, `ref_commit_hash`, `ref_doc_key`, `ref_clause_id`),
     - `attachment` → `POST .../evidence/files` (`multipart/form-data`, `X-LexDAG-CSRF: 1`, `kind=attachment`, `file`, `title`, `description`),
     - `external_url` → `POST .../evidence/files` (`multipart/form-data`, `X-LexDAG-CSRF: 1`, `kind=external_url`, `source_url`, `file`, `title`, `description`),
     mostrando `content_sha256` devuelto por el servidor al crearse y manejando `413 INVALID_REQUEST` / `422 VALIDATION_ERROR` en español.
  3. En `PRCitationsTab` de un PR `open` (para `canWriteRole`), cada clave pendiente de `gates.gate1_citations.missing_target_keys` cuenta con acción directa **`Vincular evidencia`** (además de un formulario para elegir cualquier `target_key`, seleccionar una evidencia existente del catálogo del repositorio o registrar una nueva en línea, y añadir una nota opcional de hasta 500 caracteres) que ejecuta `POST .../prs/{prId}/citations`.
  4. Cada cita listada en un PR `open` (para `canWriteRole`) ofrece la acción **`Eliminar cita`** (`DELETE .../prs/{prId}/citations/{citationId}`) con confirmación accesible; tras añadir o eliminar una cita, invalida `pr-detail` y `prs` actualizando inmediatamente el estado de la Compuerta 1 en `MergeGatesBar`. Para `viewer` o PRs `merged`/`closed`, `PRCitationsTab` permanece en solo lectura.

**RF-6 — Resolución visual interactiva de conflictos `sync` en `web/`.**

- **Dado** un PR abierto con conflictos 3-way merge (`diff.has_conflicts === true` o respuesta `409 MERGE_CONFLICT` al ejecutar `Sincronizar con main`)
  **Cuando** el usuario con rol `editor`, `approver` u `owner` abre **`Resolver conflictos visualmente`** (`/orgs/$orgId/repos/$repoId/prs/$prId/conflicts`), revisa `(Base, ours, theirs)`, prepara la versión final de cada archivo conflictivo y confirma la resolución
  **Entonces**:
  1. `PRDetailView` muestra el botón **`Resolver conflictos visualmente`** tanto en la alerta `409 MERGE_CONFLICT` tras pulsar `Sincronizar con main` como en el aviso de conflictos de `PRDiffTab` (cuando el PR está `open` y el rol es `canWriteRole`), preservando la guía CLI como alternativa informativa.
  2. La vista `/orgs/$orgId/repos/$repoId/prs/$prId/conflicts` consulta `GET .../prs/{prId}` y `GET .../prs/{prId}/diff`, agrupa `diff.conflicts[]` por archivo (`doc_key` o `.lexdag/rules.yaml`) y presenta cada conflicto con `conflictKindLabel(kind)`, `target` y sus tres bloques en texto escapado plano (`Base (LCA)`, `Nuestra rama (ours)`, `Rama main (theirs)`), **sin auto-merge ni diff3 intra-cláusula (`D-05`)**.
  3. Para cada archivo conflictivo, el usuario puede: (a) **`Cargar versión de nuestra rama (ours)`** (`GET .../branches/{source_branch}/documents/{docKey}` o `.../rules`), (b) **`Cargar versión de main (theirs)`** (`GET .../branches/main/documents/{docKey}` o `.../rules`), (c) editar y reconciliar libremente el contenido en `CodeMirrorEditor` con vista previa Go debounced (`POST /api/v1/parse`) y **`Formatear IDs`** (`POST /api/v1/format`) para documentos Markdown, o (d) marcar el archivo/reglas para eliminación explícita (`deleted_doc_keys` / `delete_rules`).
  4. El botón **`Confirmar resolución y sincronizar`** permanece deshabilitado hasta que todos los archivos en conflicto tengan una resolución válida (con parseo Go sin errores en los documentos editados) y exista un mensaje de confirmación (`1..500` caracteres, sin PII). Al confirmar, ejecuta `POST .../prs/{prId}/sync/resolve` con `expected_source_head = diff.source_head_hash` y `expected_target_head = diff.target_head_hash`.
  5. Ante `200 OK`, invalida `pr-detail`, `pr-diff`, `prs`, `branches`, `branch-tree`, `branch-doc`, `branch-rules` y `commits`, navega de vuelta a `/orgs/$orgId/repos/$repoId/prs/$prId` y muestra un aviso claro confirmando que los conflictos se cerraron con un commit de 2 padres (`is_pure_sync: false`), que Compuerta 3 quedó desbloqueada y que el nuevo `head` exige aprobación de un aprobador elegible (`D-10`). Ante `409 NON_FAST_FORWARD`, conserva el contenido editado en pantalla y muestra la alerta RFC 9457 con botón para recargar las cabezas vigentes.

**RF-7 — Accesibilidad *Warm Paper*, pruebas automatizadas (Go + `Vitest`), guardrails y validación operativa local.**

- **Dado** el backend ampliado (`POST .../sync/resolve`) y las vistas editoriales/resolución implementadas en `web/`
  **Cuando** se ejecutan las suites de pruebas, el chequeo de *no-drift* de OpenAPI, los guardrails de arquitectura y la verificación operativa local contra `lexdagd` + `just seed`
  **Entonces**:
  1. Todas las nuevas pantallas y diálogos respetan la estética *Warm Paper* (`#FAF8F4` lienzo, `#1E2028` tinta, `Newsreader` en vista previa contractual, `JetBrains Mono` en editor/hashes/YAML, contraste WCAG AA ≥ 4.5:1 y bordes de control ≥ 3:1), navegación por teclado, `aria-live`, `role="alert"` y confirmación accesible mediante `AlertDialog` en acciones destructivas.
  2. La suite Go (`go test -race ./...` + integración PostgreSQL 17 real) verifica `RF-1` (`ThreeWayMergeTreesForResolution`, `ResolveSyncConflicts`, `POST .../sync/resolve`, CAS, `is_pure_sync = false`, elegibilidad Gate 2, fusión posterior en `main`, cross-tenant `404` y `VerifyOrgAuditChain`).
  3. La suite `Vitest` + Testing Library en `web/` verifica individualmente `RF-2`, `RF-3`, `RF-4`, `RF-5`, `RF-6` y `RF-7` (incluyendo *debounce* con temporizadores controlados, carga `multipart/form-data` con `X-LexDAG-CSRF: 1` y flujo de resolución de conflictos), manteniendo en verde todas las pruebas existentes de `SPEC-12` y `SPEC-18`.
  4. `just check-spec`, `just check-guardrails` (confirmando `0` parsers Markdown JS prohibidos en `web/package.json`), `just ci`, `just test-integration` y `just web-ci` (`web-check-api-drift` en `0` diferencias, `typecheck`, `test`, `build`) terminan con código `0`.
  5. Se valida operativamente en local (`lexdagd` + PostgreSQL 17 + MinIO + `just seed` + `just web-dev`) el flujo completo desde navegador: crear rama → editar documento con vista previa Go + `Formatear IDs` → guardar commit → abrir PR → subir evidencia + vincular cita → generar y resolver visualmente un conflicto con `main` → verificar Compuerta 3 en verde.

## 4. Reglas de negocio

- **Fuente única de verdad en Go (`D-14`):** CodeMirror 6 (`@codemirror/lang-markdown`) ofrece exclusivamente resaltado sintáctico durante la edición. Toda vista previa, extracción de `terms:`, `#preambulo`, `clauses[]`, `doc_tree_hash`, `dangling_refs` y detección de errores sintácticos/semánticos proviene de `POST /api/v1/parse`, y el formateo canónico proviene de `POST /api/v1/format`.
- **Respeto a `parseLimiter` y Render Free (`docs/ARQUITECTURA.md` §6):** el editor aplica *debounce* de 400 ms, omite solicitudes duplicadas para el mismo texto ya analizado, cancela llamadas obsoletas con `AbortController` y detiene el auto-parseo tras `429 RATE_LIMIT_EXCEEDED` hasta acción explícita del usuario. Ninguna vista nueva habilita polling periódico.
- **Integridad del DAG y elegibilidad HITL en resolución de conflictos (`D-10`, `ADR-0002`, `ADR-0003`):**
  - Todo commit producido por `POST .../prs/{prId}/sync/resolve` tiene `parent_hashes = [expected_source_head, expected_target_head]`, `signer_type = "server"` e **`is_pure_sync = false`**.
  - Al tener `is_pure_sync = false`, su `author_id` cuenta como contribuyente sustantivo en `governance.ResolveApproverEligibility` (no puede autoaprobar el PR), y al avanzar `head_commit_hash` cualquier aprobación previa queda automáticamente invalidada.
  - Al cubrir todos los conflictos con CAS sobre ambas cabezas (`source_branch` y `main`), el servidor garantiza que el resultado incorpora los cambios no conflictivos de `main` y cierra el conflicto en el DAG (`LCA == target_head`).
- **Ramas protegidas y firma transparente desde web (`D-03`, `D-17`):** nunca se permite confirmar cambios directos en `main` (`is_protected === true`). Las confirmaciones originadas desde el editor web omiten `signature` y se firman con `LEXDAG_SIGNING_KEY` (`signer_type = "server"`), comunicándolo explícitamente al usuario; las claves privadas Ed25519 de autor jamás se importan ni almacenan en el navegador.
- **No pérdida de borrador ante CAS (`409 NON_FAST_FORWARD`) o error de red:** si `POST .../commits` o `POST .../sync/resolve` falla por avance concurrente o error recuperable, el estado del editor se preserva intacto en memoria para evitar pérdida de trabajo editorial.
- **Privacidad (Ley 1581, `.agents/CONTEXT.md` §6):** formularios de commit, PR, evidencias y resolución recuerdan no ingresar PII en cláusulas, mensajes ni descripciones. `audit_logs.metadata` de `pr.conflicts_resolved` registra únicamente identificadores técnicos y hashes (`repo_id`, `pr_id`, `commit_hash`, `previous_head`, `target_head_hash`, `resolved_doc_count`, `deleted_doc_count`, `rules_updated`).
- **Idioma 100 % español (`D-02`):** toda etiqueta, botón, plantilla inicial de documento, diálogo de confirmación, ayuda y error visible en `web/` se redacta en español.

## 5. Contrato de API / Interfaces

### 5.1 Dominio puro Go (`internal/domain/dag`)

```go
// ThreeWayMergeTreesForResolution ejecuta el mismo análisis 3-way determinístico que
// ThreeWayMergeTrees pero conserva en Documents/RawMarkdown/Rules/RulesYAML/HasRules
// todos los documentos y reglas NO conflictivos ya fusionados, junto con Conflicts[]
// ordenados, para permitir que el servicio de resolución aplique encima únicamente
// las resoluciones explícitas del usuario.
func ThreeWayMergeTreesForResolution(
	baseDocs, oursDocs, theirsDocs map[string]*clause.Document,
	baseRules, oursRules, theirsRules *RuleSet,
	baseRulesYAML, oursRulesYAML, theirsRulesYAML string,
) (TreeMergeResult, error)
```

### 5.2 Nuevo endpoint REST en `lexdagd` (`internal/httpapi`, Huma v2)

- **`POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/sync/resolve`**
  - `OperationID`: `org-prs-sync-resolve`
  - Seguridad: `sessionCookie` (+ CSRF) o `bearerAuth`; `ScopeRepoWrite`.
  - Cuerpo JSON:
    ```json
    {
      "expected_source_head": "<64-hex>",
      "expected_target_head": "<64-hex>",
      "message": "Resolución de conflictos de SLA con main",
      "documents": [{ "markdown": "---\ndoc_key: sla\n..." }],
      "deleted_doc_keys": [],
      "rules_yaml": null,
      "delete_rules": false
    }
    ```
  - Respuesta `200 OK`: `pr.SyncResult` (`synced: true`, `status: "resolved"`, `is_pure_sync: false`, `commit_hash`, `target_head_hash`, `lca_commit_hash`, `checks`).
  - Errores estables (`docs/ARQUITECTURA.md` §7): `400` (`INVALID_FRONTMATTER`, `MISSING_REQUIRED_METADATA`, `INVALID_DOC_KEY`, `DUPLICATE_DOC_KEY`, `MISSING_CLAUSE_ID`, `INVALID_CLAUSE_ID`, `EMPTY_HEADING`, `DUPLICATE_CLAUSE_ID`, `SETEXT_HEADING_FORBIDDEN`, `NESTED_HEADING_FORBIDDEN`, `RAW_HTML_FORBIDDEN`, `UNSAFE_LINK_SCHEME`, `UNSUPPORTED_TERM_UNIT`, `INVALID_RULES_FILE`, `INVALID_REQUEST`), `401 UNAUTHORIZED`, `403 FORBIDDEN` / `CSRF_VALIDATION_FAILED`, `404 RESOURCE_NOT_FOUND`, `409 CONFLICT` / `NON_FAST_FORWARD` / `MULTIPLE_LCA_DETECTED` / `NO_COMMON_ANCESTOR`, `422 VALIDATION_ERROR` / `MAX_HEADING_DEPTH_EXCEEDED`.

### 5.3 Rutas frontend nuevas y ampliadas (`web/src/router.tsx`)

| Ruta | Search params tipados | Vista / Comportamiento |
| --- | --- | --- |
| `/orgs/$orgId/repos/$repoId/branches/$branch/docs/$docKey` | `clause?: string`, `panel?: "reader" \| "blame" \| "edit"` | Visor editorial, Atribución (Blame) y **Editor CodeMirror 6 + Vista Previa Go** (`panel=edit`, solo ramas no protegidas) |
| `/orgs/$orgId/repos/$repoId/branches/$branch/docs/new` | — | Creación de nuevo documento canónico con CodeMirror 6 + Vista Previa Go + confirmación CAS |
| `/orgs/$orgId/repos/$repoId/branches/$branch/rules` | `mode?: "view" \| "edit"` | Visor y **editor YAML CodeMirror 6** de `.lexdag/rules.yaml` (`mode=edit`, solo ramas no protegidas) |
| `/orgs/$orgId/repos/$repoId/evidence` | `kind?: "clause_ref" \| "attachment" \| "external_url"` | Catálogo de evidencias trazables del repositorio y registro (`clause_ref`, `attachment`, `external_url`) |
| `/orgs/$orgId/repos/$repoId/prs/$prId/conflicts` | — | **Resolutor visual interactivo de conflictos `sync`** (`(Base, ours, theirs)` + CodeMirror 6 + `POST .../sync/resolve`) |

*(Se preservan intactas las 10 rutas de `SPEC-18` y la redirección compatible de `SPEC-12`.)*

### 5.4 Endpoints REST existentes adicionales consumidos por `web/`

| Operación UI | Método y ruta | Mutación / CSRF | Códigos de error relevantes (`docs/ARQUITECTURA.md` §7) |
| --- | --- | --- | --- |
| Formatear `{#clause-id}` (Go) | `POST /api/v1/format` | `X-LexDAG-CSRF: 1` | `400 INVALID_FRONTMATTER` / `SETEXT_HEADING_FORBIDDEN`, `401`, `413`, `429 RATE_LIMIT_EXCEEDED` |
| Crear repositorio | `POST /api/v1/orgs/{orgId}/repos` | `X-LexDAG-CSRF: 1` | `403 FORBIDDEN`, `409 CONFLICT`, `422 VALIDATION_ERROR` |
| Crear rama de trabajo | `POST /api/v1/orgs/{orgId}/repos/{repoId}/branches` | `X-LexDAG-CSRF: 1` | `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `409 CONFLICT`, `422 VALIDATION_ERROR` |
| Confirmar cambios (CAS, firma servidor) | `POST /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/commits` | `X-LexDAG-CSRF: 1` | `400` parser/reglas, `403 PROTECTED_BRANCH_WRITE_FORBIDDEN` / `FORBIDDEN`, `409 NON_FAST_FORWARD`, `422 VALIDATION_ERROR` |
| Abrir PR | `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs` | `X-LexDAG-CSRF: 1` | `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `409 CONFLICT`, `422 VALIDATION_ERROR` |
| Cerrar / editar PR | `PATCH /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}` | `X-LexDAG-CSRF: 1` | `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `409 CONFLICT`, `422 VALIDATION_ERROR` |
| Listar evidencias | `GET /api/v1/orgs/{orgId}/repos/{repoId}/evidence?kind=...` | Lectura | `401 UNAUTHORIZED`, `404 RESOURCE_NOT_FOUND` |
| Registrar evidencia `clause_ref` | `POST /api/v1/orgs/{orgId}/repos/{repoId}/evidence/clause-refs` | `X-LexDAG-CSRF: 1` | `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `422 VALIDATION_ERROR` |
| Subir evidencia `attachment` / `external_url` | `POST /api/v1/orgs/{orgId}/repos/{repoId}/evidence/files` | `multipart/form-data` + `X-LexDAG-CSRF: 1` | `400 INVALID_REQUEST`, `403 FORBIDDEN`, `413 INVALID_REQUEST`, `422 VALIDATION_ERROR` |
| Añadir cita (Compuerta 1) | `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/citations` | `X-LexDAG-CSRF: 1` | `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `409 CONFLICT`, `422 VALIDATION_ERROR` |
| Eliminar cita | `DELETE /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/citations/{citationId}` | `X-LexDAG-CSRF: 1` | `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `409 CONFLICT` |
| Resolver conflictos `sync` (2 padres) | `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/sync/resolve` | `X-LexDAG-CSRF: 1` | Ver §5.2 |

## 6. Modelo de datos

No aplica — no se agregan nuevas tablas, columnas, índices ni migraciones `goose`. La restricción `commits_is_pure_sync_server_two_parents_chk` creada en `0008_pull_requests_and_gates.sql` (`CHECK (NOT is_pure_sync OR (signer_type = 'server' AND cardinality(parent_hashes) = 2))`) ya permite almacenar confirmaciones de resolución de dos padres con `signer_type = 'server'` e `is_pure_sync = false`, y `pull_requests`, `pr_checks`, `outbox_jobs` y `audit_logs` se actualizan reutilizando las consultas `sqlc` existentes.

## 7. Interfaz

### 7.1 Evolución del workspace editorial (*Warm Paper*)

1. **`TopBar`:** agrega la pestaña **`Evidencias`** (`/orgs/$orgId/repos/$repoId/evidence`) junto a `Documentos`, `Propuestas (PRs)`, `Historial` y `Buscar` manteniendo `aria-current="page"`.
2. **`EditorialSidebar` y cabecera documental:**
   - Botón **`+ Nueva rama`** junto al selector de rama (solo `canWriteRole`), botón **`+ Nuevo documento`** en el árbol cuando la rama no está protegida, y botón rápido **`Abrir PR`** sobre ramas de trabajo no protegidas.
   - En `DocumentViewerPage`: el alternador segmentado incorpora **`Editar`** (`panel=edit`) cuando la rama no está protegida y el rol es `canWriteRole`; si la rama es protegida (`main`), muestra una franja discreta con **`Crear rama de trabajo para editar`**.
3. **Vista dividida Editor CodeMirror 6 + Vista Previa Go (`panel=edit` y `/docs/new`):**
   - Barra de herramientas superior: indicador de estado del análisis Go (`Válido · <doc_tree_hash>`, `Analizando…`, `Error de sintaxis/dominio` o `Límite de tasa alcanzado`), botón **`Formatear IDs`**, botón **`Eliminar documento`** (en edición de documento existente, con `AlertDialog`), campo de mensaje de confirmación y botón primario **`Guardar confirmación`**, más nota compacta de firma servidor y cero PII.
   - Columna izquierda: `CodeMirrorEditor` con tema *Warm Paper* (`#FFFFFF` hoja, borde `#8F8677`, números de línea discretos `#8A8275`, selección cálida `#DCE6F2`, tipografía `JetBrains Mono`).
   - Columna derecha: vista previa editorial *Warm Paper* generada exclusivamente con los datos de `POST /api/v1/parse` (`terms:`, `#preambulo`, cláusulas en `Newsreader`, chips de referencias y alertas `dangling_refs`). En pantallas angostas alterna mediante pestañas `Editor` | `Vista previa Go`.
4. **Editor de `.lexdag/rules.yaml` (`/rules?mode=edit`):** `CodeMirrorEditor` en modo YAML + campo de mensaje + botones **`Guardar reglas`** y **`Eliminar reglas`** (con `AlertDialog`) sobre ramas no protegidas.
5. **Vista `Evidencias` y `PRCitationsTab` interactiva:** catálogo filtrable + panel de alta (`Cláusula interna` / `Adjunto` / `URL externa`) y vinculación/eliminación en un clic para cada `missing_target_key` de Compuerta 1 dentro del PR.
6. **Resolutor Visual de Conflictos (`/prs/$prId/conflicts`):**
   - Cabecera con resumen del PR, indicador `Resueltos X de N archivos`, enlace para volver al PR y botón **`Confirmar resolución y sincronizar`**.
   - Lista lateral o superior de archivos en conflicto con insignia de estado (`Pendiente` / `Listo` / `Con error Go`).
   - Panel principal por archivo: tarjetas de los conflictos reportados (`Base (LCA)`, `Nuestra rama (ours)`, `Rama main (theirs)` con etiquetas e iconos accesibles), barra de acciones (`Cargar ours`, `Cargar theirs`, `Marcar para eliminación`, `Formatear IDs`) y `CodeMirrorEditor` + estado de validación Go en vivo.

## 8. Seguridad y privacidad

- **Autoridad del servidor y preservación HITL (`ADR-0003`):** los controles de edición, creación de ramas/PRs/evidencias, citas y resolución de conflictos se ocultan en UI a `viewer`, pero el backend siempre valida sesión opaca + CSRF (`X-LexDAG-CSRF: 1` + `Origin`) y rol vivo en BD (`ScopeRepoWrite`, `ScopePRDraft`, `ScopeEvidenceWrite`). Ninguna pantalla de `SPEC-19` altera ni relaja la barrera HITL de `approve`/`merge` (siguen exigiendo sesión humana `approver`/`owner` y elegibilidad sin autoaprobación; `sync/resolve` marca `is_pure_sync = false` explícitamente).
- **Cero claves privadas ni secretos en navegador:** `web/` nunca solicita, almacena ni procesa claves privadas Ed25519 ni tokens PAT; sigue operando exclusivamente con cookie `HttpOnly` *first-party* (`credentials: "include"` y borrado estricto de `Authorization`).
- **Carga segura `multipart/form-data`:** el cliente no fuerza el encabezado `Content-Type` al enviar `FormData` (permitiendo al navegador construir el `boundary`), adjunta `X-LexDAG-CSRF: 1` y depende de la validación de MIME, límite de bytes (`MaxEvidenceBytes + 64 KiB`), cálculo SHA-256 en servidor y descarga `Content-Disposition: attachment` implementados en `SPEC-09`.
- **Cero XSS:** tanto la vista previa en vivo (`POST /api/v1/parse`) como los paneles `(Base, ours, theirs)` del resolutor renderizan texto plano React escapado sin `dangerouslySetInnerHTML`.
- **Cero PII en logs y auditoría:** el nuevo evento `pr.conflicts_resolved` en `audit_logs` solo almacena IDs, hashes y contadores; nunca registra texto contractual, títulos ni mensajes de confirmación.

## 9. Pruebas

Cada requisito funcional se verifica individualmente con pruebas nombradas por su identificador `RF-n` (sin rangos):

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria + Integración Go (PostgreSQL 17 real, `-race`) | `RF-1: ThreeWayMergeTreesForResolution y POST /prs/{prId}/sync/resolve resuelven conflictos con commit de 2 padres is_pure_sync=false, CAS, validacion completa, inhabilitacion de autoaprobacion en Gate 2, merge limpio posterior, cross-tenant 404 y VerifyOrgAuditChain` |
| RF-2 | Componente (`Vitest` + Testing Library + fake timers) | `RF-2: editor CodeMirror 6 Warm Paper con debounce 400ms hacia POST /api/v1/parse, cancelacion en vuelo, vista previa Go sin parser JS, boton Formatear IDs hacia POST /api/v1/format y manejo de 400/429` |
| RF-3 | Componente (`Vitest` + `createMemoryHistory`) | `RF-3: mutaciones editoriales web con bloqueo de rama protegida main, creacion de repositorio y rama, creacion/edicion/baja de documento y rules.yaml con CAS 409 preservando borrador y solo lectura para viewer` |
| RF-4 | Componente (`Vitest` + `createMemoryHistory`) | `RF-4: creacion de propuesta de cambio desde ramas no protegidas con navegacion al detalle, manejo de 409/422 y cierre de PR abierto con AlertDialog` |
| RF-5 | Componente (`Vitest` + `createMemoryHistory`) | `RF-5: catalogo y alta de evidencias clause_ref, attachment y external_url multipart con CSRF y gestion interactiva de alta/baja de citas en PRCitationsTab actualizando Compuerta 1` |
| RF-6 | Componente (`Vitest` + `createMemoryHistory`) | `RF-6: resolutor visual de conflictos sync con paneles base/ours/theirs, carga de ours/theirs o edicion CodeMirror validada en Go, envio a POST /sync/resolve, preservacion ante 409 NON_FAST_FORWARD y retorno al PR` |
| RF-7 | Regresión + Guardrails + CI + Operativa local | `RF-7: accesibilidad Warm Paper, regresion SPEC-12 y SPEC-18, check-guardrails sin parsers Markdown JS, web-ci sin drift de OpenAPI, ci/test-integration en verde y flujo editorial+conflictos verificado en local contra lexdagd+seed` |

## 10. Fuera de alcance y decisiones diferidas

- Grafo interactivo Merkle DAG con `@xyflow/react`, despliegue en Cloudflare Pages + Pages Functions `/api/*` (cookies *first-party* en producción) y suite Playwright con `check-e2e-quality` → `SPEC-20` (`v1.0`).
- Firma criptográfica en cliente con clave personal Ed25519 desde navegador (p. ej. WebCrypto) → diferido fuera de v1 (permanece en `lexdag commit --sign`).
- Diff3 intra-cláusula automático, edición de `.docx`/PDF, WebSockets / edición colaborativa en tiempo real y tema oscuro → bloqueados en `.agents/CONTEXT.md` §2.4 y `SPEC-12`.
- Administración web de invitaciones, PATs o claves públicas Ed25519 → fuera de `SPEC-19` (cubiertos por API y CLI).

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión. *(Concreciones técnicas propuestas en esta spec para validación al aprobar: (1) añadir el endpoint mínimo `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/sync/resolve` en `lexdagd` —junto con `dag.ThreeWayMergeTreesForResolution`, sin nuevas migraciones SQL ni consultas `sqlc`— como único mecanismo matemáticamente válido en el Merkle DAG para cerrar conflictos con un commit de 2 padres `[source_head, target_head]` e `is_pure_sync = false` cuando el usuario elige `ours` o redacta una reconciliación manual, replicando el precedente acotado de `SPEC-11` (`GET .../blame`) y `SPEC-12` (`lexdagd openapi`); (2) montar CodeMirror 6 directamente con los paquetes oficiales mínimos `@codemirror/*` en un componente React 19 sin wrappers de terceros, usando `@codemirror/lang-markdown` estrictamente para resaltado sintáctico mientras la vista previa y el formateo siguen 100 % en Go (`D-14`); (3) fijar *debounce* de 400 ms con `AbortController` en `POST /api/v1/parse` y pausa automática tras `429` para cuidar `parseLimiter` en Render Free; (4) firmar las confirmaciones originadas desde `web/` con la clave del servidor (`signer_type = "server"`, omitiendo `signature` según `SPEC-08`) con aviso visible al usuario, evitando manejar claves privadas en el navegador; y (5) incluir la vista `/orgs/$orgId/repos/$repoId/evidence` en `TopBar` y la gestión directa de citas en `PRCitationsTab` para cerrar el ciclo de Compuerta 1 desde la web.)*

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-27 | Creación del borrador y pase a estado `En revisión` | Tarea `SPEC-19` del taskboard (Hito `v1.0` — Editor CodeMirror 6, Mutaciones Editoriales y Resolución Visual de Conflictos) |
| 2026-12-27 | Aprobación humana (`Aprobada`) | Inicio de implementación de `ENG-190..ENG-193` |
| 2026-12-27 | Implementación completa y verificación (`Implementada`) | `ENG-190..ENG-193` completadas: `dag.ThreeWayMergeTreesForResolution`, `POST .../sync/resolve`, CodeMirror 6 *Warm Paper* con vista previa Go (`POST /api/v1/parse` + `POST /api/v1/format`), mutaciones editoriales CAS, catálogo de evidencias y citas Gate 1 interactivas, resolutor visual de conflictos, `just web-ci` 24/24 PASS, `golangci-lint` 0 issues, `go test -race ./...` PASS e integración PostgreSQL 17 `:5434` + MinIO `:9002` PASS |
