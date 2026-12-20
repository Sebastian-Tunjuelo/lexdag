# SPEC-05 — CLI Local y *Git Merge Driver*

| Campo | Valor |
| --- | --- |
| Estado | En revisión |
| Etapa | 5 — Hito `v0.1` (CLI Local + *Git Merge Driver*) |
| Tareas | ENG-050, ENG-051, ENG-052, ENG-053 |
| Referencias | `.agents/CONTEXT.md` §2.1, §2.4, §3, §4, §6, §9 (`D-02`, `D-03`, `D-04`, `D-05`, `D-06`, `D-07`, `D-08`, `D-09`), §11 · `GLOSSARY.md` · `SECURITY.md` · `NOTICE` · `docs/ARQUITECTURA.md` §2, §7 · `ADR-0001` · `ADR-0002` · `ADR-0003` · `SPEC-02` · `SPEC-03` · `SPEC-04` |
| Aprobada por / fecha | — |

## 1. Contexto y objetivo

Con todo el núcleo determinístico puro completado en `internal/domain/clause` (`SPEC-02`) e `internal/domain/dag` (`SPEC-03` y `SPEC-04`), esta especificación entrega el producto publicable del hito **`v0.1`**: un único binario CLI en Go (`cmd/lexdag`) construido con `github.com/spf13/cobra` que expone las capacidades locales (`fmt`, `diff`, `check`, `keygen`, `verify`) y el ***Git merge driver*** (`merge-driver`) utilizable sobre cualquier repositorio Git sin necesidad de servidor ni almacén propietario.

Al cerrarse esta especificación (hito `v0.1`), se valida de extremo a extremo el escenario estrella basado en plantillas CC BY 4.0 adaptadas de Common Paper y Bonterms sobre un repositorio Git real y se promueven `ADR-0001` y `ADR-0002` de `Proposed` a `Accepted` (`planning/pbp-development.md` §2).

## 2. Alcance

- **Incluye:**
  - Binario único `cmd/lexdag` + paquete `internal/cli` sobre `github.com/spf13/cobra` (usando `RunE`, validadores `Args`, `OutOrStdout()`/`ErrOrStderr()` y árbol de comandos instanciable por test sin estado global mutable).
  - Subcomandos locales de `v0.1`: `fmt`, `diff`, `check`, `keygen`, `verify` y `merge-driver`, con soporte uniforme de flag `--json` y códigos de salida determinísticos para uso humano y CI.
  - Garantía explícita de que `lexdag` **no** expone `approve`, `merge`, `push`, `pull` ni `clone` (`.agents/CONTEXT.md` §2.4 y `ADR-0003`).
  - Formato PEM estándar (`crypto/x509` + `encoding/pem`) para claves locales Ed25519 en `keygen`/`verify` (PKCS#8 privada `0600` y PKIX pública `0644`).
  - Fixtures demostrativos adaptados bajo CC BY 4.0 en `datasets/demo-v01/` (referenciados en `NOTICE`), documentación de configuración de Git (`merge.lexdag.driver` y `.gitattributes`) en `README.md`, y pruebas de integración CLI + `git merge` real sobre el escenario estrella.
  - Transición de `ADR-0001` y `ADR-0002` de `status: proposed` a `status: accepted` al completar `ENG-053`.
- **No incluye (y dónde se cubre):**
  - Comandos remotos contra `lexdagd` (`auth`, `repo`, `branch`, `commit --sign`, `blame`, `evidence`, `pr`, `verify` remoto) y almacenamiento de PAT en el keychain del SO → `SPEC-11`.
  - Subcomando `lexdag mcp serve` → `SPEC-16`.
  - Subcomandos `approve` y `merge`, almacén `.lexdag/` con `push`/`pull`/`clone`, parseo de `.docx`/PDF o diff3 intra-cláusula por párrafos → explícitamente fuera de v1 (`.agents/CONTEXT.md` §2.4).

## 3. Requisitos funcionales

**RF-1 — Estructura del binario `lexdag`, idioma español, `--json` y exclusiones HITL.**

- **Dado** una invocación del árbol de comandos creado por `cli.NewRootCmd`
  **Cuando** se inspeccionan los subcomandos registrados, la salida `--help` y la ejecución con `--json` ante entradas válidas o inválidas
  **Entonces**:
  1. Registra exactamente los subcomandos de negocio `fmt`, `diff`, `check`, `keygen`, `verify` y `merge-driver` (más `help`/`completion` estándar de Cobra), y **no** existe ningún subcomando ni alias llamado `approve`, `merge`, `push`, `pull` o `clone`.
  2. Toda ayuda, aviso y mensaje de error legible por humanos está redactado 100 % en español; toda salida `--json` emite un único documento JSON determinístico en `stdout` y, en caso de error, incluye `code` (`UPPER_SNAKE_CASE` según `docs/ARQUITECTURA.md` §7) y `message` en español.
  3. Toda entrada/salida pasa por `cmd.InOrStdin()`, `cmd.OutOrStdout()` y `cmd.ErrOrStderr()` (sin `os.Exit` dentro de `RunE`).

**RF-2 — Formateo determinístico de identificadores (`lexdag fmt`).**

- **Dado** uno o más archivos Markdown canónicos (o `-` leyendo desde `stdin`) con encabezados ATX sin `{#clause-id}`, saltos `CRLF`/BOM/NFD y encabezados con `{#id-existente}`
  **Cuando** se ejecuta `lexdag fmt` sin flags, con `--write` (`-w`) o con `--check` (flags `--write` y `--check` mutuamente exclusivos)
  **Entonces**:
  1. Sin `--write` ni `--check` sobre un único archivo (o `-`), emite el resultado de `clause.FormatIDs` a `stdout` con código de salida `0` (si se pasan múltiples archivos sin `--write`/`--check`, rechaza con código `2`).
  2. Con `--write`, reescribe únicamente los archivos cuyo contenido cambió mediante escritura atómica (archivo temporal en el mismo directorio + reemplazo), preservando `{#id-existente}` y cumpliendo idempotencia en ejecuciones sucesivas.
  3. Con `--check`, no modifica ningún archivo: sale con código `0` si todos los archivos ya están formateados o con código `1` listando los archivos desactualizados (en texto español o `--json`).
  4. Ante un frontmatter mal delimitado (`INVALID_FRONTMATTER`) o error de E/S, no modifica el archivo original y devuelve código distinto de `0`.

**RF-3 — Diff estructural ortogonal entre documentos (`lexdag diff`).**

- **Dado** dos archivos contractuales `<base.md>` y `<target.md>` (y opcionalmente `--rules-base <r1.yaml>` y `--rules-target <r2.yaml>`)
  **Cuando** se ejecuta `lexdag diff <base.md> <target.md>` (con o sin `--json` y `--exit-code`)
  **Entonces**:
  1. Parsea ambos documentos con `clause.ParseDocument` y calcula `dag.DiffDocuments` (más `HashRulesV1` si se proporcionan archivos de reglas).
  2. Muestra en español (o en JSON estructurado y ordenado por `clause_id`) `metadata_changed`, `preamble_changed`, `rules_changed`, `term_changes` con valores canónicos exactos y cada cláusula cambiada con sus banderas ortogonales (`added`, `removed`, `modified`, `moved`, `level_changed`, `old_parent`, `new_parent`, `old_pos`, `new_pos`, `old_level`, `new_level`).
  3. Ante renumeración ordinal pura (`## 4.` → `## 7.`) sin cambio de contenido ni de orden relativo, reporta ausencia de cambios; si hubo reordenamiento y renumeración, reporta `Movida` sin `Modificada`.
  4. Retorna código `0` por defecto; con `--exit-code`, retorna `0` si no hay cambios y `1` si existe al menos un cambio.

**RF-4 — Validación integral para flujo local y CI (`lexdag check`).**

- **Dado** una o más rutas de archivos `.md` o directorios de contratos (p. ej. `lexdag check datasets/demo-v01/`) y opcionalmente `--rules <path>` (o `.lexdag/rules.yaml` autodetectado si existe en el directorio objetivo o raíz de trabajo)
  **Cuando** se ejecuta `lexdag check <rutas...>` (con o sin `--json`)
  **Entonces**:
  1. Descubre determinísticamente (orden lexicográfico, omitiendo directorios ocultos como `.git`) los archivos `.md` indicados, valida cada documento con `clause.ParseDocument`, verifica unicidad de `doc_key` entre los documentos cargados (`DUPLICATE_DOC_KEY`), valida `terms:` y `HashDocV1`, ejecuta `clause.CheckDanglingRefs` (`DANGLING_CLAUSE_REFERENCE`) y, cuando hay archivo de reglas, ejecuta `dag.ParseRules` (`INVALID_RULES_FILE`) y `dag.EvaluateRules` (`TERM_RULE_VIOLATION` / `UNSUPPORTED_TERM_UNIT`).
  2. Si todos los documentos y reglas pasan con `0` errores y `0` hallazgos, imprime resumen aprobatorio en español (o JSON `{"ok": true, ...}`) y retorna código `0`.
  3. Si existe cualquier error de parseo, `doc_key` duplicado, referencia colgante o regla violada, lista todos los hallazgos ordenados determinísticamente con archivo, código de error estable y mensaje en español, y retorna código `1`.

**RF-5 — Generación de claves Ed25519 y verificación criptográfica/integridad (`lexdag keygen` y `lexdag verify`).**

- **Dado** una ruta de salida para `lexdag keygen --out <directorio-o-prefijo>` (con `--force` opcional)
  **Cuando** se ejecuta `lexdag keygen`
  **Entonces** genera un par Ed25519 mediante `dag.GenerateKeyPair(nil)`, guarda la clave privada en PEM PKCS#8 con permisos restrictivos (`0600` en Unix) y la pública en PEM PKIX (`0644`), rechaza sobrescribir una clave privada existente si no se pasa `--force`, imprime únicamente `key_id` y las rutas creadas (nunca el material privado en `stdout`, `stderr` ni `--json`) y retorna código `0`.

- **Dado** documentos locales o un manifiesto JSON de `dag.SignedCommit` junto con una clave pública PEM (`--public-key`) y banderas opcionales `--tree <ruta>`, `--expected-hash <sha256>`, `--mode live|historical`, `--revoked-at <rfc3339>` y `--server-received-at <rfc3339>`
  **Cuando** se ejecuta `lexdag verify`
  **Entonces**:
  1. En modo documento/árbol (`lexdag verify <rutas...> [--rules <path>] [--expected-hash <sha256>]`), recomputa `doc_tree_hash` / `repo_tree_hash` con `SPEC-03` y falla con código `1` si `--expected-hash` no coincide.
  2. En modo confirmación firmada (`lexdag verify --commit <commit.json> --public-key <pub.pem> [...]`), verifica `dag.VerifyCommit` (despacho `v*`, firma Ed25519 y política anti-*backdating* con `revoked_at`/`server_received_at`) y, si se provee `--tree`, recomputa `repo_tree_hash` desde disco para confirmar coincidencia exacta con `commit.Payload.RepoTreeHash`; retorna `0` si es válido o `1` con código `INVALID_SIGNATURE` (o discrepancia de hash) ante cualquier alteración o clave revocada.

**RF-6 — *Git Merge Driver* semántico (`lexdag merge-driver`).**

- **Dado** una invocación con el protocolo oficial de Git `lexdag merge-driver <base:%O> <ours:%A> <theirs:%B> [marker-size:%L] [pathname:%P]`
  **Cuando** se ejecuta sobre tres archivos contractuales canónicos
  **Entonces**:
  1. Parsea `%O`, `%A` y `%B` con `clause.ParseDocument` y ejecuta `dag.ThreeWayMerge(base, ours, theirs)`.
  2. Si `len(Conflicts) == 0`, serializa el documento resultante mediante `dag.RenderDocument(res.Document)`, sobrescribe `%A` de forma segura y retorna código `0` para que Git acepte la fusión automáticamente.
  3. Si `len(Conflicts) > 0`, escribe en `%A` marcadores estándar de longitud `%L` (por defecto `7`: `<<<<<<< ours`, `||||||| base`, `=======`, `>>>>>>> theirs`) detallando cada conflicto a nivel completo de cláusula/término/preámbulo/metadato/orden (sin diff3 intra-cláusula por líneas), emite el diagnóstico `MERGE_CONFLICT` en `stderr` y retorna código `1` para que Git detenga el merge y marque el archivo en conflicto.
  4. Si cualquiera de los archivos falla al parsear o `ThreeWayMerge`/`RenderDocument` devuelve un error fatal (p. ej. `MAX_HEADING_DEPTH_EXCEEDED`), preserva el contenido original de `%A` sin corromperlo, informa el código de error estable en `stderr` y retorna código `1` (*fail-closed*).

**RF-7 — Integración end-to-end con `git merge` real sobre el escenario estrella y cierre de `v0.1`.**

- **Dado** los fixtures demostrativos CC BY 4.0 (`datasets/demo-v01/` con SLA adaptado de Bonterms, CSA adaptado de Common Paper y `.lexdag/rules.yaml`), el binario `lexdag` compilado y un repositorio Git temporal configurado con `git config merge.lexdag.driver` y `.gitattributes`
  **Cuando** se ejecuta la suite de pruebas de integración CLI con `git merge` real
  **Entonces**:
  1. **Escenario estrella (fusión limpia + detección interdocumento):** rama A reordena y renumera `## 4. Limitación de responsabilidad` → `## 7.` (con `### 7.1 Tope general`) mientras rama B edita `### 4.1 Tope general` (`12 meses` → `6 meses`) y baja `uptime_sla_pct` de `99.9` a `99.5`; `git merge rama-b` termina con código `0` sin conflictos, el archivo fusionado parsea limpio con ambos cambios preservados, y ejecutar `lexdag check` contra el CSA hermano y `.lexdag/rules.yaml` retorna código `1` con `TERM_RULE_VIOLATION`.
  2. **Escenario de conflicto real:** dos ramas editan el cuerpo de `#tope-general` de forma divergente; `git merge` retorna código distinto de `0`, deja el archivo marcado como `unmerged` en `git status --porcelain` y el archivo contiene los marcadores con las tres versiones `(ours, base, theirs)`.
  3. Al completar `ENG-053`, `README.md` documenta la configuración del *Git merge driver* y los comandos `v0.1`, y `ADR-0001` y `ADR-0002` cambian a `status: accepted`.

## 4. Reglas de negocio

- **Convención única de códigos de salida:**
  - `0`: operación exitosa (sin violaciones, sin conflictos y sin cambios pendientes en modos `--check` / `--exit-code`).
  - `1`: fallo esperado de dominio/negocio (`fmt --check` con diferencias, `diff --exit-code` con cambios, `check` con errores o hallazgos, `verify` con hash/firma inválida, `merge-driver` con conflicto o error *fail-closed*).
  - `2`: error de invocación/flags/argumentos o error de E/S en comandos interactivos (`fmt`, `diff`, `check`, `keygen`, `verify`).
- **Seguridad en escritura de archivos:** `fmt --write` y `merge-driver` escriben siempre en un archivo temporal dentro del mismo directorio destino y reemplazan el archivo objetivo evitando truncamientos parciales (con manejo compatible en Windows y Unix).
- **Portabilidad Windows / Linux / macOS:** los tests de integración de `git merge` construyen la línea de `merge.lexdag.driver` escapando correctamente rutas con forward slashes (`/`) para el shell POSIX invocado por Git en Windows (Git Bash / `sh.exe`), garantizando ejecución verde en Windows local y CI Linux.
- **Separación estricta de capas:** `internal/cli` y `cmd/lexdag` solo orquestan E/S, flags, formato de salida y llamadas a `internal/domain/clause` e `internal/domain/dag`; ninguna lógica de hashing, diff, merge o reglas se duplica fuera de `internal/domain/`.
- **Resolución determinística de `.lexdag/rules.yaml` en `check`:** (1) si se pasa `--rules <path>`, se exige esa ruta y falla con error si no existe; (2) si no se pasa `--rules`, se busca `.lexdag/rules.yaml` en el directorio de trabajo actual y, en su defecto, `<dir>/.lexdag/rules.yaml` cuando se recibe un único directorio como argumento; (3) si no existe en ninguno, `check` evalúa solo gramática, unicidad de `doc_key`, `terms:` y referencias cruzadas sin error.
- **Convención de rutas de `keygen --out`:** si `--out` apunta a un directorio existente (o termina en separador `/` o `\`), escribe `<out>/lexdag_ed25519.pem` (`0600`) y `<out>/lexdag_ed25519.pub.pem` (`0644`); si es un prefijo de archivo (p. ej. `claves/autor`), escribe `<out>.pem` y `<out>.pub.pem`.
- **Atribución CC BY 4.0:** todo documento contractual en `datasets/demo-v01/` incluye aviso demostrativo sin asesoría legal y se mantiene atribuido en [`NOTICE`](../../NOTICE) sin PII.

## 5. Contrato de API / Interfaces

Árbol CLI (`cmd/lexdag` + `internal/cli`):

```text
lexdag [--json]
├── fmt [--write|-w | --check] <ruta...|->
├── diff [--exit-code] [--rules-base <path>] [--rules-target <path>] <base.md> <target.md>
├── check [--rules <path>] <ruta...>
├── keygen --out <dir-o-prefijo> [--force]
├── verify [rutas...] [--rules <path>] [--expected-hash <sha256>]
│          [--commit <commit.json> --public-key <pub.pem> [--tree <ruta>] [--mode live|historical] [--revoked-at <rfc3339>] [--server-received-at <rfc3339>]]
└── merge-driver <base:%O> <ours:%A> <theirs:%B> [marker-size:%L] [pathname:%P]
```

Firma pública en `internal/cli` para testabilidad hermética:

```go
package cli

type ExitError struct {
	Code    int
	ErrCode string // código estable UPPER_SNAKE_CASE cuando aplica
	Message string
	Cause   error
}

func (e *ExitError) Error() string
func (e *ExitError) Unwrap() error

func NewRootCmd(version string) *cobra.Command
func Execute(args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int
```

Contrato JSON de error estable (`--json`, `stdout` o `stderr` según comando; en comandos interactivos con `--json` se emite el JSON estructurado en `stdout` para facilitar pipelines `jq`):

```json
{
  "ok": false,
  "error": {
    "code": "MERGE_CONFLICT",
    "message": "Se detectaron conflictos estructurales durante la fusión de 3 vías"
  }
}
```

Códigos de error estables emitidos por el CLI: todos los de `SPEC-02`, `SPEC-03` y `SPEC-04` (`docs/ARQUITECTURA.md` §7), más `DUPLICATE_DOC_KEY` en `lexdag check`.

## 6. Modelo de datos

No aplica — operación local sobre archivos Markdown canónicos, `.lexdag/rules.yaml`, claves PEM locales y manifiestos JSON `SignedCommit` en disco (sin base de datos ni almacén `.lexdag/` de commits).

## 7. Interfaz

Interfaz de línea de comandos (`lexdag`) 100 % en español en texto humano y con modo estructurado `--json`:

- **Salida humana (`diff` / `check` / `verify`):** legible en terminales monocromáticas y accesible para daltonismo (símbolos explícitos `[+]`, `[-]`, `[~]`, `[↔]`, `[!]`, sin depender únicamente del color ANSI).
- **Configuración recomendada de *Git merge driver*** (documentada en `README.md`):

```ini
# .git/config
[merge "lexdag"]
    name = Driver de fusion semantica lexdag
    driver = lexdag merge-driver %O %A %B %L %P
```

```text
# .gitattributes (acotado al directorio de contratos para no afectar README.md)
contratos/**/*.md merge=lexdag
```

## 8. Seguridad y privacidad

- **Protección de claves privadas (`keygen`):** creación del archivo de clave privada PKCS#8 con permisos `0600` (`os.OpenFile` con bandera `O_CREATE|O_EXCL` salvo `--force`), prohibido escribir material de clave privada a `stdout`, `stderr`, logs o salidas `--json`.
- **HITL por construcción (`ADR-0003`):** ausencia total de subcomandos `approve` y `merge` en el binario CLI, verificada automáticamente por prueba unitaria (`RF-1`).
- **Prevención de *path traversal* y corrupción de archivos:** `fmt --write` y `merge-driver` solo operan sobre las rutas explícitamente pasadas por el usuario o por Git, usando escritura segura; `merge-driver` es *fail-closed* ante archivos corruptos o malformados (preserva `%A` y retorna `1`).
- **Privacidad (`SECURITY.md` §2):** los fixtures demostrativos en `datasets/demo-v01/` derivan exclusivamente de plantillas CC BY 4.0 adaptadas y contienen cero PII.

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria (CLI) | `RF-1: NewRootCmd registra los 6 subcomandos v0.1 en espanol, soporta --json y prohibe approve/merge/push/pull/clone` |
| RF-2 | CLI | `RF-2: lexdag fmt formatea stdout, stdin, --write atomico idempotente y --check con codigos de salida` |
| RF-3 | CLI | `RF-3: lexdag diff reporta banderas ortogonales, terminos canonicos, reglas opcionales, --json y --exit-code` |
| RF-4 | CLI | `RF-4: lexdag check valida gramatica, doc_key unico, referencias colgantes y rules.yaml devolviendo 0 o 1` |
| RF-5 | CLI | `RF-5: lexdag keygen protege clave privada 0600 sin filtrar secreto y lexdag verify valida hashes, firmas Ed25519 y anti-backdating` |
| RF-6 | CLI | `RF-6: lexdag merge-driver fusiona limpiamente sobre %A con exit 0, escribe marcadores en conflicto con exit 1 y falla cerrado ante errores` |
| RF-7 | Integración (`git`) | `RF-7: Escenario estrella Common Paper/Bonterms con git merge real (fusión limpia + lexdag check critical y escenario de conflicto unmerged)` |

## 10. Fuera de alcance y decisiones diferidas

- Comandos remotos `auth`, `repo`, `branch`, `commit --sign`, `blame`, `evidence`, `pr` y `verify` contra `lexdagd` → `SPEC-11`.
- Almacenamiento cifrado de credenciales en el keychain del sistema operativo → `SPEC-11`.
- Comando `lexdag search` remoto → `v0.3` (`SPEC-14`).
- Servidor MCP `lexdag mcp serve` (`stdio`) → `SPEC-16`.
- Empaquetado de binarios release multiplataforma (GoReleaser / Homebrew) → diferido fuera de `SPEC-05` (tras validar `v0.1`).

## 11. Preguntas abiertas

| # | Pregunta | Propuesta vigente | Responsable | Fecha límite | Bloquea |
| - | -------- | ----------------- | ----------- | ------------ | ------- |
| 1 | Protección de la clave privada PEM generada por `lexdag keygen` en `v0.1` (sin servidor ni keychain aún) | Guardar clave privada en formato PKCS#8 PEM con permisos `0600` (y prohibir sobrescritura sin `--force`) documentando advertencia de seguridad; delegar el keychain del SO a `SPEC-11` | Líder del proyecto | Al aprobar `SPEC-05` | No |
| 2 | Añadir el código `DUPLICATE_DOC_KEY` (`400` / CLI) al catálogo de `docs/ARQUITECTURA.md` §7 para archivos con el mismo `doc_key` en `lexdag check` | Añadir `DUPLICATE_DOC_KEY` a `docs/ARQUITECTURA.md` §7 al aprobar `SPEC-05` | Líder del proyecto | Al aprobar `SPEC-05` | No |
| 3 | Ubicación de los fixtures demostrativos CC BY 4.0 del escenario estrella usados por CLI y documentación | Crear `datasets/demo-v01/` (enlazado en `NOTICE` y `README.md`) manteniendo `spike/testdata/` congelado como artefacto histórico de Fase 0 | Líder del proyecto | Al aprobar `SPEC-05` | No |

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-20 | Creación en estado `En revisión` | Tarea `SPEC-05` del taskboard (`v0.1` — Etapa 5) |
