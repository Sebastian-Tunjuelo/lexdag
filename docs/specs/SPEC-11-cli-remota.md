# SPEC-11 — CLI Remota (`lexdag` ↔ `lexdagd`)

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 11 — Hito `v0.2` (CLI Remota `lexdag` ↔ `lexdagd`) |
| Tareas | ENG-110, ENG-111, ENG-112, ENG-113 |
| Referencias | `.agents/CONTEXT.md` §2.2, §2.4, §3, §4, §6, §9 (`D-02`, `D-03`, `D-04`, `D-05`, `D-06`, `D-10`, `D-11`, `D-16`, `D-17`), §11 · `GLOSSARY.md` · `SECURITY.md` · `docs/ARQUITECTURA.md` §2, §4, §6, §7 · `ADR-0001` · `ADR-0002` · `ADR-0003` · `ADR-0004` · `SPEC-05` · `SPEC-07` · `SPEC-08` · `SPEC-09` · `SPEC-10` |
| Aprobada por / fecha | Sebastián Tunjuelo / 2026-12-25 |

## 1. Contexto y objetivo

Con el núcleo local y *Git merge driver* publicados en `v0.1` (`SPEC-05`) y las capacidades del servidor multi-tenant `lexdagd` implementadas en `SPEC-06..SPEC-10` (RLS, sesiones/PATs, repositorios, ramas, confirmaciones firmadas Ed25519, evidencias trazables en S3/MinIO, PRs, sincronización `sync` y 4 Merge Gates CAS), esta especificación completa la superficie de **autoría remota en el binario único `cmd/lexdag`** sin romper el modelo *human-in-the-loop* (HITL) ni reintroducir un protocolo `push`/`pull`.

El objetivo es habilitar el flujo remoto completo de autoría, trazabilidad y verificación desde terminal contra `lexdagd`:

1. Autenticación exclusiva mediante **PAT** (`personal` o `agent`, jamás cookies de sesión humana) almacenado en el keychain del sistema operativo (`github.com/zalando/go-keyring`) con soporte de override por entorno para CI (`LEXDAG_TOKEN`) y gestión de claves Ed25519 (`lexdag auth`).
2. Gestión de repositorios contractuales (`lexdag repo`), ramas de trabajo (`lexdag branch`) y envío de confirmaciones firmadas en cliente (`lexdag commit --sign`) consultando el *tree manifest* remoto (`GET .../tree`) y aplicando bajas explícitas (`--delete`) y CAS sobre `expected_parent_hash` (`D-03`).
3. Historial y atribución por cláusula ignorando renumeraciones ordinales (`lexdag blame`), respaldado por un único endpoint de solo lectura en `lexdagd` sin nuevas migraciones SQL (reutilizable luego en la interfaz web de `SPEC-18`).
4. Registro y descarga verificada de evidencias trazables (`lexdag evidence`), gestión de autoría de propuestas de cambio, citas, sincronización y verificaciones (`lexdag pr`, excluyendo estrictamente `approve` y `merge` conforme a `ADR-0003`), y verificación criptográfica remota independiente (`lexdag verify --remote-commit`).

## 2. Alcance

- **Incluye:**
  - Endpoint de solo lectura en `lexdagd` (sin nuevas migraciones `goose`): consulta `sqlc` en `internal/storage/postgres/queries/commits.sql` (sin `SELECT *`), método `repo.Service.GetDocumentBlame` y ruta `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/documents/{docKey}/blame` en `internal/httpapi` (OpenAPI 3.1, bajo `FORCE ROW LEVEL SECURITY` y scope `repo:read`).
  - Nuevo paquete `internal/apiclient`: cliente HTTP tipado reutilizable (también por `SPEC-16`) que envía `Authorization: Bearer <pat>`, decodifica errores RFC 9457 (`ProblemDetails` incl. `conflicts[]` y `failed_gates[]`), impone TLS en hosts no locales y maneja cargas `multipart/form-data` y descargas binarias verificadas por SHA-256.
  - Almacenamiento seguro de PAT en el keychain del SO (`github.com/zalando/go-keyring`) tras una interfaz inyectable `SecretStore` para pruebas herméticas, y perfil no sensible (`config.json` con permisos `0600` bajo `os.UserConfigDir()/lexdag/`).
  - Extensión de `internal/cli` preservando 100 % la compatibilidad con los 6 comandos locales de `v0.1` (`fmt`, `diff`, `check`, `keygen`, `verify`, `merge-driver`) e incorporando los comandos remotos:
    - `lexdag auth` (`login`, `status`, `logout`, `keys register|list|revoke`)
    - `lexdag repo` (`create`, `list`, `view`, `update`)
    - `lexdag branch` (`create`, `list`, `view`, `delete`)
    - `lexdag commit` (`--sign`, `--key`, `--delete`, `--rules`, `--delete-rules`, vía `GET .../tree`)
    - `lexdag blame` (resumen de documento e historial por cláusula o `#preambulo`)
    - `lexdag evidence` (`add-clause-ref`, `upload`, `list`, `view`, `download`)
    - `lexdag pr` (`create`, `list`, `view`, `update`, `diff`, `sync`, `citation add|list|remove`, `checks [--retry]`, `gates`)
    - `lexdag verify --remote-commit <hash>` (doble verificación: servidor + firma Ed25519 independiente en cliente)
  - Garantía estática (`cmd/guardrails check-guardrails`) y de pruebas unitarias de que **ningún nivel** del árbol CLI registra `approve`, `merge`, `review`, `push`, `pull` ni `clone`.
  - Pruebas unitarias e integración extremo a extremo `lexdag` CLI ↔ `lexdagd` real (PostgreSQL 17 + MinIO, `-race`) y actualización de `README.md`.
- **No incluye (y dónde se cubre):**
  - Subcomandos `approve` y `merge` en el CLI, sesiones humanas web en el CLI, almacén local `.lexdag/` de commits o protocolo `push`/`pull`/`clone` → explícitamente fuera de v1 (`.agents/CONTEXT.md` §2.4 y `ADR-0003`).
  - UI web mínima de gobernanza (`login`, vista de PR y botones `Aprobar`/`Fusionar`) → `SPEC-12`.
  - Comando `lexdag search` remoto sobre el motor híbrido RAG → `SPEC-14` (`v0.3`).
  - Subcomando `lexdag mcp serve` → `SPEC-16` (`v0.3`).
  - Flujos OAuth / *device flow* → fuera de v1 (`ADR-0003`).

## 3. Requisitos funcionales

**RF-1 — Árbol de comandos remoto, exclusiones HITL estrictas y retrocompatibilidad `v0.1`.**

- **Dado** el árbol de comandos construido por `cli.NewRootCmd` y `cli.ExecuteWithDeps` (con dependencias inyectables `SecretStore`, `HTTPClient`, `ConfigPath`, `Clock`, `Getenv`)
  **Cuando** se inspeccionan recursivamente todos los subcomandos y aliases registrados y se ejecutan las compuertas `just check-guardrails` y los comandos locales de `v0.1`
  **Entonces**:
  1. Registra los 6 comandos locales de `v0.1` (`fmt`, `diff`, `check`, `keygen`, `verify`, `merge-driver`) sin cambiar su comportamiento ni sus códigos de salida, y añade exactamente los 7 comandos remotos de nivel superior `auth`, `repo`, `branch`, `commit`, `blame`, `evidence` y `pr` (además de extender `verify` con modo remoto).
  2. Ningún comando ni alias en ningún nivel del árbol (raíz ni subárbol `pr`) se llama `approve`, `merge`, `review`, `push`, `pull` o `clone`; invocar cualquiera de ellos falla con código `2` (`INVALID_ARGUMENTS`) y `just check-guardrails` termina con salida `0`.
  3. Toda ayuda, salida humana y diagnóstico está redactado 100 % en español; `--json` emite un único objeto JSON determinístico en `stdout` y traduce cualquier `ProblemDetails` RFC 9457 del servidor preservando `code`, `message` y, cuando existan, `conflicts` y `failed_gates`.

**RF-2 — Cliente HTTP (`internal/apiclient`), perfiles no sensibles, keychain del SO y `lexdag auth`.**

- **Dado** un servidor `lexdagd` operativo, un `SecretStore` (keychain del SO en producción o doble en memoria en pruebas) y PATs válidos (`lxd_pat_...` y `lxd_agt_...`), revocados o inválidos
  **Cuando** se ejecutan `lexdag auth login`, `lexdag auth status`, `lexdag auth logout` y `lexdag auth keys register|list|revoke`
  **Entonces**:
  1. `lexdag auth login --server <url>` acepta el PAT únicamente vía `--token-stdin`, `LEXDAG_TOKEN` o lectura interactiva oculta (nunca como flag en argv), rechaza URLs `http://` fuera de loopback (`localhost`, `127.0.0.1`, `[::1]`) salvo `--insecure-http`, verifica el token contra `GET /api/v1/auth/me` (rechazando respuestas inválidas o tokens que no sean PAT), guarda el secreto exclusivamente en `SecretStore` y persiste solo metadatos no sensibles (`server_url`, `org_id`, `org_slug`, `user_id`, `auth_method`, `token_prefix`, `default_repo`, `default_key_path`) en `config.json` con permisos `0600` (verificando que el archivo en disco nunca contenga el valor del PAT).
  2. `lexdag auth status` consulta `GET /api/v1/auth/me` en vivo y muestra perfil, servidor, organización, rol vivo, `auth_method`, `token_prefix` y origen de credencial (`keychain` o `env`), sin imprimir jamás el secreto.
  3. `lexdag auth logout` elimina la entrada del perfil en `SecretStore` y en `config.json` de forma idempotente (retornando `0` incluso si la credencial ya no estaba presente en el keychain).
  4. `lexdag auth keys register --public-key <pub.pem> --label <texto>`, `lexdag auth keys list [--all] [--active-only]` y `lexdag auth keys revoke <key-id> [--reason <texto>]` invocan `/api/v1/orgs/{orgId}/keys*`; cuando se ejecutan con un PAT `kind=agent`, propagan `403 AGENT_ACTION_FORBIDDEN` con salida `1` y código estable `AGENT_ACTION_FORBIDDEN`.

**RF-3 — Gestión remota de repositorios y ramas (`lexdag repo` y `lexdag branch`).**

- **Dado** un perfil autenticado sobre `orgA` (con soporte de `--repo <uuid|slug>` y resolución determinística de `slug` a `repo_id`)
  **Cuando** se ejecutan `lexdag repo create|list|view|update` y `lexdag branch create|list|view|delete`
  **Entonces**:
  1. `lexdag repo create --slug <slug> --name <nombre>` crea el repositorio en `lexdagd` y muestra `id`, `slug`, `default_branch` (`main`) y el `head_commit_hash` del commit génesis `C0`.
  2. `lexdag repo list [--include-archived]`, `lexdag repo view [<repo>]` y `lexdag repo update [<repo>] [--name ...] [--description ...] [--archive]` reflejan los estados del servidor y propagan `403 AGENT_ACTION_FORBIDDEN` / `403 FORBIDDEN` si un actor sin `admin` intenta `--archive`.
  3. `lexdag branch create <nombre> [--from <rama> | --from-commit <hash>]`, `lexdag branch list`, `lexdag branch view <nombre> [--tree]` y `lexdag branch delete <nombre>` operan sobre el repositorio resuelto; intentar `lexdag branch delete main` falla con salida `1` y código `PROTECTED_BRANCH_WRITE_FORBIDDEN`.

**RF-4 — Confirmaciones remotas firmadas en cliente (`lexdag commit --sign`, `GET .../tree`, `--delete` y CAS).**

- **Dado** un repositorio remoto en `orgA` con rama protegida `main` y una rama de trabajo `feat-cli` con documentos hermanos y `.lexdag/rules.yaml`, y un par de claves Ed25519 registrado en `user_keys`
  **Cuando** se ejecuta `lexdag commit --branch <rama> -m <msg> [--sign] [--key <priv.pem>] [--delete <doc_key> ...] [--rules <path> | --delete-rules] [rutas...]`
  **Entonces**:
  1. Valida localmente los archivos `.md` y `--rules` antes de llamar a `POST .../commits`, consultando `GET .../branches/{branch}/tree` para obtener `head_commit_hash`, `rules_hash` y los `doc_tree_hash` de documentos hermanos sin requerir copia local completa del repositorio.
  2. Con `--sign`, combina localmente el *tree manifest* remoto con los documentos locales nuevos/editados, las bajas `--delete` y el estado de reglas, calcula `dag.HashTreeV1` y firma `dag.CommitPayload` (`AuthorID` del principal, `ParentHashes = [head_commit_hash]`) mediante `dag.SignCommit` usando la clave privada Ed25519 PKCS#8 PEM, enviando `POST .../branches/{branch}/commits` con `expected_parent_hash` y `signature`; el servidor acepta el commit (`201 Created`) con `signer_type = "user"` y `signer_key_id` coincidente.
  3. Sin `--sign`, omite `signature` y delega la firma al servidor (`signer_type = "server"`).
  4. Ante un intento sobre `main` devuelve salida `1` con `PROTECTED_BRANCH_WRITE_FORBIDDEN`; si la rama avanzó entre `GET .../tree` y `POST .../commits` devuelve salida `1` con `NON_FAST_FORWARD`; si la clave del autor fue revocada en `user_keys` devuelve salida `1` con `INVALID_SIGNATURE`; nunca imprime material de clave privada.

**RF-5 — Endpoint `blame` en `lexdagd` y comando `lexdag blame` (invariante ante renumeración).**

- **Dado** un repositorio en `orgA` con una secuencia de confirmaciones donde: (a) `C1` introduce `#tope-general` (`## 4.1`) y `#preambulo`, (b) `C2` solo renumera y reordena `#tope-general` a `## 7.1` sin editar su texto ni encabezado normalizado, y (c) `C3` modifica el cuerpo de `#tope-general`, más una organización distinta `orgB`
  **Cuando** se invoca `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/documents/{docKey}/blame` (con y sin `?clause_id=`) y el comando `lexdag blame <doc_key> [<clause_id>] [--branch <rama>] [--limit <n>]`
  **Entonces**:
  1. En modo resumen de documento (sin `clause_id`), el endpoint devuelve para `#preambulo` (si existe) y cada cláusula vigente en `HEAD` el commit más reciente que alteró su `clause_hash`/`preamble_hash`: tras `C2` (renumeración pura) la atribución de `#tope-general` sigue apuntando a `C1`, y tras `C3` apunta a `C3` (nunca falsamente a `C2`).
  2. En modo historial de cláusula (`?clause_id=tope-general` o `?clause_id=preambulo`, aceptando `#tope-general` en el CLI), devuelve en orden cronológico inverso únicamente los commits con eventos estructurales reales (`added`, `modified`, `moved`, `level_changed`, `removed`) con `commit_hash`, `author_id`, `authored_at_rfc3339`, `server_received_at`, `message`, `signer_type`, `signer_key_id` y `clause_hash`.
  3. El endpoint es estrictamente solo lectura, respeta `FORCE ROW LEVEL SECURITY` (devolviendo `404 RESOURCE_NOT_FOUND` para accesos cross-tenant desde `orgB`, rama inexistente o `doc_key` inexistente) y no añade migraciones SQL nuevas; el CLI formatea ambos modos en español y en `--json`.

**RF-6 — Evidencias trazables desde CLI (`lexdag evidence`).**

- **Dado** un repositorio en `orgA` con commits existentes y almacenamiento MinIO/S3 operativo en `lexdagd`
  **Cuando** se ejecutan `lexdag evidence add-clause-ref`, `lexdag evidence upload`, `lexdag evidence list`, `lexdag evidence view` y `lexdag evidence download --out <ruta>`
  **Entonces**:
  1. `add-clause-ref` registra una evidencia `clause_ref` (`POST .../evidence/clause-refs`) devolviendo su `id` y `content_sha256`.
  2. `upload <archivo>` calcula el SHA-256 local del archivo, lo envía en `expected_sha256` dentro de la petición `multipart/form-data` a `POST .../evidence/files` (soportando `attachment` y `external_url` con `--source-url`) y muestra `id`, `kind`, `content_sha256` y `byte_size`.
  3. `list [--kind ...]` y `view <evidence-id>` muestran metadatos verificables sin exponer `blob_key` interno.
  4. `download <evidence-id> --out <ruta>` descarga el binario (`GET .../evidence/{id}/download`), verifica que el SHA-256 real del flujo descargado coincida exactamente con la cabecera `X-LexDAG-Content-SHA256` antes de mover atómicamente el archivo a `--out` (rechazando sobrescribir sin `--force`, y eliminando el archivo temporal con salida `1` y `HASH_MISMATCH` ante cualquier alteración).

**RF-7 — Propuestas de cambio, citas, sincronización y verificaciones desde CLI (`lexdag pr`, sin HITL).**

- **Dado** un repositorio con una rama de trabajo que contiene cambios sustantivos frente a `main`, evidencias registradas en `RF-6` y escenarios con y sin conflictos 3-way merge
  **Cuando** se ejecutan los subcomandos de `lexdag pr` (`create`, `list`, `view`, `update`, `diff`, `sync`, `citation add|list|remove`, `checks [--retry]`, `gates`)
  **Entonces**:
  1. `pr create --branch <rama> --title <t>`, `pr list [--status ...]`, `pr view <pr-id>` y `pr update <pr-id> [--title ...] [--description ...] [--close]` reflejan el estado real del servidor; `pr view` presenta las 4 Compuertas de Fusión e indica explícitamente en español que la aprobación y fusión humana se realizan únicamente desde la interfaz web.
  2. `pr diff <pr-id>` muestra documentos añadidos/eliminados/modificados, banderas ortogonales por cláusula y la lista de `target_key` sustantivos que requieren cita en Compuerta 1.
  3. `pr citation add <pr-id> --target <target_key> --evidence <evidence-id> [--note ...]`, `pr citation list <pr-id>` y `pr citation remove <pr-id> <citation-id>` gestionan citas contra `/citations`.
  4. `pr checks <pr-id>` ejecuta únicamente `GET .../checks` (cero efectos secundarios); `pr checks <pr-id> --retry` invoca explícitamente `POST .../checks/retry`; `pr gates <pr-id>` consulta `GET .../gates`.
  5. `pr sync <pr-id>` invoca `POST .../sync`: en caso de fusión limpia reporta `synced`, `is_pure_sync` y `commit_hash` con salida `0`; ante `409 MERGE_CONFLICT` muestra cada conflicto `(doc_key, kind, target, base, ours, theirs)` en español o `--json` y termina con salida `1` y código `MERGE_CONFLICT`.

**RF-8 — Verificación criptográfica remota independiente (`lexdag verify --remote-commit`) y cierre documental.**

- **Dado** confirmaciones en `lexdagd` firmadas por autor (`user_keys`) y por servidor (`server_keys`), incluyendo una clave de autor revocada después de `server_received_at` y una confirmación manipulada o con firma inválida
  **Cuando** se ejecuta `lexdag verify --remote-commit <commit-hash> [--repo <id|slug>]` (y los modos locales heredados de `SPEC-05`)
  **Entonces**:
  1. Consulta `GET .../commits/{commitHash}/verify`, `GET .../commits/{commitHash}` y la clave pública correspondiente (`GET /api/v1/orgs/{orgId}/keys?all=true` para `signer_type = "user"`, o `GET /api/v1/server-keys` para `signer_type = "server"`).
  2. Ejecuta **verificación criptográfica independiente en el cliente** mediante `dag.VerifyCommit` en modo `VerifyModeHistorical` usando `commit.ServerReceivedAt` y `key.RevokedAt`, además de validar `report.Valid == true` del servidor (que recomputó documentos y árbol).
  3. Un commit firmado antes de la revocación de su clave (`server_received_at < revoked_at`) retorna salida `0` informando `valid: true`, `server_verified: true`, `client_signature_verified: true` y `key_revoked: true`; cualquier discrepancia en el reporte del servidor o en la firma Ed25519 verificada localmente retorna salida `1` con `INVALID_SIGNATURE` (o `failure_code` reportado).
  4. Los modos locales de `SPEC-05` (`lexdag verify <rutas...>` y `lexdag verify --commit <archivo.json> --public-key <pub.pem>`) continúan funcionando sin cambios y `README.md` documenta el flujo remoto `v0.2` (auth PAT, `commit --sign`, `blame`, `evidence`, `pr`, `verify --remote-commit`).

## 4. Reglas de negocio

- **Frontera HITL infranqueable en el CLI (`ADR-0003`):**
  - El CLI remoto opera **únicamente** con PAT (`Authorization: Bearer lxd_pat_...` o `lxd_agt_...`). Nunca inicia sesión por correo/contraseña (`POST /api/v1/auth/login`), nunca almacena ni envía cookies de sesión humana (`CookieJar == nil`), y nunca registra subcomandos ni aliases llamados `approve`, `merge`, `review`, `push`, `pull` o `clone`.
  - Si un usuario intenta usar un PAT `kind=agent` en operaciones bloqueadas por el servidor (`auth keys register/revoke`, `repo update --archive`), el CLI no enmascara el fallo: propaga exactamente `AGENT_ACTION_FORBIDDEN` con salida `1`.
- **Precedencia de configuración remota (mayor a menor):**
  1. Flags explícitos en la invocación (`--server`, `--org`, `--repo`, `--profile`, `--config`).
  2. Variables de entorno (`LEXDAG_SERVER`, `LEXDAG_ORG`, `LEXDAG_REPO`, `LEXDAG_TOKEN`, `LEXDAG_PROFILE`, `LEXDAG_CONFIG`, `LEXDAG_SIGNING_KEY_FILE`, `LEXDAG_ALLOW_INSECURE_HTTP`).
  3. Perfil activo en `config.json` (`<UserConfigDir>/lexdag/config.json`) + PAT recuperado de `SecretStore` (`service = "lexdag-cli"`, `account = "profile:<nombre>"`).
- **Seguridad de transporte y secretos:**
  - Todo servidor remoto debe usar `https://`; `http://` se admite automáticamente solo en `localhost`, `127.0.0.1` y `[::1]`, o bajo opt-in explícito `--insecure-http` / `LEXDAG_ALLOW_INSECURE_HTTP=true`. Nunca se desactiva la validación de certificados TLS.
  - Prohibido aceptar PAT como flag posicional o `--token <valor>` en argv (evita exposición en procesos del SO e historial de shell).
  - Prohibido escribir PAT o clave privada Ed25519 en `config.json`, `stdout`, `stderr`, `--json` o logs.
- **Resolución de repositorio (`--repo <uuid|slug>`):** si el valor proporcionado (por flag, `LEXDAG_REPO` o `default_repo`) es un UUID válido, se usa directamente sin llamada extra; si es un `slug` (`^[a-z0-9][a-z0-9_-]{0,63}$`), el cliente consulta `GET /api/v1/orgs/{orgId}/repos?include_archived=true` y resuelve el `id` exacto (o falla con `RESOURCE_NOT_FOUND` si no existe).
- **Semántica determinística de `blame` (`RF-5`):**
  - El historial de una rama se calcula únicamente sobre el conjunto de ancestros alcanzables desde `branch.head_commit_hash` en el DAG del repositorio (validando ausencia de ciclos).
  - En modo resumen de documento, para cada cláusula en `HEAD` (y `#preambulo`), el commit responsable es el ancestro más reciente cuyo snapshot tiene `clause_hash` (o `preamble_hash`) distinto al de sus padres en el grafo (o donde la cláusula nace). Esto garantiza que commits de renumeración ordinal pura (`## 4.` → `## 7.`), cambios en otras cláusulas o commits `sync`/merge que conservan intacto `clause_hash` **nunca** roben la autoría real del texto.
  - En modo historial de cláusula (`?clause_id=<id>`), se recorren los ancestros en orden determinístico (`server_received_at DESC`, desempate `commit_hash ASC`) y se reporta cada commit donde la cláusula cambió respecto a su primer padre (`parent_hashes[0]`, o frente a ausencia de padre en el commit génesis), clasificando ortogonalmente `added`, `modified` (cambio de `clause_hash`), `moved` (cambio de `parent_id` o `position` con mismo `clause_hash`), `level_changed` y `removed`. Si un commit de merge introduce una modificación nueva que difiere de todos sus padres, se incluye con el evento correspondiente; si solo hereda sin cambios el estado de un padre sin alteraciones, se omite.
- **Convención de códigos de salida (consistente con `SPEC-05`):**
  - `0`: operación exitosa.
  - `1`: fallo esperado de dominio/negocio o error HTTP `4xx`/`5xx` devuelto por `lexdagd` (`UNAUTHORIZED`, `FORBIDDEN`, `AGENT_ACTION_FORBIDDEN`, `RESOURCE_NOT_FOUND`, `PROTECTED_BRANCH_WRITE_FORBIDDEN`, `NON_FAST_FORWARD`, `MERGE_CONFLICT`, `INVALID_SIGNATURE`, `HASH_MISMATCH`, etc.).
  - `2`: error de argumentos/flags, configuración local ausente (`AUTH_NOT_CONFIGURED`), transporte inseguro rechazado (`INSECURE_TRANSPORT`), error de E/S local (`IO_ERROR`) o fallo de conectividad de red (`NETWORK_ERROR`).

## 5. Contrato de API / Interfaces

### 5.1 Nuevo endpoint HTTP en `lexdagd` (`internal/repo` + `internal/httpapi`)

| Método y ruta | Auth | Scope | Respuesta éxito | Errores principales (`code`) |
| --- | --- | --- | --- | --- |
| `GET /api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/documents/{docKey}/blame` | Sesión o PAT | `repo:read` (`?clause_id=`, `?limit=1..100` defecto `50`) | `200` `repo.DocumentBlameReport` | `401 UNAUTHORIZED`, `403 FORBIDDEN`, `404 RESOURCE_NOT_FOUND`, `422 VALIDATION_ERROR` |

Esquema de respuesta (`repo.DocumentBlameReport`):

```go
package repo

type BlameFilter struct {
	ClauseID string // vacío = resumen del documento; "preambulo" o clause_id = historial de cláusula
	Limit    int    // 1..100 (por defecto 50 en modo historial)
}

type ClauseBlameEntry struct {
	ClauseID          string    `json:"clause_id"` // "preambulo" o ID de cláusula
	RawHeading        string    `json:"raw_heading,omitempty"`
	Level             int       `json:"level,omitempty"`
	ParentID          string    `json:"parent_id,omitempty"`
	Position          int       `json:"position,omitempty"`
	ClauseHash        string    `json:"clause_hash"` // preamble_hash cuando ClauseID == "preambulo"
	Event             string    `json:"event"`       // "added" | "modified" | "moved" | "level_changed" | "removed"
	CommitHash        string    `json:"commit_hash"`
	AuthorID          uuid.UUID `json:"author_id"`
	AuthoredAtRFC3339 string    `json:"authored_at_rfc3339"`
	ServerReceivedAt  time.Time `json:"server_received_at"`
	Message           string    `json:"message"`
	SignerType        string    `json:"signer_type"`
	SignerKeyID       string    `json:"signer_key_id"`
}

type DocumentBlameReport struct {
	RepoID         uuid.UUID          `json:"repo_id"`
	Branch         string             `json:"branch"`
	HeadCommitHash string             `json:"head_commit_hash"`
	DocKey         string             `json:"doc_key"`
	Mode           string             `json:"mode"` // "document" | "clause"
	ClauseID       string             `json:"clause_id,omitempty"`
	Entries        []ClauseBlameEntry `json:"entries"`
}
```

### 5.2 Cliente HTTP (`internal/apiclient`) e inyección CLI (`internal/cli`)

```go
package apiclient

type APIError struct {
	Status      int
	Code        string
	Detail      string
	RetryAfter  int
	Conflicts   []TreeConflictDetail
	FailedGates []GateFailureDetail
}

type Client struct { /* baseURL, token, httpClient, userAgent */ }
func New(baseURL, token string, opts Options) (*Client, error) // valida TLS salvo loopback o AllowInsecureHTTP
```

```go
package cli

type SecretStore interface {
	Set(service, account, secret string) error
	Get(service, account string) (string, error)
	Delete(service, account string) error
}

type Deps struct {
	Secrets    SecretStore
	HTTPClient *http.Client
	ConfigPath string
	Clock      func() time.Time
	Getenv     func(string) string
	ReadSecret func(stdin io.Reader, stderr io.Writer, prompt string) (string, error)
}

func NewRootCmd(version string) *cobra.Command
func NewRootCmdWithDeps(version string, deps Deps) *cobra.Command
func Execute(args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int
func ExecuteWithDeps(args []string, stdin io.Reader, stdout, stderr io.Writer, version string, deps Deps) int
```

### 5.3 Árbol completo de comandos `lexdag` (`v0.1` + `v0.2`)

```text
lexdag [--json] [--profile <nombre>] [--config <ruta>] [--server <url>] [--org <uuid>] [--repo <uuid|slug>] [--insecure-http]
├── (v0.1 locales — sin cambios de comportamiento)
│   ├── fmt [--write|-w | --check] <ruta...|->
│   ├── diff [--exit-code] [--rules-base <path>] [--rules-target <path>] <base.md> <target.md>
│   ├── check [--rules <path>] <ruta...>
│   ├── keygen --out <dir-o-prefijo> [--force]
│   ├── merge-driver <base:%O> <ours:%A> <theirs:%B> [marker-size:%L] [pathname:%P]
│   └── verify [rutas...] [--rules <path>] [--expected-hash <sha256>]
│              [--commit <commit.json> --public-key <pub.pem> [--tree <ruta>] [--mode live|historical] [--revoked-at ...] [--server-received-at ...]]
│              [--remote-commit <commit-hash>]
└── (v0.2 remotos — exclusivamente con PAT, sin approve/merge/review/push/pull/clone)
    ├── auth
    │   ├── login --server <url> [--token-stdin] [--repo <uuid|slug>] [--key <priv.pem>]
    │   ├── status
    │   ├── logout
    │   └── keys
    │       ├── register --public-key <pub.pem> --label <texto>
    │       ├── list [--all] [--active-only]
    │       └── revoke <key-id> [--reason <texto>]
    ├── repo
    │   ├── create --slug <slug> --name <nombre> [--description <texto>]
    │   ├── list [--include-archived]
    │   ├── view [<repo-uuid-o-slug>]
    │   └── update [<repo-uuid-o-slug>] [--name <n>] [--description <d>] [--archive | --unarchive]
    ├── branch
    │   ├── create <nombre> [--from <rama> | --from-commit <hash>]
    │   ├── list
    │   ├── view <nombre> [--tree]
    │   └── delete <nombre>
    ├── commit --branch <rama> -m|--message <msg> [--sign] [--key <priv.pem>] [--delete <doc_key>...] [--rules <path> | --delete-rules] [rutas...]
    ├── blame <doc_key> [<clause_id>] [--branch <rama>] [--limit <n>]
    ├── evidence
    │   ├── add-clause-ref --title <t> --commit <hash> --doc <doc_key> --clause <clause_id> [--description <d>]
    │   ├── upload <archivo> --title <t> [--kind attachment|external_url] [--source-url <https://...>] [--description <d>]
    │   ├── list [--kind clause_ref|attachment|external_url] [--limit <n>]
    │   ├── view <evidence-id>
    │   └── download <evidence-id> --out <ruta> [--force]
    └── pr
        ├── create --branch <rama-origen> --title <t> [--description <d>]
        ├── list [--status open|merged|closed|all] [--limit <n>]
        ├── view <pr-id>
        ├── update <pr-id> [--title <t>] [--description <d>] [--close]
        ├── diff <pr-id>
        ├── sync <pr-id>
        ├── citation
        │   ├── add <pr-id> --target <target_key> --evidence <evidence-id> [--note <texto>]
        │   ├── list <pr-id>
        │   └── remove <pr-id> <citation-id>
        ├── checks <pr-id> [--retry]
        └── gates <pr-id>
```

Códigos de error estables emitidos por el CLI: todos los del catálogo `docs/ARQUITECTURA.md` §7 recibidos de `lexdagd` o del núcleo local, más los códigos locales de CLI `INVALID_ARGUMENTS`, `IO_ERROR`, `HASH_MISMATCH`, `KEY_ALREADY_EXISTS`, `AUTH_NOT_CONFIGURED`, `INSECURE_TRANSPORT` y `NETWORK_ERROR`.

## 6. Modelo de datos

Sin migraciones nuevas en PostgreSQL (`0001..0009` permanecen intactas).

- **Servidor (`internal/storage/postgres/queries/commits.sql`):** se añade una consulta `sqlc` de solo lectura (sin `SELECT *`) para listar los metadatos de commits y los `commit_documents` de un `doc_key` dentro de `(organization_id, repo_id)` bajo el `FORCE ROW LEVEL SECURITY` vigente en `commits` y `commit_documents`:
  - `ListCommitDocumentsByDocKey`: devuelve `(commit_hash, doc_key, title, doc_type, doc_tree_hash, preamble_hash, clauses_json)` filtrado por `organization_id = $1 AND repo_id = $2 AND doc_key = $3`.
  - `ListCommitsMetaByRepo`: devuelve las columnas de encabezado de `commits` (`commit_hash`, `parent_hashes`, `author_id`, `authored_at_rfc3339`, `server_received_at`, `message`, `signer_type`, `user_key_id`, `server_key_id`, `is_pure_sync`) para `(organization_id, repo_id)` sin leer `raw_markdown` ni `rules_yaml`, evitando transferir payloads completos innecesarios durante `GetDocumentBlame`.
- **Cliente local (`<UserConfigDir>/lexdag/config.json`, permisos `0600`):** almacena únicamente metadatos no sensibles de perfiles:

```json
{
  "version": 1,
  "active_profile": "default",
  "profiles": {
    "default": {
      "server_url": "http://localhost:8080",
      "org_id": "019...",
      "org_slug": "acme-demo",
      "user_id": "019...",
      "auth_method": "pat_personal",
      "token_prefix": "lxd_pat_ab12",
      "default_repo": "contratos-saas",
      "default_key_path": "/ruta/a/lexdag_ed25519.pem"
    }
  }
}
```

El secreto del PAT vive únicamente en el keychain nativo del sistema operativo (`github.com/zalando/go-keyring`, `service = "lexdag-cli"`, `account = "profile:<nombre>"`) o en `LEXDAG_TOKEN` en memoria del proceso.

## 7. Interfaz

Interfaz de línea de comandos (`lexdag`) 100 % en español con modo `--json` estructurado:

- **Legibilidad y accesibilidad:** tablas alineadas con símbolos explícitos independientes del color (`[OK]`, `[BLOQUEADO]`, `[CONFLICTO]`, `[+]`, `[-]`, `[~]`, `[↔]`) legibles en terminales monocromáticas y aptas para daltonismo.
- **Guía HITL explícita:** `lexdag pr view` y `lexdag pr gates` muestran el estado de las 4 Compuertas de Fusión (`G1 Citas`, `G2 Aprobación`, `G3 Conflictos`, `G4 Verificaciones`) y, cuando el PR está listo o pendiente de aprobación/fusión, imprimen una nota clara recordando que la aprobación y fusión se ejecutan únicamente desde la interfaz web.
- **Contrato OpenAPI 3.1:** la nueva ruta `GET .../documents/{docKey}/blame` queda documentada automáticamente en `/openapi.json` y `/docs` para su consumo en `web/` (`SPEC-18`).

## 8. Seguridad y privacidad

- **Protección de credenciales y secretos:**
  - PAT almacenado exclusivamente en el keychain del SO (`Windows Credential Manager`, `macOS Keychain`, `Linux Secret Service`) vía `github.com/zalando/go-keyring`, o inyectado en entorno (`LEXDAG_TOKEN`) para entornos sin interfaz gráfica. Prohibido guardar el PAT en `config.json` o aceptarlo por flag CLI en argv.
  - Claves privadas Ed25519 leídas únicamente cuando se ejecuta `lexdag commit --sign`; jamás se envían al servidor ni se escriben en `stdout`, `stderr`, `--json` ni trazas de error.
- **HITL por construcción (`ADR-0003`):**
  - El CLI nunca maneja cookies de sesión humana ni expone `approve`/`merge`/`review`. Un agente local que invoque el CLI o lea el keychain del SO solo puede acceder a un PAT (que el servidor rechaza con `403 AGENT_ACTION_FORBIDDEN` o `403 HUMAN_SESSION_REQUIRED` en `/reviews` y `/merge`).
  - `check-guardrails` (`cli-comando-prohibido`) audita el AST de `internal/cli` y `cmd/lexdag` en CI.
- **Seguridad de transporte e integridad:**
  - Rechazo por defecto de `http://` fuera de loopback (evita fuga de PAT en texto claro); validación TLS siempre activa.
  - `evidence upload` envía `expected_sha256` y `evidence download` verifica `X-LexDAG-Content-SHA256` antes de escribir el archivo destino (previniendo corrupción o manipulación en tránsito).
  - `verify --remote-commit` ejecuta verificación criptográfica Ed25519 independiente en cliente (`dag.VerifyCommit`) en lugar de confiar ciegamente en el booleano del servidor.
- **Aislamiento multi-tenant (`ADR-0004`) y privacidad (`SECURITY.md` §2):**
  - `GET .../blame` corre dentro de `postgres.WithTenantTx` bajo `FORCE ROW LEVEL SECURITY` y devuelve `404 RESOURCE_NOT_FOUND` ante accesos cross-tenant.
  - Los perfiles locales y la salida de `blame`/`commit`/`pr` no exponen PII (solo `author_id` UUID opaco y metadatos no personales).

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria (CLI) + Guardrails | `RF-1: NewRootCmdWithDeps registra comandos v0.1 y v0.2 en espanol, prohibe approve/merge/review/push/pull/clone en todo el arbol y pasa check-guardrails` |
| RF-2 | Unitaria + Integración HTTP/Postgres | `RF-2: lexdag auth login/status/logout almacena PAT solo en SecretStore sin escribir secreto en config.json, bloquea HTTP no local y gestiona auth keys con bloqueo pat_agent` |
| RF-3 | Integración CLI ↔ `lexdagd` (Postgres) | `RF-3: lexdag repo create/list/view/update (resolucion slug y uuid) y lexdag branch create/list/view/delete bloqueando borrado de main con PROTECTED_BRANCH_WRITE_FORBIDDEN` |
| RF-4 | Integración CLI ↔ `lexdagd` (Postgres) | `RF-4: lexdag commit --sign firma Ed25519 via GET /tree con --delete y --rules, rechaza main/NON_FAST_FORWARD/clave revocada y soporta firma de servidor sin --sign` |
| RF-5 | Integración HTTP + CLI (Postgres) | `RF-5: GET .../blame y lexdag blame atribuyen clausulas ignorando renumeracion ordinal pura, listan historial de clausula y preambulo y aislan cross-tenant con 404` |
| RF-6 | Integración CLI ↔ `lexdagd` (Postgres + MinIO) | `RF-6: lexdag evidence add-clause-ref/upload/list/view/download verifica SHA-256 en carga y descarga atomica y falla cerrado ante HASH_MISMATCH` |
| RF-7 | Integración CLI ↔ `lexdagd` (Postgres + MinIO) | `RF-7: lexdag pr create/list/view/update/diff/citation/checks/gates y sync manejan flujo completo y 409 MERGE_CONFLICT sin exponer approve ni merge` |
| RF-8 | Integración CLI ↔ `lexdagd` (Postgres) | `RF-8: lexdag verify --remote-commit ejecuta doble verificacion servidor + Ed25519 local (incl. clave revocada historica valida y deteccion de firma alterada) preservando modos v0.1` |

## 10. Fuera de alcance y decisiones diferidas

- UI web mínima de gobernanza (`web/` con login, vista de PR y botones web-only `Aprobar`/`Fusionar`) y promoción de `ADR-0003`/`ADR-0004` a `accepted` → `SPEC-12`.
- Comando remoto `lexdag search` conectado al motor híbrido RAG → `SPEC-14` (`v0.3`).
- Subcomando `lexdag mcp serve` (`stdio` + ping inicial contra `lexdagd`) → `SPEC-16` (`v0.3`).
- Autocompletado avanzado de shells (`ValidArgsFunction` dinámicos contra red) y empaquetado GoReleaser → diferidos fuera de `v0.2`.

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-25 | Creación en estado `En revisión` | Tarea `SPEC-11` del taskboard (`v0.2` — Etapa 11, CLI Remota `lexdag` ↔ `lexdagd`) |
| 2026-12-25 | Aprobación e implementación (`ENG-110..ENG-113`) → `Implementada` | Endpoint `GET .../blame` (sin migraciones), `internal/apiclient`, `SecretStore` (`go-keyring`), `config.json` `0600`, subcomandos `auth`/`repo`/`branch`/`commit`/`blame`/`evidence`/`pr`/`verify --remote-commit`, guardrail `review` y pruebas `RF-1..RF-8` en verde con `-race` contra PostgreSQL 17 y MinIO reales |
