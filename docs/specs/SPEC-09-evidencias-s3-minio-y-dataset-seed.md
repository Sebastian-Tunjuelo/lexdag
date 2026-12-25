# SPEC-09 — Evidencias Trazables en S3/MinIO y Dataset Demostrativo (`just seed`)

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 9 — Hito `v0.2` (Almacenamiento de Evidencias S3/MinIO y Dataset Seed CC BY 4.0) |
| Tareas | ENG-090, ENG-091, ENG-092, ENG-093 |
| Referencias | `.agents/CONTEXT.md` §2.2, §2.4, §3, §4, §6, §9 (`D-02`, `D-04`, `D-10`, `D-11`, `D-16`, `D-17`), §11 · `GLOSSARY.md` · `NOTICE` · `SECURITY.md` · `docs/ARQUITECTURA.md` §2, §3, §4, §6, §7 · `ADR-0003` · `ADR-0004` · `SPEC-06` · `SPEC-07` · `SPEC-08` |
| Aprobada por / fecha | Sebastián Tunjuelo / 2026-12-25 |

## 1. Contexto y objetivo

Con las tablas núcleo multi-tenant (`SPEC-06`), el sistema de identidad/RBAC/CSRF sobre `Huma v2` (`SPEC-07`) y el versionado contractual con confirmaciones firmadas (`SPEC-08`) implementados, el siguiente eslabón antes de los *Pull Requests* y las 4 Compuertas de Fusión (`SPEC-10`) es contar con un catálogo inmutable de **evidencias trazables** (`GLOSSARY.md`) respaldado por almacenamiento de objetos compatible con S3 (MinIO local y Cloudflare R2 en `v1.0`) y un **entorno demostrativo reproducible** (`just seed`) basado exclusivamente en plantillas abiertas CC BY 4.0 ([`NOTICE`](../../NOTICE)).

El objetivo de esta especificación es construir:

1. La tabla multi-tenant `evidence_items` (append-only, con `FORCE ROW LEVEL SECURITY` según [`ADR-0004`](../adr/0004-aislamiento-multi-tenant-y-rls.md)) que modela los tres tipos canónicos de evidencia trazable: referencia a cláusula interna (`clause_ref`), archivo adjunto binario (`attachment`) y fuente externa con copia verificable (`external_url`).
2. El paquete `internal/storage/blobs` con la interfaz `BlobStore`, implementación `S3Store` sobre `aws-sdk-go-v2/service/s3` (compatible con MinIO y Cloudflare R2) con prefijo obligatorio `org_id/`, cálculo de `SHA-256` en servidor mediante *spooling* temporal acotado (seguro para 512 MB RAM de Render Free) y `MemoryStore` para pruebas unitarias.
3. Los endpoints REST de alta, listado, consulta y descarga binaria segura de evidencias —montando la carga `multipart/form-data` y la descarga con `Content-Disposition: attachment` directamente en `chi` fuera del wrapper JSON de `Huma v2` (`docs/ARQUITECTURA.md` §4)— con autorización `rol ∩ scopes` (`evidence:write` / `repo:read`), aislamiento anti-IDOR `404` y auditoría firmada Ed25519.
4. El servicio `minio` en `docker-compose.yml`, el dataset demostrativo en español CC BY 4.0 (`datasets/demo-v02/`) y el comando idempotente `lexdagd seed` / receta `just seed` que siembra una organización demo, cuentas `owner`/`approver`/`editor`, un repositorio contractual con commits verificables y evidencias trazables reales en PostgreSQL + MinIO.

## 2. Alcance

- **Incluye:**
  - Servicio `minio` con *healthcheck* y volumen persistente en `docker-compose.yml`, variables `LEXDAG_S3_*` y `LEXDAG_MAX_EVIDENCE_BYTES` en `.env.example` y validación *fail-fast* al arranque en `cmd/lexdagd/config.go`.
  - Migraciones incrementales `goose` (`0006_evidence_items.sql` y `0007_evidence_rls_and_grants.sql`) que crean `evidence_items` con `ENABLE` + `FORCE ROW LEVEL SECURITY`, FKs compuestas por `(organization_id, repo_id)`, `CHECK` de prefijo `org_id/` en `blob_key` y permisos append-only (`SELECT, INSERT` únicamente para `lexdag_app`), más consultas `sqlc` en `internal/storage/postgres/queries/evidence.sql` (sin `SELECT *` ni `RETURNING *`).
  - Paquete `internal/storage/blobs`: interfaz `BlobStore`, `S3Store` (`aws-sdk-go-v2/service/s3`, `BaseEndpoint`, `UsePathStyle`, compatibilidad de *checksums* con MinIO/R2, verificación de prefijo `org_id/` y `EnsureBucket`) y `MemoryStore` seguro para concurrencia.
  - Paquete de aplicación `internal/evidence` (`evidence.Service`): creación de evidencias `clause_ref`, `attachment` y `external_url` (validación estricta de MIME por contenido real, `SHA-256` en servidor, rechazo de URLs no-`https://`, sin descargas salientes desde servidor para prevenir SSRF y limpieza compensatoria del blob si falla la transacción en BD), listado, consulta, descarga con verificación de integridad `SHA-256` y auditoría `evidence.created`.
  - Endpoints REST en `internal/httpapi`:
    - `POST /api/v1/orgs/{orgId}/repos/{repoId}/evidence/clause-refs` (`Huma v2`, JSON).
    - `GET /api/v1/orgs/{orgId}/repos/{repoId}/evidence` (`Huma v2`, JSON).
    - `GET /api/v1/orgs/{orgId}/repos/{repoId}/evidence/{evidenceId}` (`Huma v2`, JSON).
    - `POST /api/v1/orgs/{orgId}/repos/{repoId}/evidence/files` (`chi` directo, `multipart/form-data`, límite `MaxEvidenceBytes`).
    - `GET /api/v1/orgs/{orgId}/repos/{repoId}/evidence/{evidenceId}/download` (`chi` directo, `Content-Disposition: attachment`, CSP sandbox).
  - Ajuste de `MaxBodyBytes` en `internal/httpapi/server.go`: retirar `r.Use(MaxBodyBytes(cfg.MaxBodyBytes))` del router raíz de `chi` para delegar límites por grupo/ruta (`1 MiB` en rutas JSON/`Huma v2`, `512 KiB` en `/parse` y `/format`, y `MaxEvidenceBytes + 64 KiB` de margen de *envelope* `multipart/form-data` exclusivamente en la ruta de subida, manteniendo `file <= MaxEvidenceBytes`) y ampliar los *deadlines* por petición en las dos rutas binarias (`http.NewResponseController`).
  - Dataset demostrativo en español adaptado bajo CC BY 4.0 en `datasets/demo-v02/` (`README.md`, `csa-cloud.md`, `sla-cloud.md`, `dpa-cloud.md`, `nda-mutuo.md`, `.lexdag/rules.yaml`, revisión borrador para rama de trabajo y archivo adjunto sintético sin PII).
  - Paquete `internal/seed`, subcomando `lexdagd seed` (protegido por `LEXDAG_ALLOW_DEMO_SEED=true`) y recetas `just infra-up`, `just minio-up` y `just seed`.
  - Pruebas unitarias y de integración contra PostgreSQL 17 y MinIO reales (`RF-1` a `RF-7` con `-race`).
- **No incluye (y dónde se cubre):**
  - Citas que vinculan cambios específicos de un PR con `evidence_items` (`pr_citations`) y evaluación de la Compuerta 1 del Merge Gate → `SPEC-10`.
  - Subcomando CLI remoto `lexdag evidence` → `SPEC-11`.
  - Visualización y carga de evidencias desde la UI web → `SPEC-12` y `SPEC-19`.
  - Despliegue en producción sobre Cloudflare R2 y pruebas *cloud* → `SPEC-17`.
  - Parseo, extracción de texto o edición de archivos `.docx` o PDF como documentos canónicos (los archivos adjuntos en `evidence_items` se almacenan estrictamente como blobs binarios opacos verificados por `SHA-256`) → fuera de v1 (`.agents/CONTEXT.md` §2.4).

## 3. Requisitos funcionales

**RF-1 — Esquema `evidence_items` (`0006`–`0007`), `FORCE ROW LEVEL SECURITY`, inmutabilidad append-only y `sqlc`.**

- **Dado** PostgreSQL 17 con las migraciones `0001..0005` y los roles `lexdag_migrator` y `lexdag_app` (sin `BYPASSRLS`)
  **Cuando** se ejecutan `goose up`, `goose down` (revirtiendo `0007` y `0006`) y nuevamente `goose up`, junto con `just sqlc-gen`, `just sqlc-vet` y `just check-guardrails`
  **Entonces**:
  1. Las migraciones `0006` y `0007` aplican y revierten limpiamente sin privilegios de superusuario, creando `evidence_items` con restricciones `CHECK` excluyentes y `NOT NULL` por `kind` (`clause_ref`: exige `ref_commit_hash`, `ref_doc_key` y `ref_clause_id` no nulos con `ref_clause_id ~ '^[a-z0-9][a-z0-9_-]*$'` y columnas de archivo/`source_url` nulas; `attachment`: exige `blob_key`, `original_filename`, `content_type`, `byte_size` no nulos y `ref_*`/`source_url` nulos; `external_url`: exige además `source_url` `https://` no nulo y `ref_*` nulos), `CHECK` de lista blanca en `content_type`, FK compuesta `(organization_id, repo_id)` hacia `repositories`, FK compuesta `(organization_id, repo_id, ref_commit_hash, ref_doc_key)` hacia `commit_documents` (blindada frente a `MATCH SIMPLE` gracias al `CHECK` de `NOT NULL`), unicidad `(organization_id, repo_id, id)` (preparada para `SPEC-10`) y `CHECK (blob_key IS NULL OR blob_key LIKE (organization_id::text || '/%'))`.
  2. `evidence_items` habilita `ENABLE ROW LEVEL SECURITY` y `FORCE ROW LEVEL SECURITY` con políticas `FOR SELECT` y `FOR INSERT` que evalúan `(SELECT NULLIF(current_setting('app.org_id', true), '')::uuid)` y fallan cerrado (`0` filas / error RLS) sin contexto `app.org_id`.
  3. El rol `lexdag_app` recibe únicamente `SELECT, INSERT` sobre `evidence_items` (append-only; cualquier `UPDATE` o `DELETE` falla con error de permisos PostgreSQL).
  4. `just sqlc-gen`, `just sqlc-vet` y `just check-guardrails` finalizan con código `0` y sin cambios pendientes al re-ejecutar `sqlc generate`.

**RF-2 — Almacenamiento de objetos `internal/storage/blobs` (`BlobStore`, `S3Store` MinIO/R2 y `MemoryStore`).**

- **Dado** un servicio MinIO real (en integración) o `MemoryStore` (en pruebas unitarias) y dos organizaciones `orgA` y `orgB`
  **Cuando** se invocan `EnsureBucket`, `Put`, `Get` y `Delete` sobre `BlobStore`
  **Entonces**:
  1. `Put(ctx, orgID, relPrefix, body, maxBytes, contentType)` valida `orgID != uuid.Nil` y que `relPrefix` no contenga `..`, barras invertidas ni `/` al inicio o al final, escribe el flujo a un archivo temporal acotado a `maxBytes`, calcula `SHA-256` y `SizeBytes` en servidor, compone la clave direccionada por contenido `<org_id>/<relPrefix>/<sha256>` (p. ej. `<org_id>/<repo_id>/<evidence_id>/<sha256>`) y almacena el objeto en el bucket configurado.
  2. Si `body` está vacío (`0` bytes) o supera `maxBytes`, `Put` falla sin persistir el objeto en S3/MinIO y elimina el archivo temporal local.
  3. `Get` y `Delete` validan siempre que `fullKey` comience con `orgID.String() + "/"` y no contenga secuencias de recorrido de ruta; intentar leer o borrar una clave perteneciente a `orgA` pasando `orgB` falla cerrado sin invocar al backend S3.
  4. `S3Store` opera con `BaseEndpoint`, `UsePathStyle` configurable y cálculo de *checksums* bajo demanda compatible con MinIO y Cloudflare R2.

**RF-3 — Alta y validación de evidencias trazables (`clause_ref`, `attachment` y `external_url`).**

- **Dado** un repositorio contractual en `orgA` con confirmaciones y documentos canónicos en `commit_documents`, y un actor con scope efectivo `evidence:write` (sesión + CSRF, PAT `personal` o PAT `agent`)
  **Cuando** se crean evidencias mediante `POST /api/v1/orgs/{orgId}/repos/{repoId}/evidence/clause-refs` (JSON) y `POST /api/v1/orgs/{orgId}/repos/{repoId}/evidence/files` (`multipart/form-data`)
  **Entonces**:
  1. Para `clause_ref`, el servidor valida `ref_clause_id` (`^[a-z0-9][a-z0-9_-]*$` o `"preambulo"` exacto), verifica dentro de `WithTenantTx` que `(ref_commit_hash, ref_doc_key)` exista en el repositorio y que `ref_clause_id` corresponda a una cláusula presente en `clauses_json` (o a `"preambulo"` si `preamble_hash != ""`), registra `content_sha256` con el hash canónico de esa cláusula/preámbulo y responde `201 Created`; si el formato de `ref_clause_id` es inválido o la cláusula/preámbulo no existen devuelve `422 VALIDATION_ERROR` (o `404 RESOURCE_NOT_FOUND` si el repositorio o commit no existen).
  2. Para `attachment` (`kind=attachment`), el servidor lee la parte `file` acotada a `MaxEvidenceBytes` (con margen de `64 KiB` para el *envelope* `multipart/form-data`), aplica la regla determinística de validación MIME de §4 (aceptando únicamente `application/pdf`, `image/png`, `image/jpeg`, `image/webp`, `text/plain`, `text/markdown`, `text/csv`, `application/json`, y rechazando `text/html`, `image/svg+xml`, JavaScript, bytes `NUL` en tipos textuales o binarios ejecutables con `422 VALIDATION_ERROR`), calcula `SHA-256` en servidor, valida `expected_sha256` si se proporcionó (`422 VALIDATION_ERROR` si difiere), guarda el blob bajo `<org_id>/<repo_id>/<evidence_id>/<sha256>` y persiste el registro en `evidence_items`, respondiendo `201 Created`.
  3. Para `external_url` (`kind=external_url`), el servidor exige tanto `source_url` con esquema estricto `https://` y host válido (`422 VALIDATION_ERROR` para `http://`, `javascript:`, `data:` o URL inválida) como la parte `file` con la copia verificable cargada por el cliente (nunca realiza peticiones HTTP salientes desde el servidor), aplicando las mismas validaciones de MIME, tamaño y `SHA-256` que `attachment`.
  4. Partes `file` mayores a `MaxEvidenceBytes` o cuerpos `multipart/form-data` mayores a `MaxEvidenceBytes + 64 KiB` devuelven `413 INVALID_REQUEST` (un archivo válido de exactamente `MaxEvidenceBytes` más campos del formulario debe aceptarse); si la inserción en PostgreSQL falla tras subir el blob a S3/MinIO, el servicio ejecuta una limpieza compensatoria `Delete` del blob huérfano antes de devolver el error.

**RF-4 — Listado, consulta y descarga binaria segura directa en `chi` (`Content-Disposition: attachment`).**

- **Dado** un repositorio en `orgA` con evidencias `clause_ref`, `attachment` y `external_url` persistidas y blobs almacenados en MinIO
  **Cuando** un actor con scope `repo:read` invoca `GET .../evidence`, `GET .../evidence/{evidenceId}` y `GET .../evidence/{evidenceId}/download`
  **Entonces**:
  1. `GET .../evidence` devuelve `200 OK` con `{items: [...]}` ordenado por `created_at DESC, id DESC`, aceptando filtros opcionales `?kind=clause_ref|attachment|external_url` y `?limit=1..100` (por defecto `50`), sin escribir en BD ni en S3.
  2. `GET .../evidence/{evidenceId}` devuelve `200 OK` con todos los metadatos verificables (`id`, `repo_id`, `kind`, `title`, `description`, `content_sha256`, `ref_*` o `original_filename`/`content_type`/`byte_size`/`source_url`, `created_by`, `created_at`, `downloadable`), sin exponer la ruta interna `blob_key` del bucket.
  3. `GET .../evidence/{evidenceId}/download` (montado directamente en `chi` fuera del wrapper JSON de `Huma v2`) descarga el blob de `BlobStore`, verifica que el `SHA-256` real del objeto coincida con `evidence_items.content_sha256` antes de emitir HTTP `200`, y responde con los bytes exactos y las cabeceras obligatorias: `Content-Type` validado, `Content-Disposition: attachment; filename="..."; filename*=UTF-8''...`, `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src 'none'; sandbox`, `Cache-Control: no-store` y `X-LexDAG-Content-SHA256: <sha256>`.
  4. Si se intenta descargar una evidencia de tipo `clause_ref` responde `422 VALIDATION_ERROR`; si el objeto en MinIO fue corrompido o modificado fuera de banda (discrepancia de `SHA-256`) responde `500 INTERNAL_ERROR` en formato RFC 9457 sin entregar bytes corruptos.

**RF-5 — Autorización RBAC (`evidence:write` / `repo:read`), CSRF, aislamiento cross-tenant `404` y auditoría Ed25519.**

- **Dado** dos organizaciones `orgA` y `orgB`, actores con roles `owner`, `approver`, `editor`, `viewer`, un PAT `personal` y un PAT `kind=agent` con scope `evidence:write`
  **Cuando** se ejecutan peticiones autenticadas, anónimas, sin CSRF, con scopes insuficientes y cross-tenant sobre los endpoints de evidencias
  **Entonces**:
  1. Un actor `viewer` o un PAT sin `evidence:write` recibe `403 FORBIDDEN` al crear evidencias (`clause_ref` o `files`), pero puede listar, consultar y descargar evidencias de su organización si tiene `repo:read`.
  2. Un PAT `kind=agent` con scope `evidence:write` (y rol vivo compatible) puede crear y leer evidencias dentro de su organización, manteniendo la compatibilidad con el flujo de borradores de agente de `SPEC-10` y `SPEC-16` sin otorgarle permisos HITL (`pr:review`/`pr:merge`/`admin`).
  3. Las peticiones de escritura por cookie sin `Origin` permitido o sin `X-LexDAG-CSRF: 1` (incluyendo la ruta `multipart/form-data` en `chi`) reciben `403 CSRF_VALIDATION_FAILED`; peticiones sin credenciales reciben `401 UNAUTHORIZED`; el *rate limiter* por principal devuelve `429 RATE_LIMIT_EXCEEDED` con `Retry-After`.
  4. Todo acceso cross-tenant (`orgB` consultando, creando o descargando sobre `orgId`, `repoId` o `evidenceId` de `orgA`) devuelve `404 RESOURCE_NOT_FOUND` (anti-IDOR, protegido por RBAC + `FORCE ROW LEVEL SECURITY` + prefijo `org_id/` en `BlobStore`).
  5. Cada alta exitosa de evidencia registra `evidence.created` en `audit_logs` sin PII ni `original_filename`/`source_url` en `metadata`, y la cadena completa pasa `postgres.VerifyOrgAuditChain`.

**RF-6 — Dataset demostrativo CC BY 4.0 (`datasets/demo-v02/`) y entorno MinIO en `docker-compose.yml`.**

- **Dado** el repositorio `lexdag` con el aviso de atribución [`NOTICE`](../../NOTICE) y el parser/validador determinístico de `SPEC-02` y `SPEC-03`
  **Cuando** se valida el contenido de `datasets/demo-v02/` y se levanta la infraestructura local con `docker-compose.yml`
  **Entonces**:
  1. `datasets/demo-v02/` contiene `README.md` (con atribución CC BY 4.0 a Common Paper y Bonterms enlazando `NOTICE` y advertencia legal de uso demostrativo), 4 documentos canónicos en español 100 % válidos (`csa-cloud.md`, `sla-cloud.md`, `dpa-cloud.md`, `nda-mutuo.md`) con frontmatter YAML, `terms:` tipados, preámbulos y referencias cruzadas, un archivo `.lexdag/rules.yaml` (`version: 1`) sin violaciones sobre la línea base, una variante de rama borrador (`branches/propuesta-sla-2026/sla-cloud.md`) lista para PR en `SPEC-10`, y un adjunto sintético sin PII (`evidencias/resumen-auditoria-soc2-demo.txt`).
  2. Todos los documentos de `datasets/demo-v02/` superan `clause.ParseDocument`, `clause.FormatIDs` (idempotente con `changed == false`), `clause.CheckDanglingRefs` (cero referencias rotas) y `dag.EvaluateRules` (cero violaciones en la línea base), y no contienen datos personales reales (PII).
  3. `docker-compose.yml` incluye el servicio `minio` con *healthcheck* operativo y puertos parametrizables (`LEXDAG_MINIO_PORT` / `LEXDAG_MINIO_CONSOLE_PORT`), y `.env.example` documenta todas las variables `LEXDAG_S3_*`, `LEXDAG_MAX_EVIDENCE_BYTES` y `LEXDAG_SEED_PASSWORD` con advertencias de uso exclusivamente local.

**RF-7 — Comando idempotente `lexdagd seed` y receta `just seed`.**

- **Dado** PostgreSQL 17 con migraciones `0001..0007` aplicadas, MinIO en ejecución y la configuración local válida
  **Cuando** se ejecuta `just seed` (`lexdagd seed`) una primera vez y se vuelve a ejecutar una segunda vez consecutiva
  **Entonces**:
  1. Sin `LEXDAG_ALLOW_DEMO_SEED=true` (protección contra ejecución accidental en producción), `lexdagd seed` aborta con código de salida distinto de `0` sin tocar BD ni S3.
  2. En la primera ejecución con `LEXDAG_ALLOW_DEMO_SEED=true`, asegura el bucket S3/MinIO y la `server_key` activa, y crea de forma determinística:
     - Organización demo `acme-legal-demo` (`Acme SaaS Legal (Demo)`).
     - Tres usuarios locales activos con contraseña hasheada con `Argon2id`: `owner@demo.lexdag.local` (`owner`), `approver@demo.lexdag.local` (`approver`) y `editor@demo.lexdag.local` (`editor`), más una clave Ed25519 activa en `user_keys` para `editor@demo.lexdag.local`.
     - Repositorio contractual `contratos-saas` con commit génesis `C0` (`signer_type = 'server'`), commit línea base `C1` en `main` con los 4 documentos CC BY 4.0 y `.lexdag/rules.yaml`, y rama de trabajo `propuesta-sla-2026` con commit `C2` firmado por la clave Ed25519 de `editor` (`signer_type = 'user'`).
     - Dos evidencias trazables verificables: una `clause_ref` sobre `C1` (`csa-cloud`) y una `attachment` (`resumen-auditoria-soc2-demo.txt`) cargada en MinIO con `SHA-256` calculado en servidor.
  3. La segunda ejecución consecutiva de `lexdagd seed` termina con código `0`, es estrictamente idempotente (conserva exactamente el mismo conteo de filas en `organizations`, `users`, `memberships`, `repositories`, `branches`, `commits`, `evidence_items` y el mismo objeto en MinIO) y toda confirmación sembrada (`C0`, `C1`, `C2`), descarga de evidencia y cadena `audit_logs` pasa verificación criptográfica (`VerifyCommit` + `DownloadEvidence` + `VerifyOrgAuditChain`).

## 4. Reglas de negocio

- **Inmutabilidad de evidencias trazables:** las filas de `evidence_items` y sus blobs en `BlobStore` son inmutables (append-only) una vez creadas, para garantizar que las citas y los `gate_attestation_hash` de `SPEC-10` permanezcan verificables a lo largo del tiempo. No existen endpoints `PUT`, `PATCH` ni `DELETE` de evidencias.
- **Cero descargas salientes desde servidor (prevención SSRF):** para `kind = 'external_url'`, el servidor nunca realiza peticiones HTTP hacia `source_url`. El cliente adjunta la copia verificable del recurso externo en la misma petición `multipart/form-data` y el servidor la almacena con su `SHA-256` calculado en servidor.
- **Límites de tamaño, memoria, timeouts y tipos MIME (Render Free 512 MB):**
  - `MaxEvidenceBytes` por defecto es `10 MiB` (`10485760` bytes), configurable en `[1 KiB, 25 MiB]`. El middleware global `r.Use(MaxBodyBytes(cfg.MaxBodyBytes))` se retira de la raíz de `internal/httpapi/server.go` para evitar cortar la carga binaria a `1 MiB`: `Huma v2` continúa aplicando `1 MiB` (`MaxBodyBytes`) en las rutas JSON y `512 KiB` (`MaxParseBytes`) en `/parse` y `/format`, y cualquier ruta `chi` con cuerpo aplica su límite explícito.
  - **Margen de *envelope* `multipart/form-data`:** `POST .../evidence/files` aplica `http.MaxBytesReader` con `MaxEvidenceBytes + 64 KiB` (`65536` bytes) al cuerpo completo para acomodar *boundaries* y campos de formulario (`kind`, `title`, `description`, `source_url`, `expected_sha256`), mientras valida estrictamente que el flujo de la parte `file` no supere `MaxEvidenceBytes`. Así, un archivo válido de exactamente `10 MiB` no se rechaza con `413`.
  - **Deadlines HTTP por ruta:** se conservan los *timeouts* globales conservadores de `cmd/lexdagd/server.go` (`ReadTimeout = 15s`, `WriteTimeout = 30s`) para JSON, y únicamente las rutas binarias de `chi` (`POST .../evidence/files` y `GET .../evidence/{evidenceId}/download`) extienden el *deadline* de la petición mediante `http.NewResponseController(w)` (`60s` para lectura de carga y `60s` para escritura de descarga).
  - La lectura, cálculo de `SHA-256`, detección MIME y verificación de integridad en descarga usan archivos temporales del sistema (`os.CreateTemp` eliminados con `defer os.Remove`) para mantener el consumo de memoria *heap* de Go constante (~32 KiB por flujo) sin retener blobs de 10 MiB en RAM.
  - **Regla determinística de validación MIME:** se inspeccionan los primeros 512 bytes con `http.DetectContentType` (descartando parámetros `; charset=...`) y el contenido completo en archivo temporal cuando aplique texto. Nunca se confía en la cabecera `Content-Type` cruda del cliente; en BD se persiste únicamente el MIME canónico de la lista blanca:
    - **Binarios (`application/pdf`, `image/png`, `image/jpeg`, `image/webp`):** aceptados solo si `http.DetectContentType` coincide exactamente con ese tipo MIME.
    - **Textuales (`text/plain`, `text/markdown`, `text/csv`, `application/json`):** dado que `http.DetectContentType` no emite `text/markdown`, `text/csv` ni `application/json` (devuelve `text/plain` o `application/octet-stream`), se aceptan únicamente cuando `http.DetectContentType` devuelve `text/plain` (nunca `text/html`, `text/xml`, `image/svg+xml` ni firmas binarias) **y** el archivo completo es UTF-8 válido (`utf8.Valid`) sin bytes `NUL` (`0x00`). Se clasifica como `application/json` si la parte declarada o la extensión `.json` lo solicita **y** `json.Valid` es verdadero; como `text/markdown` si la parte declarada es `text/markdown` o la extensión es `.md`/`.markdown`; como `text/csv` si la parte declarada es `text/csv` o la extensión es `.csv`; en otro caso como `text/plain`. Además, se rechaza cualquier contenido textual que coincida con marcadores de HTML/SVG/JS activos detectables.
    - Cualquier otro MIME (`text/html`, `application/xhtml+xml`, `image/svg+xml`, `application/javascript`, `text/javascript`, `application/octet-stream`, ejecutables, archivos comprimidos, etc.) → `422 VALIDATION_ERROR`.
- **Sanitización de nombres de archivo:** `original_filename` se normaliza quedándose con el nombre base sin rutas (`/` ni `\`), sin caracteres de control, CR/LF ni comillas peligrosas, truncado a `255` caracteres; la cabecera `Content-Disposition` siempre emite `attachment; filename="<ascii-seguro>"; filename*=UTF-8''<rfc5987>`.
- **Sembrado seguro de `main` en `lexdagd seed`:** la protección HTTP contra commits directos en `main` (`403 PROTECTED_BRANCH_WRITE_FORBIDDEN`) no se relaja nunca. Únicamente `lexdagd seed`, durante el bootstrap inicial de un repositorio demo cuya rama `main` aún apunta a su commit génesis `C0`, crea el commit línea base `C1` y avanza `main` mediante CAS (`WHERE head_commit_hash = C0`), quedando idempotente en ejecuciones posteriores.

## 5. Contrato de API / Interfaces

### 5.1 Almacenamiento de objetos (`internal/storage/blobs`)

```go
package blobs

type PutResult struct {
	Key         string
	SHA256Hex   string
	SizeBytes   int64
	ContentType string
}

type GetResult struct {
	Body        io.ReadCloser
	SizeBytes   int64
	ContentType string
}

type BlobStore interface {
	Put(ctx context.Context, orgID uuid.UUID, relPrefix string, body io.Reader, maxBytes int64, contentType string) (PutResult, error)
	Get(ctx context.Context, orgID uuid.UUID, fullKey string) (GetResult, error)
	Delete(ctx context.Context, orgID uuid.UUID, fullKey string) error
	EnsureBucket(ctx context.Context) error
}

type S3Config struct {
	Endpoint         string
	Region           string
	Bucket           string
	AccessKeyID      string
	SecretAccessKey  string
	UsePathStyle     bool
	AutoCreateBucket bool
}

func NewS3Store(ctx context.Context, cfg S3Config) (*S3Store, error)
func NewMemoryStore() *MemoryStore
```

### 5.2 Servicio de aplicación (`internal/evidence`)

```go
package evidence

type Service struct { /* pool, blobs, signer, serverKeyID, maxBytes, clock */ }

func NewService(pool *pgxpool.Pool, store blobs.BlobStore, signer ed25519.PrivateKey, opts ServiceOptions) (*Service, error)

func (s *Service) CreateClauseRef(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, in CreateClauseRefInput) (EvidenceSummary, error)
func (s *Service) CreateFileEvidence(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, in CreateFileEvidenceInput) (EvidenceSummary, error)
func (s *Service) List(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, filter ListFilter) ([]EvidenceSummary, error)
func (s *Service) Get(ctx context.Context, orgCtx auth.OrgContext, repoID, evidenceID uuid.UUID) (EvidenceSummary, error)
func (s *Service) OpenDownload(ctx context.Context, orgCtx auth.OrgContext, repoID, evidenceID uuid.UUID) (DownloadPayload, error)
```

### 5.3 Endpoints HTTP (`internal/httpapi`)

| Método y ruta | Montaje | Auth y Scope | Respuesta éxito | Errores principales (`code`) |
| --- | --- | --- | --- | --- |
| `POST /api/v1/orgs/{orgId}/repos/{repoId}/evidence/clause-refs` | `Huma v2` (JSON, `1 MiB`) | Sesión + CSRF o PAT · `evidence:write` | `201` `EvidenceSummary` (`kind = "clause_ref"`) | `401`, `403 CSRF_VALIDATION_FAILED` / `FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `422 VALIDATION_ERROR`, `429 RATE_LIMIT_EXCEEDED` |
| `POST /api/v1/orgs/{orgId}/repos/{repoId}/evidence/files` | `chi` directo (`multipart/form-data`, `MaxEvidenceBytes` archivo + `64 KiB` envelope) | Sesión + CSRF o PAT · `evidence:write` | `201` `EvidenceSummary` (`kind = "attachment" \| "external_url"`) | `400 INVALID_REQUEST`, `401`, `403`, `404`, `413 INVALID_REQUEST`, `422 VALIDATION_ERROR`, `429`, `503 SERVICE_UNAVAILABLE` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/evidence` | `Huma v2` (JSON) | Sesión o PAT · `repo:read` (`?kind=`, `?limit=`) | `200` `{items: EvidenceSummary[]}` | `401`, `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `422 VALIDATION_ERROR`, `429` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/evidence/{evidenceId}` | `Huma v2` (JSON) | Sesión o PAT · `repo:read` | `200` `EvidenceSummary` | `401`, `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `429` |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/evidence/{evidenceId}/download` | `chi` directo (binario `attachment`) | Sesión o PAT · `repo:read` | `200` bytes verificados + `Content-Disposition: attachment` + `X-LexDAG-Content-SHA256` | `401`, `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `422 VALIDATION_ERROR`, `429`, `500 INTERNAL_ERROR`, `503 SERVICE_UNAVAILABLE` |

Campos de `POST .../evidence/files` (`multipart/form-data`):

- `kind`: obligatorio (`"attachment"` o `"external_url"`).
- `title`: obligatorio (texto no vacío, máx. 200 caracteres).
- `description`: opcional (máx. 2000 caracteres).
- `source_url`: obligatorio solo si `kind = "external_url"` (esquema `https://` estricto); prohibido si `kind = "attachment"`.
- `expected_sha256`: opcional (64 caracteres hex en minúsculas; si se envía y no coincide con el `SHA-256` calculado por el servidor → `422 VALIDATION_ERROR`).
- `file`: archivo binario obligatorio (respetando `MaxEvidenceBytes` y lista blanca MIME).

### 5.4 Variables de entorno nuevas y subcomando `lexdagd seed`

| Variable | Obligatoria | Defecto | Descripción |
| --- | --- | --- | --- |
| `LEXDAG_S3_ENDPOINT` | Sí (`lexdagd` y `seed`) | — | URL HTTP(S) de MinIO o Cloudflare R2 |
| `LEXDAG_S3_REGION` | No | `us-east-1` | Región S3 (`auto` para Cloudflare R2) |
| `LEXDAG_S3_BUCKET` | Sí | — | Nombre del bucket de evidencias |
| `LEXDAG_S3_ACCESS_KEY_ID` | Sí | — | Clave de acceso S3/MinIO/R2 |
| `LEXDAG_S3_SECRET_ACCESS_KEY` | Sí | — | Secreto S3/MinIO/R2 (nunca logueado) |
| `LEXDAG_S3_USE_PATH_STYLE` | No | `true` | Estilo de ruta S3 (`true` para MinIO local) |
| `LEXDAG_S3_AUTO_CREATE_BUCKET` | No | `false` | Crea el bucket si no existe (`true` solo local/tests) |
| `LEXDAG_MAX_EVIDENCE_BYTES` | No | `10485760` (`10 MiB`) | Tamaño máximo por archivo de evidencia (`1 KiB..25 MiB`) |
| `LEXDAG_ALLOW_DEMO_SEED` | Solo en `lexdagd seed` | `false` | Guardia obligatoria (`true`) para habilitar el sembrado demo |
| `LEXDAG_SEED_PASSWORD` | No (solo `seed`) | `LexdagDemo2026!` | Contraseña local para cuentas demo (mín. 12 caracteres) |

Subcomando operativo:

```text
lexdagd seed [--dataset-dir datasets/demo-v02] [--json]
```

Códigos de error estables utilizados: todos pertenecen ya al catálogo de `docs/ARQUITECTURA.md` §7 (`INVALID_REQUEST`, `VALIDATION_ERROR`, `RESOURCE_NOT_FOUND`, `UNAUTHORIZED`, `FORBIDDEN`, `CSRF_VALIDATION_FAILED`, `RATE_LIMIT_EXCEEDED`, `SERVICE_UNAVAILABLE`, `INTERNAL_ERROR`). No se requieren códigos nuevos en §7.

## 6. Modelo de datos

Migraciones secuenciales `goose` en `internal/storage/postgres/migrations/` (reversibles con `-- +goose Up` / `-- +goose Down`):

- `0006_evidence_items.sql`: crea la tabla `evidence_items` e índices.
- `0007_evidence_rls_and_grants.sql`: habilita `ENABLE` + `FORCE ROW LEVEL SECURITY` con políticas `FOR SELECT` y `FOR INSERT` y otorga `SELECT, INSERT` exclusivamente a `lexdag_app`.

### 6.1 Tabla `evidence_items` y política RLS

| Tabla | Clasificación RLS y permisos `lexdag_app` | Columnas y restricciones clave | Índices principales |
| --- | --- | --- | --- |
| `evidence_items` | **`ENABLE` + `FORCE RLS`** (`FOR SELECT`, `FOR INSERT`) · `SELECT, INSERT` (append-only, sin `UPDATE` ni `DELETE`) | `id uuid PK`, `organization_id uuid NOT NULL FK organizations`, `repo_id uuid NOT NULL`, `kind text IN ('clause_ref','attachment','external_url')`, `title text NOT NULL`, `description text NOT NULL DEFAULT ''`, `ref_commit_hash text`, `ref_doc_key text`, `ref_clause_id text (^[a-z0-9][a-z0-9_-]*$)`, `blob_key text UNIQUE`, `original_filename text`, `content_type text (lista blanca 8 MIME)`, `byte_size bigint > 0`, `content_sha256 text NOT NULL (64 hex)`, `source_url text (^https://...)`, `created_by uuid NOT NULL FK users`, `created_at timestamptz NOT NULL DEFAULT now()`. FKs compuestas `(organization_id, repo_id) → repositories(organization_id, id)` y `(organization_id, repo_id, ref_commit_hash, ref_doc_key) → commit_documents(organization_id, repo_id, commit_hash, doc_key)`. `CHECK` excluyente y `NOT NULL` por `kind` (evita evasión `MATCH SIMPLE` de la FK compuesta con nulos parciales: `clause_ref` exige las 3 columnas `ref_*` `NOT NULL` y el resto `NULL`; `attachment` exige las 4 columnas de blob `NOT NULL` y `ref_*`/`source_url` `NULL`; `external_url` exige las 4 columnas de blob + `source_url` `NOT NULL` y `ref_*` `NULL`). `CHECK (blob_key IS NULL OR blob_key LIKE (organization_id::text || '/%'))`. `UNIQUE (organization_id, repo_id, id)`. | `PK (id)`, `UNIQUE (organization_id, repo_id, id)`, `UNIQUE (blob_key)`, `idx_evidence_items_org_repo_created (organization_id, repo_id, created_at DESC, id DESC)` |

Política RLS: `organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid)`. Evento de auditoría: `evidence.created`.

## 7. Interfaz

Sin interfaz gráfica React en esta etapa (`SPEC-12` y `SPEC-19`). Las superficies visibles para usuarios/operadores son:

- Contrato OpenAPI 3.1 actualizado automáticamente por `Huma v2` en `GET /openapi.json` y `GET /docs` para los endpoints JSON de evidencias (`clause-refs`, listado y consulta).
- Respuestas RFC 9457 (`application/problem+json`) con mensajes diagnósticos en español tanto en rutas `Huma v2` como en las rutas `chi` de carga y descarga binaria.
- Salida en español (y opción `--json`) de `just seed` / `lexdagd seed` reportando la organización demo, correos de cuentas demo (`owner`, `approver`, `editor`), repositorio, ramas, hashes de commits y evidencias sembradas (sin imprimir claves privadas ni secretos S3).

## 8. Seguridad y privacidad

- **Defensa en profundidad en almacenamiento multi-tenant (`ADR-0004`):** triple barrera contra fuga cross-tenant de adjuntos: (1) autorización RBAC en `ResolveOrgAccess` devolviendo `404 RESOURCE_NOT_FOUND` fuera de la organización, (2) `FORCE ROW LEVEL SECURITY` + `CHECK (blob_key LIKE organization_id::text || '/%')` en PostgreSQL y (3) validación estricta de prefijo `<org_id>/` dentro de `BlobStore.Put/Get/Delete`.
- **Prevención de XSS almacenado y ejecución de adjuntos:** lista blanca MIME validada sobre bytes reales (prohibiendo HTML/SVG/JS/ejecutables), descarga obligatoria con `Content-Disposition: attachment` (sanitizada contra inyección de cabeceras), `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src 'none'; sandbox` y `Cache-Control: no-store`.
- **Prevención de SSRF:** `external_url` no provoca peticiones de red salientes desde `lexdagd`; el usuario aporta la copia verificable y solo se valida sintácticamente el esquema `https://`.
- **Integridad *tamper-evident*:** `content_sha256` siempre se calcula en servidor (nunca se confía en un hash declarado por el cliente sin verificarlo), `evidence_items` es append-only para `lexdag_app`, y `OpenDownload` verifica el `SHA-256` del objeto recuperado de S3 antes de responder `200 OK`.
- **Protección contra sembrado en producción y privacidad (`SECURITY.md` §2):** `lexdagd seed` falla cerrado si `LEXDAG_ALLOW_DEMO_SEED != "true"`; el dataset `datasets/demo-v02/` contiene únicamente adaptaciones CC BY 4.0 sin PII real; los logs estructurados y `audit_logs.metadata` nunca registran secretos S3, contraseñas, `original_filename`, `source_url` ni contenido binario de adjuntos.

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Integración (Postgres) + Herramientas | `RF-1: Migraciones goose 0006-0007 up/down/up, FORCE RLS en evidence_items, inmutabilidad append-only, CHECK excluyente NOT NULL (sin evasion MATCH SIMPLE) y content_type, CHECK prefijo org_id, sqlc generate/vet y check-guardrails` |
| RF-2 | Unitaria + Integración (MinIO real) | `RF-2: BlobStore (MemoryStore y S3Store contra MinIO real): EnsureBucket, Put con SHA-256 en servidor, limite maxBytes, archivo vacio y bloqueo cross-tenant de prefijo org_id` |
| RF-3 | Integración HTTP + Postgres + MinIO | `RF-3: Alta de evidencias clause_ref (clausula, preambulo y regex ref_clause_id), attachment y external_url con validacion MIME deterministica (incl. text/markdown, text/csv, application/json sin NUL y rechazo HTML/SVG/JS), expected_sha256, archivo exacto de MaxEvidenceBytes con envelope +64 KiB, limite 413 y rollback de blob huerfano` |
| RF-4 | Integración HTTP + Postgres + MinIO | `RF-4: Listado con filtros, consulta sin exponer blob_key y descarga binaria directa en chi con Content-Disposition attachment, CSP sandbox, verificacion SHA-256 y deteccion de corrupcion en S3` |
| RF-5 | Integración HTTP + Postgres (multi-tenant) | `RF-5: RBAC evidence:write/repo:read (viewer bloqueado, pat_agent permitido en evidencia), CSRF 403 en multipart, aislamiento cross-tenant 404 anti-IDOR y cadena VerifyOrgAuditChain` |
| RF-6 | Unitaria (dominio) + Validación fixtures | `RF-6: Validacion integral de datasets/demo-v02 (ParseDocument, FormatIDs idempotente, cero dangling refs, EvaluateRules sin violaciones y atribucion CC BY 4.0)` |
| RF-7 | Integración (Postgres + MinIO reales) | `RF-7: Comando lexdagd seed protegido por LEXDAG_ALLOW_DEMO_SEED, doble ejecucion idempotente y verificacion criptografica de commits, evidencias y audit_logs sembrados` |

## 10. Fuera de alcance y decisiones diferidas

- Asociación de evidencias a cambios específicos de un Pull Request (`pr_citations`) y evaluación de la Compuerta 1 del Merge Gate → `SPEC-10`.
- Subcomando CLI remoto `lexdag evidence` → `SPEC-11`.
- UI web mínima de gobernanza (`web/`, promoviendo `ADR-0003` y `ADR-0004` a `accepted`) y carga/gestión de evidencias desde navegador → `SPEC-12` y `SPEC-19`.
- Despliegue real sobre Cloudflare R2 y pruebas en capa gratuita cloud → `SPEC-17`.
- Parseo o edición de archivos `.docx` o PDF como contratos canónicos → fuera de v1 (`.agents/CONTEXT.md` §2.4).

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-23 | Creación en estado `En revisión` | Tarea `SPEC-09` del taskboard (`v0.2` — Etapa 9) |
| 2026-12-25 | Ajustes de auditoría técnica (continúa `En revisión`): retiro de `MaxBodyBytes` global en `chi`, margen de `64 KiB` para *envelope* `multipart/form-data`, *deadlines* por ruta en `chi`, regla determinística de detección MIME para tipos textuales (`text/markdown`, `text/csv`, `application/json`), `CHECK` excluyente `NOT NULL` contra `MATCH SIMPLE` + lista blanca `content_type` y validación de `ref_clause_id` | Hallazgos de auditoría previa a aprobación humana de `SPEC-09` |
| 2026-12-25 | Aprobada por líder humano (Sebastián Tunjuelo) tras auditoría técnica | Habilita la implementación de `ENG-090..ENG-093` |
| 2026-12-25 | Implementada (`ENG-090..ENG-093`): migraciones `0006`–`0007` + `sqlc`, `internal/storage/blobs` (MinIO/R2 + `MemoryStore`), `internal/evidence`, endpoints REST (`Huma v2` + rutas binarias directas en `chi`), `datasets/demo-v02/` CC BY 4.0, `lexdagd seed` idempotente, CI y pruebas `RF-1..RF-7` en verde contra Postgres 17 y MinIO reales | Cierre atómico de Etapa 9 (`v0.2`) |
