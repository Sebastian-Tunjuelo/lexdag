# SPEC-04 — Diff LIS $O(n \log n)$, LCA Defensivo, 3-Way Merge, `RenderDocument` y Benchmarks

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 4 — Hito `v0.1` (Diff LIS $O(n \log n)$, LCA Defensivo, 3-Way Merge, `RenderDocument` y Benchmarks) |
| Tareas | ENG-040, ENG-041, ENG-042, ENG-043 |
| Referencias | `.agents/CONTEXT.md` §2.1, §2.4, §4, §8, §9 (`D-07`, `D-09`), §11 · `GLOSSARY.md` · `docs/ARQUITECTURA.md` §2, §7 · `ADR-0001` · `ADR-0002` · `SPEC-02` · `SPEC-03` |
| Aprobada por / fecha | Sebastián Tunjuelo / 2026-12-20 |

## 1. Contexto y objetivo

Con el parser estricto en `internal/domain/clause` (`SPEC-02`) y el motor de `terms:` exactos, reglas interdocumento y hashing canónico `v1` en `internal/domain/dag` (`SPEC-03`), `lexdag` necesita completar el núcleo determinístico de evolución de documentos contractuales dentro del paquete puro `internal/domain/dag`:

1. **Diff estructural ortogonal** con cálculo de `Moved` mediante **LIS** (*Longest Increasing Subsequence* con *patience sorting*) en $O(n \log n)$ tiempo y $O(n)$ memoria, reemplazando el DP cuadrático $O(m \cdot n)$ del prototipo `spike/diff.go` (retirado tras `v1.0`) para escalar cómodamente a 10,000 cláusulas dentro de los 512 MB RAM de Render Free (`ADR-0002`).
2. **Búsqueda defensiva del ancestro común más bajo (`FindLCA`)** sobre el DAG de confirmaciones en Go puro, detectando y rechazando grafos *criss-cross* con más de un ancestro común (`MULTIPLE_LCA_DETECTED`).
3. **3-way merge estructural en todos los niveles del árbol** (metadatos, términos exactos, preámbulo, contenido y parentesco de cláusulas, orden de hermanas en raíz y en cada padre sobreviviente, y conflicto explícito `delete-parent` vs. `edit/add/move-child`).
4. **Serialización canónica determinística (`RenderDocument`)** que vuelve a emitir Markdown canónico preservando el texto de los títulos (sin renumeración silenciosa) y ajustando profundidades `#` por delta relativo, fallando con `MAX_HEADING_DEPTH_EXCEEDED` si algún nodo supera nivel 6.
5. **Benchmarks reproducibles (`testing.B` + `benchstat`)** sobre 1,000 y 10,000 cláusulas para fijar la línea base de latencia y asignaciones del motor.

## 2. Alcance

- **Incluye:**
  - `DiffDocuments` y `DiffTrees` en `internal/domain/dag`: banderas ortogonales `Added`, `Removed`, `Modified` (vía `HashClauseV1`), `Moved` (cambio de padre o fuera de LIS por padre en $O(n \log n)$ tiempo / $O(n)$ memoria), `LevelChanged`, `MetadataChanged`, `PreambleChanged`, `TermChanges` (sobre `CanonicalTerm` de `SPEC-03`) y `RulesChanged` (sobre `HashRulesV1`).
  - `FindLCA` sobre interfaz pura `CommitGraph` (`MemoryCommitGraph` incluida), detección de grafos *criss-cross* (`MULTIPLE_LCA_DETECTED`), historias desconectadas (`NO_COMMON_ANCESTOR`) y protección defensiva contra ciclos (`INVALID_COMMIT_GRAPH`).
  - `ThreeWayMerge` en todos los niveles del árbol: fusión 3-way de metadatos, `terms:` exactos, `#preambulo`, contenido de cláusulas (ignorando renumeración ordinal), parentesco, ajuste por delta relativo de `Level`, detección de conflictos `delete-parent` vs. `edit/add/move-child`, ciclos de parentesco y conflictos de orden por padre.
  - `RenderDocument`: serialización determinística a Markdown canónico (`LF`, frontmatter ordenado, `#preambulo`, encabezados ATX + `{#clause-id}`, cuerpos normalizados) con propiedad de *round-trip* (`HashDocV1` invariante) e idempotencia.
  - Pruebas unitarias por `RF-n`, pruebas de propiedades con `pgregory.net/rapid` y benchmarks `testing.B` para 1,000 y 10,000 cláusulas.
- **No incluye (y dónde se cubre):**
  - Comandos CLI `lexdag diff` y `lexdag merge-driver` (y escritura de marcadores de conflicto en `%A`) → `SPEC-05`.
  - Diff3 intra-cláusula por líneas o párrafos → explícitamente fuera de v1 (`.agents/CONTEXT.md` §2.4).
  - Renombrado de `doc_key` → explícitamente fuera de v1 (`.agents/CONTEXT.md` §2.4; se trata como baja + alta explícita en `DiffTrees`).
  - Ejecución de 3-way merge fuera de transacción con CAS en PostgreSQL (`POST .../merge` y `sync`) → `SPEC-10`.

## 3. Requisitos funcionales

**RF-1 — Diff estructural ortogonal de documento con LIS $O(n \log n)$ (`DiffDocuments`).**

- **Dado** dos documentos canónicos `base` y `target` con el mismo `doc_key`, donde una cláusula es reordenada y renumerada (`## 4. Limitación` → `## 7. Limitación`), otra se inserta al índice `0` de raíz, otra se mueve y edita simultáneamente, otra solo cambia su nivel (`##` → `###`), cambia el preámbulo, cambian `title`/`doc_type` o cambian valores en `terms:` (incluyendo un cambio puramente sintáctico como `1 years` → `12 months` o `99.9` → `99.90`)
  **Cuando** se invoca `DiffDocuments(base, target)`
  **Entonces**:
  1. Renumerar un ordinal y reordenar marca `Moved=true` y `Modified=false`; su subcláusula hija que conserva padre y orden relativo (p. ej. `4.1` → `7.1`) **no** aparece como cambiada.
  2. Insertar o eliminar una cláusula al inicio no marca falsamente como `Moved` a las hermanas sobrevivientes cuyo orden relativo se mantuvo (cálculo mediante LIS con *patience sorting* en $O(n \log n)$ tiempo y $O(n)$ memoria).
  3. Una cláusula movida y editada simultáneamente presenta `Moved=true` y `Modified=true` de forma ortogonal.
  4. Un cambio de `Level` manteniendo padre y orden se registra con `LevelChanged=true` (`OldLevel`, `NewLevel`).
  5. `MetadataChanged` refleja cambios en `Title` o `DocType`; `PreambleChanged` refleja cambios en `Preamble` (con `OldPreambleHash`/`NewPreambleHash`); `TermChanges` compara valores canónicos exactos de `SPEC-03` (ordenados por clave), produciendo `0` cambios ante equivalencias (`1 years` == `12 months`, `99.9` == `99.90`).

- **Dado** dos documentos con `doc_key` distinto o con un término inválido en `terms:`
  **Cuando** se invoca `DiffDocuments(base, target)`
  **Entonces** devuelve `*DomainError` con código `INVALID_DOC_KEY` o `UNSUPPORTED_TERM_UNIT` respectivamente.

**RF-2 — Diff a nivel de repositorio contractual incluyendo `.lexdag/rules.yaml` (`DiffTrees`).**

- **Dado** dos instantáneas de repositorio (`baseDocs`, `targetDocs` indexados por `doc_key`) y sus conjuntos de reglas opcionales (`baseRules`, `targetRules`)
  **Cuando** se invoca `DiffTrees(baseDocs, targetDocs, baseRules, targetRules)`
  **Entonces** clasifica determinísticamente (ordenado por `doc_key`) los documentos añadidos (`AddedDocs`), eliminados (`RemovedDocs`) y modificados (`ModifiedDocs`, omitiendo documentos idénticos), y establece `RulesChanged=true` con `OldRulesHash`/`NewRulesHash` (calculados vía `HashRulesV1`) siempre que el conjunto de reglas se añada, elimine o cambie de contenido independientemente del orden de declaración en el YAML.

**RF-3 — Ancestro común más bajo defensivo sobre el DAG (`FindLCA`).**

- **Dado** un `CommitGraph` en memoria con historial lineal, bifurcación simple, fusión previa o un commit ancestro directo del otro
  **Cuando** se invoca `FindLCA(graph, hashA, hashB)`
  **Entonces** devuelve exactamente el único ancestro común más bajo en tiempo $O(V + E)$ (si `hashA == hashB`, devuelve `hashA`; si `hashA` es ancestro de `hashB`, devuelve `hashA`).

- **Dado** un `CommitGraph` *criss-cross* con dos o más ancestros comunes maximales (`lca1`, `lca2`), un par de confirmaciones sin ancestro común, una confirmación ausente del grafo o un grafo con ciclo
  **Cuando** se invoca `FindLCA(graph, hashA, hashB)`
  **Entonces** rechaza la operación sin entrar en bucle infinito devolviendo `*DomainError` con código `MULTIPLE_LCA_DETECTED` (incluyendo los hashes candidatos ordenados determinísticamente), `NO_COMMON_ANCESTOR` o `INVALID_COMMIT_GRAPH` respectivamente.

**RF-4 — 3-way merge estructural en todos los niveles del documento (`ThreeWayMerge`).**

- **Dado** tres versiones `(base, ours, theirs)` de un mismo documento contractual (`doc_key` coincidente), incluyendo el escenario estrella donde `ours` reordena y renumera una sección con su subárbol (`## 4.` → `## 7.` y `### 4.1` → `### 7.1`) mientras `theirs` edita el cuerpo de la subcláusula hija y modifica un término de portada (`uptime_sla_pct`), así como ediciones concurrentes en metadatos, `#preambulo`, reubicación de padre ortogonal a edición de contenido y cambios de orden de hermanas en niveles anidados (`###`, `####`)
  **Cuando** se invoca `ThreeWayMerge(base, ours, theirs)`
  **Entonces** converge con `0` conflictos (`HasConflicts() == false`) produciendo `MergeResult.Document` válido con el orden actualizado en todos los niveles, el contenido y términos fusionados (sin falsos conflictos ante equivalencias canónicas como `24 hours` vs. `1 days`) y el ajuste por delta relativo de `Level` en subárboles reubicados bajo un padre de distinta profundidad.

**RF-5 — Detección explícita y determinística de conflictos en 3-way merge.**

- **Dado** un escenario `(base, ours, theirs)` que presenta cualquiera de estos choques:
  1. Edición divergente (o edición vs. borrado) sobre `Title`/`DocType`, el mismo `terms:<clave>`, `#preambulo` o el contenido (`clause_hash`) de la misma cláusula (sin intentar diff3 intra-cláusula).
  2. Reubicación divergente del `ParentID` o cambio divergente de `Level` (bajo el mismo padre) de la misma cláusula, o reubicaciones cruzadas que formarían un ciclo de parentesco (`P → Q → P`).
  3. Conflicto jerárquico `delete-parent` vs. `edit/add/move-child`: un lado elimina una cláusula ancestro mientras el otro edita/reubica cualquier descendiente (directo o transitivo) o añade/mueve una cláusula bajo ese subárbol eliminado.
  4. Conflicto de orden de hermanas en cualquier nivel (raíz o padre anidado): ambos lados reordenan las hermanas sobrevivientes de ese padre de forma incompatible o insertan cláusulas nuevas distintas en el mismo hueco entre las mismas anclas.
  **Cuando** se invoca `ThreeWayMerge(base, ours, theirs)`
  **Entonces** devuelve `MergeResult.Document == nil`, `HasConflicts() == true`, `ConflictError()` envuelto con código `MERGE_CONFLICT`, y una lista ordenada determinísticamente de `MergeConflict` conteniendo `Kind`, `Target`, `Base`, `Ours` y `Theirs`.

- **Dado** un 3-way merge donde reubicar un subárbol bajo un padre más profundo provocaría que una cláusula descendiente supere el nivel 6 (`######`)
  **Cuando** se invoca `ThreeWayMerge(base, ours, theirs)`
  **Entonces** falla explícitamente con `*DomainError` de código `MAX_HEADING_DEPTH_EXCEEDED`.

**RF-6 — Serialización canónica determinística (`RenderDocument`) e invariante de *round-trip*.**

- **Dado** un `*clause.Document` válido (con frontmatter, `terms:` opcionales, `#preambulo` opcional y jerarquía de cláusulas con saltos de nivel y encabezados ordinales)
  **Cuando** se invoca `RenderDocument(doc)` y luego se parsea el resultado con `clause.ParseDocument`
  **Entonces**:
  1. Emite UTF-8 sin BOM, saltos `LF`, frontmatter YAML determinístico (`doc_key`, `title`, `doc_type`, y `terms:` ordenados por clave si existen), `#preambulo` (si no está vacío) y cada cláusula en pre-orden con `strings.Repeat("#", Level) + " " + RawHeading + " {#" + ID + "}"` (sin renumeración silenciosa de títulos).
  2. `HashDocV1(parsed)` es **idéntico** a `HashDocV1(doc)` y `RenderDocument(parsed)` es byte a byte idéntico a `RenderDocument(doc)` (idempotencia).
  3. Si alguna cláusula tiene `Level < 1`, `Level > 6` o viola la jerarquía del árbol (`ParentID != ""` con `Level <= parent.Level`), `RenderDocument` devuelve `*DomainError` con `MAX_HEADING_DEPTH_EXCEEDED` (si `Level > 6`) o error de invariante estructural.

**RF-7 — Propiedades algebraicas (`rapid`) y benchmarks `testing.B` de 1,000 y 10,000 cláusulas.**

- **Dado** generadores de propiedades `pgregory.net/rapid` sobre árboles de cláusulas y grafos DAG acíclicos, más documentos sintéticos de 1,000 y 10,000 cláusulas
  **Cuando** se ejecutan `go test -race ./internal/domain/dag/...` y `go test -bench=Benchmark -benchmem ./internal/domain/dag/...`
  **Entonces**:
  1. Se verifican las propiedades: (a) *round-trip* e idempotencia de `RenderDocument` + `ParseDocument` + `HashDocV1`, (b) invarianza de `DiffDocuments(d, d)` vacío y ausencia de falsos `Moved` ante inserciones, (c) simetría de `ThreeWayMerge(base, ours, theirs)` vs. `ThreeWayMerge(base, theirs, ours)` cuando no hay conflictos y equivalencia con el lado modificado cuando el otro iguala a `base`, y (d) correctitud de `FindLCA` sobre DAGs aleatorios (incluyendo detección de *criss-cross*).
  2. Existen y pasan `BenchmarkParseHashDiff1000Clauses`, `BenchmarkParseHashDiff10000Clauses`, `BenchmarkThreeWayMerge1000Clauses` y `BenchmarkThreeWayMerge10000Clauses` con salida compatible con `benchstat`, verificando complejidad $O(n \log n)$ / memoria lineal en 10,000 cláusulas.

## 4. Reglas de negocio

- **LIS determinístico con *patience sorting*:** la detección de `Moved` opera independientemente por cada `parentID` sobre la secuencia de hermanas sobrevivientes cuyo `ParentID` no cambió. Como cada `clause_id` es único por documento (`ADR-0002`), la subsecuencia común más larga (LCS) se reduce exactamente a LIS sobre índices enteros en $O(k \log k)$ tiempo y $O(k)$ memoria. Ante empates de longitud de LIS, *patience sorting* estándar con `<` estricto garantiza un resultado 100 % determinístico independiente del orden de iteración de mapas.
- **Preservación de `RawHeading` en merge sin renumeración silenciosa:** `RenderDocument` nunca reescribe numeración ordinal. En `ThreeWayMerge`, el `RawHeading` de una cláusula sobreviviente proviene del lado que modificó su contenido (`clause_hash`); si ningún lado modificó `clause_hash`, proviene del lado que modificó `RawHeading` (con `ours` como desempate determinístico si ambos solo cambiaron el prefijo ordinal).
- **Ajuste por delta relativo de `Level`:** al mover una cláusula `R` bajo un nuevo padre `P` (o cuando un ancestro `P` cambia su `Level` en `delta`), todo el subárbol de descendientes preservados hereda el desplazamiento relativo de profundidad de su padre, preservando saltos relativos (`child.Level - parent.Level`). Además, todo hijo sobreviviente bajo un padre no vacío debe cumplir `child.Level > parent.Level`; si algún nodo resultante supera `6`, la operación falla cerrado con `MAX_HEADING_DEPTH_EXCEEDED`.
- **Fusión de orden de hermanas por nivel:** para cada `parentID` sobreviviente (`""` y cada cláusula padre en el resultado), el orden solo converge automáticamente cuando (a) ambos lados producen el mismo orden, (b) solo un lado cambió la secuencia respecto a `base`, (c) un lado reordenó y el otro únicamente eliminó hermanas sin reordenar ni insertar en posición ambigua, o (d) ninguno reordenó las hermanas sobrevivientes de `base` y las inserciones nuevas de ambos lados caen en huecos distintos respecto a las anclas de `base`. En cualquier otro caso (reordenamientos divergentes o inserciones concurrentes en el mismo hueco), se emite conflicto explícito `ConflictOrder`.
- **Sin diff3 intra-cláusula:** cualquier modificación concurrente y divergente del cuerpo o encabezado normalizado de una misma cláusula (o del preámbulo) genera `MergeConflict` completo con `(Base, Ours, Theirs)` (`.agents/CONTEXT.md` §2.4).
- **Pureza del dominio:** todo el código de `SPEC-04` vive en `internal/domain/dag` sin importar `os`, `io/fs`, `net`, `database/sql` ni CLI (`depguard`).

## 5. Contrato de API / Interfaces

Extensión del paquete Go `internal/domain/dag` (complementando los tipos y funciones de `SPEC-03`):

```go
const (
	ErrCodeMaxHeadingDepthExceeded = "MAX_HEADING_DEPTH_EXCEEDED"
	ErrCodeMultipleLCADetected     = "MULTIPLE_LCA_DETECTED"
	ErrCodeMergeConflict           = "MERGE_CONFLICT"
	ErrCodeNoCommonAncestor        = "NO_COMMON_ANCESTOR"
	ErrCodeInvalidCommitGraph      = "INVALID_COMMIT_GRAPH"
)

type ClauseChange struct {
	ID           string
	Added        bool
	Removed      bool
	Modified     bool // clause_hash (HashClauseV1) cambió
	Moved        bool // ParentID cambió o quedó fuera de la LIS de hermanas
	LevelChanged bool // OldLevel != NewLevel en cláusula sobreviviente
	OldPos       int
	NewPos       int
	OldParent    string
	NewParent    string
	OldLevel     int
	NewLevel     int
}

type TermChange struct {
	Key string
	Old *CanonicalTerm // nil si fue añadido
	New *CanonicalTerm // nil si fue eliminado
}

type DocDiff struct {
	DocKey          string
	MetadataChanged bool
	OldTitle        string
	NewTitle        string
	OldDocType      string
	NewDocType      string
	PreambleChanged bool
	OldPreambleHash string
	NewPreambleHash string
	TermChanges     []TermChange
	Clauses         map[string]ClauseChange
}

type RepoDiff struct {
	AddedDocs    []string
	RemovedDocs  []string
	ModifiedDocs map[string]DocDiff
	RulesChanged bool
	OldRulesHash string
	NewRulesHash string
}

type CommitGraph interface {
	Parents(commitHash string) ([]string, bool)
}

type MemoryCommitGraph map[string][]string

func (g MemoryCommitGraph) Parents(commitHash string) ([]string, bool)

type ConflictKind string

const (
	ConflictMetadata              ConflictKind = "metadata"
	ConflictTerm                  ConflictKind = "term"
	ConflictPreamble              ConflictKind = "preamble"
	ConflictClauseContent         ConflictKind = "clause_content"
	ConflictParentMove            ConflictKind = "parent_move"
	ConflictLevel                 ConflictKind = "level"
	ConflictParentCycle           ConflictKind = "parent_cycle"
	ConflictDeleteParentEditChild ConflictKind = "delete_parent_edit_child"
	ConflictOrder                 ConflictKind = "order"
)

type MergeConflict struct {
	Kind   ConflictKind
	Target string // "meta:title", "term:<k>", "preambulo", "<clause_id>", "order:<parent|root>"
	Base   string
	Ours   string
	Theirs string
}

type MergeResult struct {
	Document  *clause.Document // nil si len(Conflicts) > 0
	Conflicts []MergeConflict
}

func (r MergeResult) HasConflicts() bool
func (r MergeResult) ConflictError() error // nil si !HasConflicts(), si no *DomainError{Code: ErrCodeMergeConflict}

func DiffDocuments(base, target *clause.Document) (DocDiff, error)
func DiffTrees(baseDocs, targetDocs map[string]*clause.Document, baseRules, targetRules *RuleSet) (RepoDiff, error)
func FindLCA(graph CommitGraph, hashA, hashB string) (string, error)
func ThreeWayMerge(base, ours, theirs *clause.Document) (MergeResult, error)
func RenderDocument(doc *clause.Document) ([]byte, error)
```

## 6. Modelo de datos

No aplica — dominio puro en memoria (la persistencia de ramas, confirmaciones, árboles y `merge` CAS en PostgreSQL inicia en `SPEC-08` y `SPEC-10`).

## 7. Interfaz

No aplica — paquete Go puro consumido por el CLI (`SPEC-05`) y el backend HTTP (`SPEC-08`, `SPEC-10`).

## 8. Seguridad y privacidad

- **Resistencia a agotamiento de memoria (DoS en Render 512 MB):** la reducción LCS → LIS en $O(n \log n)$ tiempo y $O(n)$ memoria elimina la matriz cuadrática de ~800 MB en documentos de 10,000 cláusulas (`ADR-0002`).
- **Prevención de bucles infinitos y árboles corruptos:** `FindLCA` valida aciclicidad al recorrer el grafo (`INVALID_COMMIT_GRAPH`); `ThreeWayMerge` detecta ciclos de parentesco (`ConflictParentCycle`) y `RenderDocument` rechaza niveles fuera de `1..6` (`MAX_HEADING_DEPTH_EXCEEDED`).
- **Inmutabilidad y pureza:** ninguna función muta los `*clause.Document` o mapas de entrada ni accede a filesystem, red o entorno (`depguard`); `RenderDocument` escapa correctamente valores YAML mediante `gopkg.in/yaml.v3` para impedir inyección de delimitadores `---` en frontmatter.

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria | `RF-1: DiffDocuments calcula Moved por LIS sin falsos positivos, separa Modified, detecta LevelChanged/PreambleChanged y normaliza terms` |
| RF-2 | Unitaria | `RF-2: DiffTrees clasifica documentos agregados/eliminados/modificados y detecta RulesChanged por HashRulesV1` |
| RF-3 | Unitaria | `RF-3: FindLCA resuelve ancestro comun unico y rechaza criss-cross (MULTIPLE_LCA_DETECTED), desconectados y ciclos` |
| RF-4 | Unitaria | `RF-4: ThreeWayMerge converge escenario estrella, fusiona orden en todos los niveles y ajusta Level por delta relativo` |
| RF-5 | Unitaria | `RF-5: ThreeWayMerge detecta conflictos de contenido/terminos/preambulo/orden, delete-parent vs edit-child, ciclos y profundidad mayor a 6` |
| RF-6 | Unitaria | `RF-6: RenderDocument serializa Markdown canonico sin renumeracion silenciosa, cumple round-trip de HashDocV1 y valida profundidad maxima` |
| RF-7 | Property (`rapid`) + Benchmark | `RF-7: Propiedades rapid de diff/merge/LCA/RenderDocument y benchmarks testing.B en 1k y 10k clausulas` |

## 10. Fuera de alcance y decisiones diferidas

- Exposición por línea de comandos (`lexdag diff`, `lexdag merge-driver`) y escritura de marcadores de conflicto en `%A` → `SPEC-05`.
- Fusión a nivel de repositorio multi-documento en servidor con CAS y cálculo de `gate_attestation_hash` → `SPEC-10`.
- Renumeración automática asistida como herramienta editorial explícita (opt-in) → diferida fuera de v1 (`ADR-0002` prohíbe renumeración silenciosa).
- Merge recursivo multi-ancestro (estrategia *ort* / *virtual merge base* ante grafos *criss-cross*) → diferido fuera de v1; v1 falla explícitamente con `MULTIPLE_LCA_DETECTED`.

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-20 | Creación en estado `En revisión` | Tarea `SPEC-04` del taskboard (`v0.1` — Etapa 4) |
| 2026-12-20 | Aprobación humana (`NO_COMMON_ANCESTOR` e `INVALID_COMMIT_GRAPH` añadidos a `docs/ARQUITECTURA.md` §7 y `golang.org/x/perf/cmd/benchstat` fijado en `tools.mod` con receta `just bench`) y cambio de estado a `Aprobada` | Aprobación del líder humano |
| 2026-12-20 | Implementación completa de `ENG-040..043` en `internal/domain/dag` (`errors.go`, `diff.go`, `lca.go`, `render.go`, `merge.go`, TDD `RF-1..RF-6`, propiedades `rapid` y benchmarks `testing.B` en 1k/10k cláusulas). Benchmarks (`-count=3`, AMD Ryzen 7 250): `ParseHashDiff1000` ~10.1 ms/op (7.0 MB/op), `ParseHashDiff10000` ~78.0 ms/op (71.8 MB/op), `ThreeWayMerge1000` ~3.6 ms/op (3.2 MB/op), `ThreeWayMerge10000` ~34.1 ms/op (31.5 MB/op). Verificado con `just ci` en verde | Cierre de implementación (`Implementada`) |
