# SPEC-10 — Propuestas de Cambio (PRs), Sincronización con Conflictos y 4 Compuertas de Fusión (Merge Gates) con CAS

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 10 — Hito `v0.2` (PRs, Conflictos `sync` y 4 Merge Gates CAS) |
| Tareas | ENG-100, ENG-101, ENG-102, ENG-103 |
| Referencias | `.agents/CONTEXT.md` §2.2, §2.4, §3, §4, §6, §9 (`D-03`, `D-04`, `D-06`, `D-07`, `D-08`, `D-09`, `D-10`, `D-11`, `D-16`, `D-17`), §11 · `GLOSSARY.md` · `SECURITY.md` · `docs/ARQUITECTURA.md` §2, §3, §4, §5, §6, §7 · `ADR-0001` · `ADR-0002` · `ADR-0003` · `ADR-0004` · `SPEC-04` · `SPEC-06` · `SPEC-07` · `SPEC-08` · `SPEC-09` |
| Aprobada por / fecha | Sebastián Tunjuelo / 2026-12-25 |

## 1. Contexto y objetivo

Con el aislamiento multi-tenant RLS (`SPEC-06`), la autenticación por sesiones opacas/PATs/HITL (`SPEC-07`), el versionado de repositorios y confirmaciones firmadas (`SPEC-08`) y el catálogo inmutable de evidencias trazables en S3/MinIO (`SPEC-09`) definidos, esta especificación cierra el motor central de gobernanza de `lexdagd` en `v0.2`: las **Propuestas de Cambio (Pull Requests)** `rama → main`, la **sincronización con detección explícita de conflictos** y las **4 Compuertas de Fusión (Merge Gates) *fail-closed* con CAS**.

El objetivo es materializar en dominio puro (`internal/domain/dag` e `internal/domain/governance`), persistencia multi-tenant (`FORCE ROW LEVEL SECURITY`) y capa HTTP (`Huma v2` + RFC 9457):

1. La fusión 3-way determinística a nivel de **árbol de repositorio completo** (`ThreeWayMergeTrees`, cubriendo documentos añadidos/eliminados/modificados y `.lexdag/rules.yaml`) sobre el núcleo de `SPEC-04` ([`ADR-0002`](../adr/0002-semantica-ast-diff-y-3way-merge.md)), sin diff3 intra-cláusula.
2. El motor puro de evaluación *fail-closed* de las **4 Compuertas de Fusión** (`D-10`) y el cálculo canónico de **`gate_attestation_hash`** (`lexdag-gate-attestation-v1`, [`ADR-0001`](../adr/0001-hashing-canonico-y-firmas-ed25519.md)):
   - **Compuerta 1 (Citas verificables):** todo cambio sustantivo (`Added`/`Modified`/`Removed`/`MetadataChanged`/`TermChanged`/`PreambleChanged` (`#preambulo`)/`RulesChanged` (`.lexdag/rules.yaml`) y `Moved` cross-padre/doc) respaldado por al menos una evidencia trazable en `evidence_items`; el reordenamiento puro de hermanas con renumeración bajo el mismo padre no exige cita.
   - **Compuerta 2 (Aprobación humana HITL):** al menos una aprobación vigente sobre el `head_commit_hash` actual emitida desde sesión humana opaca en interfaz web (`ADR-0003`) por un aprobador elegible cuyo rol vivo en `memberships` siga concediendo `pr:review`, y cero `changes_requested` vigentes; la exclusión de commits puros de `sync` aplica **únicamente** a la elegibilidad del aprobador y nunca conserva aprobaciones previas tras cambiar `head` (`D-10`).
   - **Compuerta 3 (Cero conflictos 3-way merge):** LCA único y `ThreeWayMergeTrees` + `RenderDocument` sin conflictos ni exceso de profundidad `######`.
   - **Compuerta 4 (Verificaciones determinísticas resueltas sin críticos):** `dangling_refs` y `term_rules` en estado `passed` con `critical_count = 0` para el par vigente `(head_commit_hash, target_commit_hash)` y cero checks pendientes/fallidos (preparado para enchufar `rag_contradictions` en `SPEC-13` y `SPEC-14`).
3. La operación idempotente `POST .../prs/{prId}/merge` (exclusiva de sesión humana web + CSRF) con 3-way merge calculado fuera de transacción, actualización *compare-and-swap* (CAS) sobre la rama protegida `main`, confirmación de fusión firmada por el servidor con `gate_attestation_hash` y trazabilidad en `audit_logs`.

## 2. Alcance

- **Incluye:**
  - Extensión pura en `internal/domain/dag`: `ThreeWayMergeTrees` (3-way merge completo sobre mapas de documentos + `.lexdag/rules.yaml`, produciendo conflictos tipados con `doc_key`, `kind`, `target`, `base`, `ours`, `theirs` y validando `RenderDocument` sin mutar entradas), con pruebas TDD y `pgregory.net/rapid`.
  - Extensión pura en `internal/domain/governance` (`depguard` puro, sin infraestructura): `ExtractSubstantiveChanges`, `ValidateTargetKey`, `ResolveApproverEligibility`, `EvaluateMergeGates` y `HashGateAttestationV1` (`lexdag-gate-attestation-v1`), con pruebas TDD y `pgregory.net/rapid`.
  - Migraciones incrementales `goose` (`0008_pull_requests_and_gates.sql` y `0009_pull_requests_rls_and_grants.sql`): columna `is_pure_sync` en `commits` (con `CHECK` que exige `signer_type = 'server'` y 2 padres), tablas multi-tenant `pull_requests`, `pr_citations`, `pr_reviews` y `pr_checks`, todas con `ENABLE` + `FORCE ROW LEVEL SECURITY`, FKs compuestas por `(organization_id, repo_id, ...)`, políticas RLS y permisos mínimos para `lexdag_app` (incluyendo `pr_reviews` append-only sin `UPDATE`/`DELETE`), más consultas `sqlc` en `internal/storage/postgres/queries/pull_requests.sql` (sin `SELECT *` ni `RETURNING *`, usando `::text::jsonb`).
  - Paquete de aplicación `internal/pr` (`pr.Service`): alta/listado/consulta/actualización/cierre de PRs `rama → main`, diff estructural y vista previa de conflictos, `Sync` con commit puro `is_pure_sync = true` o `409 MERGE_CONFLICT` `(base, ours, theirs)`, alta/listado/baja de citas (`pr_citations`), ejecución y re-disparo explícito de checks determinísticos (`dangling_refs`, `term_rules` en `pr_checks`), revisiones HITL (`approved`/`changes_requested` en `pr_reviews`), evaluación *read-only* de compuertas y fusión idempotente `Merge` con 3-way merge fuera de TX + CAS sobre `main` + `gate_attestation_hash` + auditoría Ed25519.
  - Endpoints REST en `internal/httpapi` (`Huma v2` + OpenAPI 3.1 + RFC 9457), extensión opcional compatible con RFC 9457 en `ProblemDetails` (`conflicts` en `409 MERGE_CONFLICT` y `failed_gates` en `422 MERGE_GATE_BLOCKED`) y *rate limiter* dedicado en `POST .../checks/retry` (perezoso, sin goroutines en reposo).
  - Pruebas unitarias, `rapid` e integración contra PostgreSQL 17 real (`RF-1`..`RF-8` con `-race`, incluyendo carreras CAS en `sync` y `merge`, aislamiento cross-tenant `404` y `VerifyOrgAuditChain`).
- **No incluye (y dónde se cubre):**
  - Subcomandos CLI remotos (`lexdag pr create|list|view|diff|sync`, citas y verificación remota) → `SPEC-11` (sin `approve` ni `merge` en el CLI, bloqueado por `.agents/CONTEXT.md` §2.4 y `check-guardrails`).
  - UI web mínima de gobernanza (vista de PR y botones web-only `Aprobar` / `Fusionar`) → `SPEC-12`.
  - Outbox transaccional `outbox_jobs`, worker pool `SKIP LOCKED` y checks asíncronos de contradicciones RAG (`rag_contradictions`) → `SPEC-13` y `SPEC-14`.
  - Diff3 intra-cláusula por párrafos, renombrado de `doc_key` o fusión automática sin intervención humana → fuera de v1 (`.agents/CONTEXT.md` §2.4).

## 3. Requisitos funcionales

**RF-1 — Dominio puro: `ThreeWayMergeTrees`, cambios sustantivos Gate 1, elegibilidad `sync`, 4 Merge Gates y `HashGateAttestationV1`.**

- **Dado** los paquetes puros `internal/domain/dag` e `internal/domain/governance` (sujetos a `depguard` sin imports de red, BD ni filesystem)
  **Cuando** se ejecutan `dag.ThreeWayMergeTrees`, `governance.ExtractSubstantiveChanges`, `governance.ResolveApproverEligibility`, `governance.EvaluateMergeGates` y `governance.HashGateAttestationV1`
  **Entonces**:
  1. `dag.ThreeWayMergeTrees(baseDocs, oursDocs, theirsDocs, baseRules, oursRules, theirsRules)` fusiona determinísticamente documentos sobrevivientes (delegando en `dag.ThreeWayMerge` + `dag.RenderDocument`), documentos añadidos/eliminados en un solo lado, ediciones convergentes idénticas y `.lexdag/rules.yaml`; reporta conflictos ordenados y reproducibles `(DocKey, Kind, Target, Base, Ours, Theirs)` ante choques intra-documento, `doc_add_add` divergente, `doc_delete_modify` o `rules_conflict`, y propaga `MAX_HEADING_DEPTH_EXCEEDED` si un subárbol movido excede nivel 6.
  2. `governance.ExtractSubstantiveChanges(repoDiff)` emite `target_key` canónicos y ordenados para `doc:<doc_key>` (alta/baja de documento), `doc:<doc_key>:meta` (`MetadataChanged`), `doc:<doc_key>:preambulo` (`PreambleChanged`), `doc:<doc_key>:term:<term_key>` (`TermChanged`), `doc:<doc_key>:clause:<clause_id>` (`Added`/`Removed`/`Modified` o `Moved` con `OldParent != NewParent`) y `rules:.lexdag/rules.yaml` (`RulesChanged`), excluyendo expresamente el reordenamiento puro de hermanas bajo el mismo padre (`Moved && OldParent == NewParent && !Modified && !Added && !Removed`).
  3. `governance.ResolveApproverEligibility` calcula el conjunto de autores inelegibles recorriendo `ancestors(source_head) \ ancestors(target_head)` y excluyendo exclusivamente los commits marcados con `is_pure_sync == true`.
  4. `governance.EvaluateMergeGates` falla cerrado (`ReadyToMerge == false`) si cualquiera de las 4 compuertas no se satisface (cita faltante en Gate 1; ausencia de aprobación vigente en `head_commit_hash` de un aprobador elegible con rol vivo `pr:review`, o presencia de un `changes_requested` vigente en Gate 2; conflictos o error LCA/profundidad en Gate 3; o cualquier check requerido ausente, en estado `pending`/`running`/`failed`/`error` o con `critical_count > 0` en Gate 4).
  5. `governance.HashGateAttestationV1` produce un SHA-256 hex de 64 caracteres invariante ante el orden de entrada de citas, aprobaciones y checks, sensible a cualquier alteración en hashes, evidencias, aprobadores o veredictos, verificado con pruebas de propiedades `rapid`.

**RF-2 — Esquema PostgreSQL (`0008`–`0009`), `FORCE ROW LEVEL SECURITY`, inmutabilidad de revisiones y `sqlc`.**

- **Dado** PostgreSQL 17 con las migraciones `0001..0007` (`SPEC-06`, `SPEC-08` y `SPEC-09`) y los roles `lexdag_migrator` y `lexdag_app` (sin `BYPASSRLS`)
  **Cuando** se ejecutan `goose up`, `goose down` (revirtiendo `0009` y `0008`) y nuevamente `goose up`, junto con `just sqlc-gen`, `just sqlc-vet` y `just check-guardrails`
  **Entonces**:
  1. La migración `0008` añade `commits.is_pure_sync` (`NOT NULL DEFAULT false`, con `CHECK (NOT is_pure_sync OR (signer_type = 'server' AND cardinality(parent_hashes) = 2))`) y crea las 4 tablas multi-tenant: `pull_requests`, `pr_citations`, `pr_reviews` y `pr_checks`, con FKs compuestas `(organization_id, repo_id, ...)` hacia `repositories`, `commits` y `evidence_items`, índice único parcial para a lo sumo un PR `open` por `(organization_id, repo_id, source_branch)`, `CHECK` estrictos de estados en `pull_requests` y `CHECK (status <> 'passed' OR critical_count = 0)` en `pr_checks`.
  2. La migración `0009` habilita `ENABLE ROW LEVEL SECURITY` y `FORCE ROW LEVEL SECURITY` en las 4 tablas con políticas basadas en `(SELECT NULLIF(current_setting('app.org_id', true), '')::uuid)` que fallan cerrado (`0` filas / error RLS) sin contexto `app.org_id`.
  3. El rol `lexdag_app` recibe únicamente `SELECT, INSERT` sobre `pr_reviews` (append-only; `UPDATE` y `DELETE` rechazados por PostgreSQL), `SELECT, INSERT, UPDATE` sobre `pull_requests` y `pr_checks` (sin `DELETE`) y `SELECT, INSERT, DELETE` sobre `pr_citations`.
  4. `just sqlc-gen`, `just sqlc-vet` y `just check-guardrails` terminan con código `0` y sin diferencias pendientes al re-ejecutar `sqlc generate`.

**RF-3 — Ciclo de vida de PRs (`open`/`closed`), diff estructural y cero efectos secundarios en `GET`.**

- **Dado** un repositorio en `orgA` con rama protegida `main` y una rama de trabajo `feat-sla` con cambios sobre documentos y/o `.lexdag/rules.yaml`
  **Cuando** un actor con `pr:draft` (sesión + CSRF, PAT `personal` o PAT `agent`) crea, actualiza o cierra un PR y un actor con `repo:read` consulta `GET .../prs`, `GET .../prs/{prId}`, `GET .../diff` y `GET .../gates`
  **Entonces**:
  1. `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs` rechaza `source_branch = "main"` o una rama sin cambios respecto a `main` (`source_head == target_head` o `source_head` ya ancestro de `target_head`) con `422 VALIDATION_ERROR`, rechaza abrir un segundo PR `open` para la misma `source_branch` con `409 CONFLICT`, asigna `pr_number` secuencial por repositorio, ejecuta los checks determinísticos iniciales (`dangling_refs`, `term_rules`) sobre el árbol post-merge (o los registra como `pending` si existen conflictos de merge), audita `pr.created` y responde `201 Created`.
  2. `GET .../prs` lista PRs del repositorio filtrables por `?status=open|merged|closed|all` y `?limit=1..100` (ordenados por `pr_number DESC`); `GET .../prs/{prId}`, `GET .../diff`, `GET .../checks` y `GET .../gates` resuelven las cabezas vigentes de `source_branch` y `main` para PRs abiertos en modo estrictamente solo lectura (**cero escrituras en BD** y sin disparar checks automáticamente).
  3. `PATCH .../prs/{prId}` permite actualizar `title`/`description` (`pr:draft`) o cerrar un PR abierto (`status: "closed"`, `pr:draft` o `pr:review`, auditando `pr.closed`), rechazando cambios sobre PRs `merged` o `closed` con `409 CONFLICT` e impidiendo transicionar a `merged` vía `PATCH` (`422 VALIDATION_ERROR`).

**RF-4 — Sincronización `POST .../prs/{prId}/sync`: commit puro `is_pure_sync`, `409 MERGE_CONFLICT` `(base, ours, theirs)` y CAS.**

- **Dado** un PR abierto `feat-sla → main` cuando `main` ha avanzado con nuevos commits desde el ancestro común
  **Cuando** un actor con `repo:write` invoca `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/sync`
  **Entonces**:
  1. Si `main` (`target_head`) ya es ancestro de `source_head` (`LCA == target_head`), responde `200 OK` de forma idempotente con `synced: false` y `status: "already_up_to_date"` sin crear commits ni invalidar aprobaciones vigentes.
  2. Si `ThreeWayMergeTrees(LCA, ours=source, theirs=main)` resulta en **0 conflictos** y `RenderDocument` es válido, el servidor calcula todo fuera de transacción, firma con `LEXDAG_SIGNING_KEY` el commit de sincronización (`parent_hashes = [source_head, target_head]`, `is_pure_sync = true`, `author_id = principal.UserID`), actualiza `source_branch` mediante CAS (`UpdateBranchHeadCAS`), actualiza `pull_requests.head_commit_hash` y `base_commit_hash`, persiste los checks determinísticos para el nuevo `(new_head, target_head)`, audita `pr.synced` y responde `200 OK` con `synced: true` e `is_pure_sync: true`.
  3. Si `ThreeWayMergeTrees` detecta conflictos, el servidor no modifica la rama ni crea commits y responde **`409 MERGE_CONFLICT`** en formato RFC 9457 incluyendo el arreglo `conflicts` con cada `(doc_key, kind, target, base, ours, theirs)`; si `FindLCA` falla devuelve `409 MULTIPLE_LCA_DETECTED` o `409 NO_COMMON_ANCESTOR`; si un subárbol excede nivel 6 devuelve `422 MAX_HEADING_DEPTH_EXCEEDED`; si `source_branch` cambió concurrentemente durante el CAS hace rollback y responde `409 NON_FAST_FORWARD`.

**RF-5 — Citas verificables (`pr_citations`, Gate 1) y checks determinísticos + re-disparo explícito (`POST .../checks/retry`, Gate 4).**

- **Dado** un PR abierto con cambios en cláusulas, `#preambulo`, `terms:`, `.lexdag/rules.yaml` y reordenamiento puro de hermanas, junto con evidencias trazables en `evidence_items` (`SPEC-09`)
  **Cuando** se gestionan citas vía `POST/GET/DELETE .../citations` y se consultan o re-disparan checks vía `GET .../checks` y `POST .../checks/retry`
  **Entonces**:
  1. `POST .../citations` (`pr:draft`) valida el formato de `target_key`, exige que `evidence_id` exista en el mismo `(organization_id, repo_id)` (`404 RESOURCE_NOT_FOUND` si pertenece a otra organización o repositorio), impide duplicar `(pr_id, target_key, evidence_id)` (`409 CONFLICT`), rechaza mutaciones en PRs no abiertos (`409 CONFLICT`), audita `pr.citation_added` y responde `201 Created`; `DELETE .../citations/{citationId}` elimina la cita solo si el PR está abierto y audita `pr.citation_removed`.
  2. La Compuerta 1 exige cita sobre cada cambio sustantivo (incluyendo `doc:<k>:preambulo`, `doc:<k>:meta`, `doc:<k>:term:<t>`, `rules:.lexdag/rules.yaml` y `Moved` con cambio de padre), y pasa sin exigir cita sobre cláusulas únicamente reordenadas y renumeradas bajo el mismo padre.
  3. Los checks determinísticos (`dangling_refs` y `term_rules`) evalúan el árbol post-merge: cualquier referencia rota (`DANGLING_CLAUSE_REFERENCE`) o violación de `.lexdag/rules.yaml` (`TERM_RULE_VIOLATION` / `UNSUPPORTED_TERM_UNIT`) marca el check en `failed` con `critical_count > 0` y bloquea Gate 4.
  4. Si `source_branch` o `main` avanza sin haber ejecutado checks para el par vigente `(head_commit_hash, target_commit_hash)`, `GET .../checks` y `GET .../gates` reportan Gate 4 en estado `unresolved` (*fail-closed*) sin escribir en BD; `POST .../checks/retry` (`pr:draft` o `pr:review`, protegido por *rate limit* dedicado `429 RATE_LIMIT_EXCEEDED` con `Retry-After`) recomputa y persiste los checks determinísticos para el par vigente y audita `pr.checks_retried`.

**RF-6 — Revisiones HITL (`POST .../reviews`, Gate 2), exclusión `sync` en elegibilidad e invalidación al cambiar `head`.**

- **Dado** un PR abierto en `head = H1` cuyos commits sustantivos fueron creados por `editor`, y los actores `approver` (sesión web, PAT `personal` y PAT `agent`), `editor` (sesión web) y `owner` (sesión web)
  **Cuando** se invoca `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/reviews` y posteriormente cambia `head` (por commit manual o por `POST .../sync`)
  **Entonces**:
  1. Un PAT `kind=agent` recibe **`403 AGENT_ACTION_FORBIDDEN`** y registra `auth.agent_action_forbidden` en `audit_logs`; un PAT `kind=personal` recibe **`403 HUMAN_SESSION_REQUIRED`** y registra `auth.human_session_required`; una sesión humana sin `pr:review` (`viewer`/`editor`) recibe `403 FORBIDDEN`; una sesión humana sin CSRF válido recibe `403 CSRF_VALIDATION_FAILED`.
  2. Si `commit_hash` enviado en la revisión no coincide con el `head_commit_hash` vigente de `source_branch`, responde `409 NON_FAST_FORWARD`.
  3. Un autor de cualquier commit sustantivo del PR (`is_pure_sync = false`) que intenta enviar `decision = "approved"` es rechazado con `403 FORBIDDEN` (prohibición de auto-aprobación).
  4. Un `approver` que ejecutó `POST .../sync` (generando solo commits con `is_pure_sync = true`) **conserva su elegibilidad** y puede aprobar el nuevo `head = H2` (`201 Created`, auditoría `pr.reviewed`); sin embargo, cualquier aprobación otorgada previamente sobre `H1` **deja de contar** en Gate 2 inmediatamente tras avanzar a `H2` (incluso por un `sync` puro) hasta emitirse una nueva aprobación sobre `H2`.
  5. Si un revisor emite `decision = "changes_requested"` como su revisión más reciente sobre el `head` vigente, o si el único aprobador es degradado a `viewer` en `memberships` antes de fusionar, Gate 2 bloquea la fusión (*fail-closed*).

**RF-7 — Fusión idempotente `POST .../prs/{prId}/merge`: HITL, 4 Merge Gates *fail-closed*, CAS en `main` y `gate_attestation_hash`.**

- **Dado** un PR abierto con las 4 compuertas satisfechas (y casos negativos con cada compuerta bloqueada, así como dos PRs compitiendo por fusionar en `main`)
  **Cuando** un actor intenta invocar `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/merge`
  **Entonces**:
  1. Aplica la misma barrera HITL estricta que `RF-6`: `pat_agent` → `403 AGENT_ACTION_FORBIDDEN` (+ `audit_logs`), `pat_personal` → `403 HUMAN_SESSION_REQUIRED` (+ `audit_logs`), sesión sin `pr:merge` (`editor`/`viewer`) → `403 FORBIDDEN`, sesión sin CSRF → `403 CSRF_VALIDATION_FAILED`.
  2. Si existen conflictos 3-way merge en Gate 3, responde `409 MERGE_CONFLICT` con `conflicts[]` `(base, ours, theirs)`; si Gate 3 pasa pero falla cualquiera de Gate 1, Gate 2 o Gate 4 (incluyendo `checks` desactualizados, hallazgo `critical`, falta de citas, falta de aprobación en `head` vigente o rol de aprobador degradado), responde **`422 MERGE_GATE_BLOCKED`** con `failed_gates[]` sin modificar `main` ni crear commits.
  3. Cuando las 4 compuertas pasan, calcula 3-way merge, recomputa checks determinísticos, genera `gate_attestation_hash = governance.HashGateAttestationV1(...)` y firma el commit de fusión `M` (`parent_hashes = [target_head, source_head]`, `signer_type = 'server'`, `is_pure_sync = false`) **fuera de TX**; luego, dentro de `WithTenantTx`, re-verifica estado/cabezas/roles vivos, inserta `M` y `commit_documents`, avanza `main` mediante `UpdateProtectedBranchHeadCAS` (`WHERE is_protected = true AND head_commit_hash = $target_head`), marca el PR como `merged` guardando `merge_commit_hash`, `gate_attestation_hash` y `gate_attestation_json`, audita `pr.merged` y responde `200 OK` con `merged: true, idempotent_replay: false`.
  4. Una segunda llamada autenticada por sesión humana con `pr:merge` sobre el PR ya `merged` responde `200 OK` con `merged: true, idempotent_replay: true` y el mismo `merge_commit_hash` y `gate_attestation_hash` (sin crear nuevos commits ni nuevas filas en `audit_logs`); una carrera concurrente donde `main` avanzó antes del CAS revierte la TX sin dejar commits huérfanos y responde `409 NON_FAST_FORWARD`.
  5. El commit `M` resultante en `main` pasa `repo.Service.VerifyCommit` (incluyendo `gate_attestation_hash` en `HashCommitV1`), y recomputar `governance.HashGateAttestationV1` a partir de `gate_attestation_json` reproduce exactamente `commits.gate_attestation_hash`.

**RF-8 — Aislamiento multi-tenant anti-IDOR `404` y verificación íntegra de auditoría Ed25519.**

- **Dado** dos organizaciones `orgA` y `orgB` con repositorios, evidencias, PRs, citas, revisiones y checks en PostgreSQL 17 real (rol `lexdag_app`)
  **Cuando** un actor de `orgB` intenta leer, citar, sincronizar, revisar o fusionar un PR de `orgA` (o vincular un `evidence_id` de `orgB` a un PR de `orgA`)
  **Entonces**:
  1. Toda operación cross-tenant devuelve `404 RESOURCE_NOT_FOUND` (anti-IDOR protegido por RBAC + `FORCE ROW LEVEL SECURITY` + FKs compuestas por `organization_id`).
  2. La cadena completa de eventos (`pr.created`, `pr.updated`, `pr.closed`, `pr.synced`, `pr.citation_added`, `pr.citation_removed`, `pr.checks_retried`, `pr.reviewed`, `pr.merged`, `auth.agent_action_forbidden`, `auth.human_session_required`) pasa `postgres.VerifyOrgAuditChain` sin contener PII, contenido contractual, títulos ni comentarios libres en `audit_logs.metadata`.

## 4. Reglas de negocio

- **Gramática canónica de `target_key` en citas (Gate 1):**
  - `doc:<doc_key>` (alta o baja de documento completo).
  - `doc:<doc_key>:meta` (`MetadataChanged`: cambio de `title` o `doc_type`).
  - `doc:<doc_key>:preambulo` (`PreambleChanged`: cambio en `#preambulo`).
  - `doc:<doc_key>:term:<term_key>` (`TermChanged`, `<term_key>` no vacío, sin caracteres de control ni saltos de línea, máx. 128 caracteres).
  - `doc:<doc_key>:clause:<clause_id>` (`Added`, `Removed`, `Modified` o `Moved` con `OldParent != NewParent`; si una cláusula combina varias banderas, se exige una única entrada `doc:<doc_key>:clause:<clause_id>`).
  - `rules:.lexdag/rules.yaml` (`RulesChanged`).
- **Base de comparación de Gate 1:** cuando `ThreeWayMergeTrees` tiene 0 conflictos, Gate 1 evalúa `dag.DiffTrees(targetDocs, mergedDocs, targetRules, mergedRules)` (el delta neto real que aterriza en `main`, sin exigir citas por cambios ajenos ya fusionados en `main`). Cuando existen conflictos (Gate 3 fallido), `GET .../diff` y `GET .../gates` muestran los cambios sustantivos de `dag.DiffTrees(lcaDocs, sourceDocs, lcaRules, sourceRules)` de forma informativa manteniendo el Merge Gate cerrado.
- **Unicidad de PR abierto por rama y asignación de `pr_number`:** una rama de trabajo puede tener como máximo un PR en estado `open` (`uq_pull_requests_open_source_branch`). Tras cerrarlo o fusionarlo, puede abrirse un nuevo PR si la rama vuelve a divergir de `main`. `pr_number` es consecutivo por repositorio (`1, 2, ...`), calculado bloqueando brevemente la fila de `repositories` (`FOR UPDATE`) dentro de `CreatePullRequest` (sin secuencias globales que filtren volumen entre organizaciones).
- **Cabeza viva en PRs abiertos vs. instantánea congelada en PRs cerrados/fusionados:** mientras `status = 'open'`, `source_head` y `target_head` se resuelven siempre desde `branches.head_commit_hash` de `source_branch` y `main` (de modo que cualquier nuevo commit vía `SPEC-08` invalida de inmediato aprobaciones y checks previos). Si `source_branch` fue borrada mientras el PR seguía abierto, las operaciones de diff/sync/review/merge responden `409 CONFLICT` indicando cerrar el PR, mientras `PATCH {status: "closed"}` permanece permitido. Al pasar a `merged` o `closed`, `head_commit_hash` y `base_commit_hash` quedan congelados como registro histórico inmutable.
- **Compromiso de fusión siempre con `gate_attestation_hash`:** incluso cuando `main` no avanzó desde el punto de ramificación (`LCA == target_head`), `POST .../merge` genera un commit de fusión de dos padres (`[target_head, source_head]`) firmado por `LEXDAG_SIGNING_KEY` con `gate_attestation_hash` no vacío (sin *fast-forward* desnudo en `main`), garantizando que todo avance de `main` posterior a `C0` lleve atestación criptográfica verificable.
- **Cómputo pesado fuera de transacción y límites Render Free (512 MB):**
  - La carga del grafo de confirmaciones para `FindLCA`, el parseo `goldmark`, `ThreeWayMergeTrees`, `RenderDocument`, `CheckDanglingRefs`, `EvaluateRules`, `HashGateAttestationV1` y `SignCommit` se ejecutan **fuera** de la transacción de escritura.
  - `POST .../checks/retry` aplica un *rate limiter* dedicado en memoria perezoso (sin goroutines en reposo ni consultas a BD en reposo) con cuota por defecto de `10 req/min` (ráfaga `3`) por `(organization_id, pr_id, actor_key)`.
  - Toda escritura `jsonb` (`pull_requests.gate_attestation_json`, `pr_checks.findings_json`) usa `::text::jsonb` en `sqlc` para plena compatibilidad con `QueryExecModeSimpleProtocol` de Neon Free.

## 5. Contrato de API / Interfaces

### 5.1 Dominio puro (`internal/domain/dag` e `internal/domain/governance`)

```go
// internal/domain/dag/merge_tree.go
package dag

type TreeConflict struct {
	DocKey string // "" si el conflicto es sobre .lexdag/rules.yaml
	Kind   ConflictKind // incluye ConflictDocAddAdd, ConflictDocDeleteModify, ConflictRules
	Target string
	Base   string
	Ours   string
	Theirs string
}

type TreeMergeResult struct {
	Documents    map[string]*clause.Document // nil si len(Conflicts) > 0
	RawMarkdown  map[string]string           // salida de RenderDocument por doc_key
	Rules        *RuleSet
	RulesYAML    string
	HasRules     bool
	RepoTreeHash string
	Conflicts    []TreeConflict
}

func ThreeWayMergeTrees(
	baseDocs, oursDocs, theirsDocs map[string]*clause.Document,
	baseRules, oursRules, theirsRules *RuleSet,
	baseRulesYAML, oursRulesYAML, theirsRulesYAML string,
) (TreeMergeResult, error)
```

```go
// internal/domain/governance/gates.go
package governance

type SubstantiveChange struct {
	TargetKey        string
	DocKey           string
	ClauseID         string
	TermKey          string
	ChangeType       string // doc_added|doc_removed|metadata_changed|preamble_changed|term_changed|clause_change|rules_changed
	Added            bool
	Removed          bool
	Modified         bool
	MovedCrossParent bool
}

type GateAttestationPayload struct {
	Version            string // "v1"
	OrganizationID     string
	RepoID             string
	PRID               string
	PRNumber           int32
	SourceHeadHash     string
	TargetHeadHash     string
	LCACommitHash      string
	MergedRepoTreeHash string
	Citations          []AttestedCitation
	Approvals          []AttestedApproval
	Checks             []AttestedCheck
}

func ValidateTargetKey(targetKey string) error
func ExtractSubstantiveChanges(diff dag.RepoDiff) []SubstantiveChange
func ResolveApproverEligibility(graph dag.CommitGraph, sourceHead, targetHead string, commitMeta map[string]CommitAuthorship) (ineligibleAuthors map[string]bool, err error)
func EvaluateMergeGates(in GateEvaluationInput) MergeGatesReport
func HashGateAttestationV1(payload GateAttestationPayload) (string, error)
```

### 5.2 Servicio de aplicación (`internal/pr`)

```go
package pr

type Service struct { /* pool, signer, serverKeyID, clock */ }

func NewService(pool *pgxpool.Pool, signer ed25519.PrivateKey, opts ServiceOptions) (*Service, error)

func (s *Service) Create(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, in CreatePRInput) (PRDetail, error)
func (s *Service) List(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, filter ListPRsFilter) ([]PRSummary, error)
func (s *Service) Get(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) (PRDetail, error)
func (s *Service) Update(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID, in UpdatePRInput) (PRSummary, error)
func (s *Service) GetDiff(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) (PRDiffReport, error)
func (s *Service) Sync(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) (SyncResult, error)
func (s *Service) AddCitation(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID, in AddCitationInput) (CitationSummary, error)
func (s *Service) ListCitations(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) ([]CitationSummary, error)
func (s *Service) DeleteCitation(ctx context.Context, orgCtx auth.OrgContext, repoID, prID, citationID uuid.UUID) error
func (s *Service) ListChecks(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) (PRChecksSnapshot, error)
func (s *Service) RetryChecks(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) (RetryChecksResult, error)
func (s *Service) CreateReview(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID, in CreateReviewInput) (ReviewSummary, error)
func (s *Service) ListReviews(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) ([]ReviewSummary, error)
func (s *Service) EvaluateGates(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) (MergeGatesReport, error)
func (s *Service) Merge(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID, in MergePRInput) (MergePRResponse, error)
```

### 5.3 Endpoints HTTP (`internal/httpapi`, `Huma v2` + OpenAPI 3.1 + RFC 9457)

| Método y ruta | Auth | Scope / Regla | Respuesta éxito | Errores principales (`code`) |
| --- | --- | --- | --- | --- |
| `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs` | Sesión + CSRF o PAT | `pr:draft` | `201` `PRDetail` | `401`, `403`, `404`, `409 CONFLICT`, `422 VALIDATION_ERROR` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/prs` | Sesión o PAT | `repo:read` (`?status=`, `?limit=`) | `200` `{items: PRSummary[]}` | `401`, `403`, `404`, `422` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}` | Sesión o PAT | `repo:read` (solo lectura) | `200` `PRDetail` | `401`, `403`, `404` |
| `PATCH /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}` | Sesión + CSRF o PAT | `pr:draft` (o `pr:review` para cerrar) | `200` `PRSummary` | `401`, `403`, `404`, `409 CONFLICT`, `422` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/diff` | Sesión o PAT | `repo:read` (solo lectura) | `200` `PRDiffReport` | `401`, `403`, `404`, `409` (`MULTIPLE_LCA_DETECTED` / `NO_COMMON_ANCESTOR` / `CONFLICT`), `422` |
| `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/sync` | Sesión + CSRF o PAT | `repo:write` | `200` `SyncResult` | `401`, `403`, `404`, `409 MERGE_CONFLICT` (con `conflicts[]`), `409 NON_FAST_FORWARD` / `MULTIPLE_LCA_DETECTED` / `NO_COMMON_ANCESTOR` / `CONFLICT`, `422 MAX_HEADING_DEPTH_EXCEEDED` |
| `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/citations` | Sesión + CSRF o PAT | `pr:draft` | `201` `CitationSummary` | `401`, `403`, `404`, `409 CONFLICT`, `422 VALIDATION_ERROR` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/citations` | Sesión o PAT | `repo:read` | `200` `{items: CitationSummary[]}` | `401`, `403`, `404` |
| `DELETE /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/citations/{citationId}` | Sesión + CSRF o PAT | `pr:draft` | `204` | `401`, `403`, `404`, `409 CONFLICT` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/checks` | Sesión o PAT | `repo:read` (solo lectura) | `200` `PRChecksSnapshot` | `401`, `403`, `404` |
| `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/checks/retry` | Sesión + CSRF o PAT | `pr:draft` o `pr:review` + rate limit dedicado | `200` `RetryChecksResult` | `401`, `403`, `404`, `409 CONFLICT`, `429 RATE_LIMIT_EXCEEDED` |
| `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/reviews` | **Solo Sesión humana + CSRF** | `pr:review` + `RequireHumanSession: true` | `201` `ReviewSummary` | `401`, `403` (`AGENT_ACTION_FORBIDDEN`, `HUMAN_SESSION_REQUIRED`, `FORBIDDEN`, `CSRF_VALIDATION_FAILED`), `404`, `409` (`NON_FAST_FORWARD`, `CONFLICT`), `422` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/reviews` | Sesión o PAT | `repo:read` | `200` `{items: ReviewSummary[]}` | `401`, `403`, `404` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/gates` | Sesión o PAT | `repo:read` (solo lectura) | `200` `MergeGatesReport` | `401`, `403`, `404` |
| `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/merge` | **Solo Sesión humana + CSRF** | `pr:merge` + `RequireHumanSession: true` | `200` `MergePRResponse` | `401`, `403` (`AGENT_ACTION_FORBIDDEN`, `HUMAN_SESSION_REQUIRED`, `FORBIDDEN`, `CSRF_VALIDATION_FAILED`), `404`, `409` (`MERGE_CONFLICT`, `NON_FAST_FORWARD`, `MULTIPLE_LCA_DETECTED`, `NO_COMMON_ANCESTOR`, `CONFLICT`), `422` (`MERGE_GATE_BLOCKED`, `MAX_HEADING_DEPTH_EXCEEDED`) |

Extensiones RFC 9457 en `ProblemDetails` (`omitempty`, retrocompatibles):

- `conflicts` (`[]TreeConflictDetail`, solo en `409 MERGE_CONFLICT`): `[{doc_key, kind, target, base, ours, theirs}]`.
- `failed_gates` (`[]GateFailureDetail`, solo en `422 MERGE_GATE_BLOCKED`): `[{gate, code, detail}]`.

Códigos de error estables utilizados: todos existen ya en `docs/ARQUITECTURA.md` §7 (`DANGLING_CLAUSE_REFERENCE`, `UNSUPPORTED_TERM_UNIT`, `MAX_HEADING_DEPTH_EXCEEDED`, `MULTIPLE_LCA_DETECTED`, `NO_COMMON_ANCESTOR`, `INVALID_COMMIT_GRAPH`, `MERGE_CONFLICT`, `NON_FAST_FORWARD`, `PROTECTED_BRANCH_WRITE_FORBIDDEN`, `AGENT_ACTION_FORBIDDEN`, `HUMAN_SESSION_REQUIRED`, `MERGE_GATE_BLOCKED`, `RESOURCE_NOT_FOUND`, `CSRF_VALIDATION_FAILED`, `RATE_LIMIT_EXCEEDED`, `UNAUTHORIZED`, `FORBIDDEN`, `INVALID_REQUEST`, `VALIDATION_ERROR`, `CONFLICT`, `INTERNAL_ERROR`). No se requieren códigos nuevos en §7.

## 6. Modelo de datos

Migraciones secuenciales `goose` en `internal/storage/postgres/migrations/` (reversibles con `-- +goose Up` / `-- +goose Down`):

- `0008_pull_requests_and_gates.sql`: añade `commits.is_pure_sync` y crea `pull_requests`, `pr_citations`, `pr_reviews` y `pr_checks` con sus restricciones e índices.
- `0009_pull_requests_rls_and_grants.sql`: habilita `ENABLE` + `FORCE ROW LEVEL SECURITY` y políticas en las 4 tablas nuevas, y otorga permisos mínimos a `lexdag_app`.

### 6.1 Matriz de tablas y política RLS

| Tabla | Clasificación RLS y permisos `lexdag_app` | Columnas y restricciones clave | Índices principales |
| --- | --- | --- | --- |
| `commits` *(alteración)* | Sin cambio RLS (ya `ENABLE` + `FORCE RLS`, append-only `SELECT, INSERT`) | Nueva columna `is_pure_sync boolean NOT NULL DEFAULT false` + `CHECK (NOT is_pure_sync OR (signer_type = 'server' AND cardinality(parent_hashes) = 2))` | Sin cambio |
| `pull_requests` | **`ENABLE` + `FORCE RLS`** (`FOR ALL`) · `SELECT, INSERT, UPDATE` (sin `DELETE`) | `id uuid PK`, `organization_id uuid NOT NULL FK`, `repo_id uuid NOT NULL`, `pr_number integer >= 1`, `title`, `description`, `source_branch` (mismo patrón de `branches.name` y `<> 'main'`), `target_branch = 'main'`, `status IN ('open','merged','closed')`, `base_commit_hash (64 hex)`, `head_commit_hash (64 hex)`, `merge_commit_hash (nullable 64 hex)`, `gate_attestation_hash`, `gate_attestation_json jsonb`, `created_by`, `merged_by`, `closed_by`, `created_at`, `updated_at`, `merged_at`, `closed_at`. `CHECK` excluyente por `status` (garantizando no-nulidad de `merge_commit_hash` y `gate_attestation_*` iff `status = 'merged'`, blindando la FK compuesta contra `MATCH SIMPLE`). FKs compuestas a `repositories` y `commits`. `UNIQUE (organization_id, repo_id, id)` y `UNIQUE (organization_id, repo_id, pr_number)`. | `uq_pull_requests_open_source_branch (organization_id, repo_id, source_branch) WHERE status = 'open'`, `idx_pull_requests_org_repo_status (organization_id, repo_id, status, pr_number DESC)` |
| `pr_citations` | **`ENABLE` + `FORCE RLS`** (`FOR ALL`) · `SELECT, INSERT, DELETE` | `id uuid PK`, `organization_id uuid NOT NULL FK`, `repo_id uuid NOT NULL`, `pr_id uuid NOT NULL`, `target_key text (1..300)`, `evidence_id uuid NOT NULL`, `note text (<=500)`, `created_by FK`, `created_at`. FKs compuestas `(organization_id, repo_id, pr_id) → pull_requests` y `(organization_id, repo_id, evidence_id) → evidence_items`. `UNIQUE (organization_id, pr_id, target_key, evidence_id)`. | `idx_pr_citations_org_pr (organization_id, pr_id, target_key)` |
| `pr_reviews` | **`ENABLE` + `FORCE RLS`** (`FOR SELECT`, `FOR INSERT`) · `SELECT, INSERT` (**append-only**, sin `UPDATE` ni `DELETE`) | `id uuid PK`, `organization_id uuid NOT NULL FK`, `repo_id uuid NOT NULL`, `pr_id uuid NOT NULL`, `commit_hash (64 hex)`, `reviewer_id FK users`, `decision IN ('approved','changes_requested')`, `comment text (<=2000)`, `created_at`. FKs compuestas `(organization_id, repo_id, pr_id) → pull_requests` y `(organization_id, repo_id, commit_hash) → commits`. | `idx_pr_reviews_org_pr_commit_created (organization_id, pr_id, commit_hash, created_at DESC, id DESC)` |
| `pr_checks` | **`ENABLE` + `FORCE RLS`** (`FOR ALL`) · `SELECT, INSERT, UPDATE` (sin `DELETE`) | `id uuid PK`, `organization_id uuid NOT NULL FK`, `repo_id uuid NOT NULL`, `pr_id uuid NOT NULL`, `head_commit_hash (64 hex)`, `target_commit_hash (64 hex)`, `check_type IN ('dangling_refs','term_rules','rag_contradictions')`, `status IN ('pending','running','passed','failed','error')`, `critical_count >= 0`, `warning_count >= 0`, `findings_json jsonb` (array), `summary`, `created_at`, `updated_at`. `CHECK (status <> 'passed' OR critical_count = 0)`. FKs compuestas a `pull_requests` y `commits`. `UNIQUE (organization_id, pr_id, head_commit_hash, target_commit_hash, check_type)`. | `idx_pr_checks_org_pr_pair (organization_id, pr_id, head_commit_hash, target_commit_hash)` |

Política RLS en las 4 tablas nuevas: `organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid)`. Además se añade la consulta parametrizada dedicada `UpdateProtectedBranchHeadCAS` (`WHERE organization_id = $1 AND repo_id = $2 AND name = 'main' AND is_protected = true AND head_commit_hash = $expected`) utilizada exclusivamente por `pr.Service.Merge`.

## 7. Interfaz

Sin interfaz gráfica React en esta etapa (`SPEC-12` y `SPEC-19`). Las superficies visibles para usuarios/integradores son:

- Contrato OpenAPI 3.1 actualizado automáticamente por `Huma v2` en `GET /openapi.json` y `GET /docs` con todos los esquemas de PRs, diff, conflictos `sync`, citas, checks, revisiones, compuertas y fusión listos para `openapi-typescript` (`SPEC-12`) y el CLI remoto (`SPEC-11`).
- Respuestas RFC 9457 (`application/problem+json`) en español, exponiendo `conflicts[]` `(base, ours, theirs)` en `409 MERGE_CONFLICT` y `failed_gates[]` en `422 MERGE_GATE_BLOCKED`.

## 8. Seguridad y privacidad

- **HITL real y techo duro de agentes (`ADR-0003`):** `POST .../reviews` y `POST .../merge` exigen `RequireHumanSession: true` + CSRF válido. Un PAT `kind=agent` siempre recibe `403 AGENT_ACTION_FORBIDDEN` (+ `audit_logs`), y un PAT `kind=personal` siempre recibe `403 HUMAN_SESSION_REQUIRED` (+ `audit_logs`), incluso cuando el PR ya está `merged` (evitando fugas de estado o abuso de idempotencia).
- **Rol vivo y separación de deberes:** Gate 2 impide auto-aprobación de commits sustantivos y re-verifica en `memberships` que el aprobador conserva un rol vivo con `pr:review` dentro de la transacción de fusión.
- **Integridad criptográfica del merge (`ADR-0001`):** ningún usuario puede forjar `is_pure_sync = true` ni `gate_attestation_hash` desde `POST .../commits` (`SPEC-08`); únicamente `pr.Service.Sync` emite `is_pure_sync = true` (con `CHECK` en BD exigiendo `signer_type = 'server'` y 2 padres) y únicamente `pr.Service.Merge` avanza `main` con `gate_attestation_hash` verificado y firmado con `LEXDAG_SIGNING_KEY`.
- **Aislamiento multi-tenant (`ADR-0004`):** las 4 tablas nuevas activan `FORCE ROW LEVEL SECURITY` y FKs compuestas con `organization_id`; todo acceso cross-tenant responde `404 RESOURCE_NOT_FOUND`.
- **Privacidad (`SECURITY.md` §2):** los logs estructurados y `audit_logs.metadata` registran únicamente identificadores opacos (UUIDs, `pr_number`, `commit_hash`, `target_key`, `decision`, `gate_attestation_hash`) y nunca `pr.title`, `pr.description`, `review.comment`, `citation.note`, texto contractual ni correos electrónicos.

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria + Propiedades (`rapid`) | `RF-1: ThreeWayMergeTrees, ExtractSubstantiveChanges (incl. preambulo, rules.yaml y exclusion reorder puro), ResolveApproverEligibility, EvaluateMergeGates fail-closed y HashGateAttestationV1 invariante` |
| RF-2 | Integración (Postgres) + Herramientas | `RF-2: Migraciones goose 0008-0009 up/down/up, commits.is_pure_sync CHECK, FORCE RLS en pull_requests/pr_citations/pr_reviews/pr_checks, pr_reviews append-only, sqlc generate/vet y check-guardrails` |
| RF-3 | Integración HTTP + Postgres | `RF-3: Ciclo de vida PR (crear, listar, consultar, editar, cerrar, bloquear duplicado open y rama sin cambios), GET /diff y cero escrituras en GET` |
| RF-4 | Integración HTTP + Postgres (concurrencia) | `RF-4: POST /sync idempotente, commit puro is_pure_sync con 0 conflictos, 409 MERGE_CONFLICT con (base, ours, theirs), errores LCA y carrera CAS 409 NON_FAST_FORWARD` |
| RF-5 | Integración HTTP + Postgres | `RF-5: Citas verificables Gate 1 (incl. preambulo, terms, rules.yaml y exclusion reorder puro), checks determinísticos dangling_refs y term_rules, fail-closed en checks ausentes y POST /checks/retry con rate limit 429` |
| RF-6 | Integración HTTP + Postgres | `RF-6: Revisiones HITL (403 AGENT_ACTION_FORBIDDEN, 403 HUMAN_SESSION_REQUIRED, CSRF 403), bloqueo auto-aprobacion, elegibilidad preservada tras sync puro, invalidacion de aprobacion previa al cambiar head, changes_requested y degradacion de rol vivo` |
| RF-7 | Integración HTTP + Postgres (concurrencia) | `RF-7: POST /merge HITL, 422 MERGE_GATE_BLOCKED por cada compuerta, 409 MERGE_CONFLICT, fusion con CAS en main, idempotent_replay, carrera CAS 409 NON_FAST_FORWARD y verificacion criptografica de commit y gate_attestation_hash` |
| RF-8 | Integración HTTP + Postgres (multi-tenant) | `RF-8: Aislamiento cross-tenant 404 anti-IDOR en PRs/citas/revisiones/checks/merge y verificacion integral VerifyOrgAuditChain sin PII ni texto contractual` |

## 10. Fuera de alcance y decisiones diferidas

- Comandos CLI remotos (`lexdag pr create|list|view|diff|sync`, citas y `verify` remoto) consumiendo estos endpoints → `SPEC-11`.
- UI web mínima de gobernanza (`web/`) con flujo visual de revisión y botones web-only `Aprobar` / `Fusionar`, más promoción de `ADR-0003`/`ADR-0004` a `accepted` → `SPEC-12`.
- Outbox transaccional `outbox_jobs`, worker pool `SKIP LOCKED` y check asíncrono `rag_contradictions` integrado en `pr_checks` y `POST .../checks/retry` → `SPEC-13` y `SPEC-14`.
- Resolución visual interactiva de conflictos en editor CodeMirror 6 → `SPEC-19`.
- Diff3 intra-cláusula y subcomandos `approve`/`merge` en CLI → fuera de v1 (`.agents/CONTEXT.md` §2.4).

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-25 | Creación en estado `En revisión` | Tarea `SPEC-10` del taskboard (`v0.2` — Etapa 10) |
| 2026-12-25 | Aprobada por líder humano (Sebastián Tunjuelo) | Habilita la implementación de ENG-100..ENG-103 (ENG-101..103 bloqueadas hasta completar SPEC-09 / evidence_items) |
| 2026-12-25 | Implementada (`ENG-100..ENG-103`) | `ThreeWayMergeTrees`, Merge Gates y `HashGateAttestationV1` en dominio puro; migraciones `0008..0009` + `FORCE RLS` + `pr_reviews` append-only; `internal/pr`, 15 endpoints REST `Huma v2`, auditoría HITL y suite `RF-1..RF-8` en verde con `-race` contra PostgreSQL 17 real |
