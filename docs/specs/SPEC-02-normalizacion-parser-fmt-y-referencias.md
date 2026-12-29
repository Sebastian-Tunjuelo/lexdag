# SPEC-02 — Normalización, Parser Estricto `goldmark`, `fmt` y Referencias

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 2 — Hito `v0.1` (Normalización, Parser Estricto, `fmt` y Referencias) |
| Tareas | ENG-020, ENG-021, ENG-022, ENG-023 |
| Referencias | `.agents/CONTEXT.md` §4, §9 (`D-06`, `D-07`), §11 · `GLOSSARY.md` · `docs/ARQUITECTURA.md` §2, §7 · `ADR-0001` · `ADR-0002` |
| Aprobada por / fecha | Sebastián Tunjuelo / 2026-12-19 |

## 1. Contexto y objetivo

Para versionar contratos por cláusula con hashes estables entre Windows, Linux y CI, `lexdag` necesita un paquete de dominio puro (`internal/domain/clause`) que convierta cualquier documento Markdown canónico en una estructura de cláusulas inequívoca y libre de ambigüedades de formato.

Esta spec lleva a producción y endurece los hallazgos de `spike/` (retirado tras `v1.0`; normalización LF/BOM/NFC/trim, `goldmark` con `parser.WithAttribute()` y `extension.Table`, exclusión de ordinales en títulos, cuerpo padre sin hijas y referencias cruzadas) e incorpora el formateador determinístico `FormatIDs` (`lexdag fmt`), todo protegido con TDD, `pgregory.net/rapid` y `Fuzz*`.

## 2. Alcance

- **Incluye:**
  - `Normalize`: eliminación de BOM UTF-8, `CRLF/CR → LF`, Unicode NFC (`golang.org/x/text/unicode/norm`) y trim de espacios/tabs al final de línea.
  - Separación y validación sintáctica de frontmatter YAML (`doc_key`, `title`, `doc_type` obligatorios; mapa opcional `terms:` preservado en crudo para `SPEC-03`).
  - Parser estricto `yuin/goldmark` (instancia reutilizable, `parser.WithAttribute()` + `extension.Table`, `WithAutoHeadingID()` desactivado).
  - Preámbulo opcional (`#preambulo`) y extracción de `normalized_body` por rangos de bytes **excluyendo subcláusulas hijas**.
  - `StripOrdinalPrefix` para excluir numeración ordinal inicial (`## 4.` → `## 7.`) en `normalized_heading`.
  - Extracción de referencias cruzadas `[texto](#clause-id)` y `CheckDanglingRefs`.
  - `FormatIDs` (motor de `lexdag fmt`) determinístico e idempotente.
  - Pruebas unitarias, propiedades `rapid` y `FuzzParseDocument`.
- **No incluye (y dónde se cubre):**
  - Conversión/normalización aritmética de unidades en `terms:`, reglas `.lexdag/rules.yaml`, hashing `lexdag-*-v1` y firmas Ed25519 → `SPEC-03`.
  - Diff LCS ortogonal, LCA defensivo y 3-way merge → `SPEC-04`.
  - Comandos CLI `lexdag fmt` / `lexdag check` → `SPEC-05`.
  - Exposición HTTP `POST /api/v1/parse` y `POST /api/v1/format` → `SPEC-08`.

## 3. Requisitos funcionales

**RF-1 — Normalización determinística de entrada (`Normalize`).**

- **Dado** un documento con BOM UTF-8 (`EF BB BF`), saltos de línea `CRLF` o `CR`, texto Unicode NFD y espacios/tabs al final de líneas
  **Cuando** se invoca `Normalize(raw)`
  **Entonces** el resultado no contiene BOM, usa únicamente `LF`, está en forma Unicode NFC, no tiene espacios/tabs al final de línea y es idéntico byte a byte al resultado de normalizar la versión NFC/LF limpia (el recorte de saltos extremos `\n` por sección se aplica al extraer `Preamble` y `NormalizedBody`).

**RF-2 — Parseo y validación estricta de frontmatter YAML.**

- **Dado** un documento normalizado que comienza con `---\n` y cierra con `\n---\n` (o `\n---` al EOF) y define `doc_key` acorde a `^[a-z0-9][a-z0-9_-]*$`, `title` y `doc_type` no vacíos (más un mapa opcional `terms:`, aceptando valores numéricos YAML con o sin comillas, p. ej. `99.9` y `"99.9"`)
  **Cuando** se invoca `ParseDocument(raw)`
  **Entonces** decodifica con `yaml.Decoder.KnownFields(true)` usando el tipo escalar `RawScalar` en `RawTerm.Value` (cuyo `UnmarshalYAML(node *yaml.Node)` exige `yaml.ScalarNode` con tag `!!str`, `!!int` o `!!float`, rechazando `!!null`, `!!bool`, mapas o listas, y preservando `node.Value` literalmente sin desactivar `KnownFields(true)` sobre `RawTerm`), devuelve `Meta` con esos campos poblados y conserva `terms:` como `map[string]RawTerm` sin perder la representación textual original.

- **Dado** un documento sin frontmatter, con YAML malformado, con campos desconocidos en frontmatter, sin `doc_key`/`title`/`doc_type`, o con `doc_key` inválido (ej. mayúsculas, espacios o `../`)
  **Cuando** se invoca `ParseDocument(raw)`
  **Entonces** devuelve error tipado con código `INVALID_FRONTMATTER`, `MISSING_REQUIRED_METADATA` o `INVALID_DOC_KEY`.

**RF-3 — Gramática estricta sobre `yuin/goldmark`.**

- **Dado** un documento con encabezados ATX de nivel superior (`#`..`######`) no vacíos que incluyen `{#clause-id}` único por documento y acorde a `^[a-z0-9][a-z0-9_-]*$`, tablas GFM y bloques de código fenced que contienen `#` (así como un documento válido con 0 cláusulas y solo preámbulo)
  **Cuando** se invoca `ParseDocument(raw)`
  **Entonces** parsea todas las cláusulas sin error (o devuelve `Clauses` vacío si no hay encabezados), ignora los `#` dentro de bloques de código y conserva las tablas GFM dentro del cuerpo de su cláusula.

- **Dado** un documento con alguno de estos defectos: encabezado sin `{#id}`, ID inválido, encabezado vacío o sin texto visible tras quitar ordinal (`## {#id}` / `## 1. {#id}`), ID duplicado en el mismo documento, encabezado setext (`===`/`---`), encabezado dentro de lista o blockquote, HTML crudo (bloque, comentario `<!-- ... -->` o inline) o enlace Markdown con esquema peligroso (`javascript:`, `data:`, `vbscript:`)
  **Cuando** se invoca `ParseDocument(raw)`
  **Entonces** rechaza el documento devolviendo el código de error estable correspondiente: `MISSING_CLAUSE_ID`, `INVALID_CLAUSE_ID`, `EMPTY_HEADING`, `DUPLICATE_CLAUSE_ID`, `SETEXT_HEADING_FORBIDDEN`, `NESTED_HEADING_FORBIDDEN`, `RAW_HTML_FORBIDDEN` o `UNSAFE_LINK_SCHEME`.

**RF-4 — Preámbulo opcional y cuerpo padre excluyendo subcláusulas hijas.**

- **Dado** un documento con texto antes del primer encabezado y una cláusula padre (`## 4.`) seguida de texto propio y una subcláusula hija (`### 4.1`)
  **Cuando** se modifica únicamente el texto de la subcláusula hija y se vuelve a invocar `ParseDocument`
  **Entonces** el texto inicial queda expuesto en `Document.Preamble`, el `NormalizedBody` de la cláusula padre contiene solo su texto propio hasta el encabezado de la hija y permanece **idéntico** antes y después del cambio en la hija.

**RF-5 — Normalización estricta de numeración ordinal en títulos (`StripOrdinalPrefix`).**

- **Dado** dos encabezados `## 4. Limitación de responsabilidad {#limitacion-responsabilidad}` y `## 7. Limitación de responsabilidad {#limitacion-responsabilidad}`, y dos encabezados con cardinales sustantivos `## 30 días de preaviso {#preaviso}` y `## 2026 Anexo de Tarifas {#anexo}`
  **Cuando** se parsean los documentos
  **Entonces** `StripOrdinalPrefix` elimina únicamente ordinales estructurales con puntuador explícito (`^\d+(?:\.\d+)+(?:\.|\))?\s+` o `^\d+[.)]\s+`), igualando `4.` y `7.` a `"Limitación de responsabilidad"` mientras preserva intactos `"30 días de preaviso"` y `"2026 Anexo de Tarifas"` (evitando colisiones de hash entre cantidades distintas), y conserva siempre `RawHeading`.

**RF-6 — Referencias cruzadas (incluyendo `#preambulo`) y detección determinística de referencias colgantes.**

- **Dado** un documento con preámbulo no vacío que enlaza `[Definiciones](#definiciones)`, una cláusula que contiene `[Tabla clave](#tabla-terminos-clave)`, `[Preámbulo](#preambulo)`, un enlace dentro de código inline `` `[Falso](#no-existe)` `` y un enlace externo `[Common Paper](https://commonpaper.com)`
  **Cuando** se invocan `ParseDocument` y `CheckDanglingRefs`
  **Entonces** los enlaces internos del preámbulo se registran en `Document.PreambleLinks` y los de cada cláusula (incluyendo texto formateado, tablas GFM o enlaces dentro del encabezado de la cláusula) en `Clause.Links` (ignorando código inline y enlaces externos); `#preambulo` es un destino válido solo si `Document.Preamble != ""`; y cualquier destino inexistente produce un `DanglingRef{Code: "DANGLING_CLAUSE_REFERENCE", FromClauseID, TargetID}` (usando `"preambulo"` como `FromClauseID` si nace en el preámbulo).

**RF-7 — Formateador determinístico de identificadores (`FormatIDs`).**

- **Dado** un documento con frontmatter YAML (incluyendo comentarios `#`), bloques de código fenced (` ``` ` / `~~~`), encabezados ATX sin `{#id}` (incluyendo tildes, `ñ`, títulos repetidos y títulos solo con símbolos como `## 1. ???`) y otros encabezados que ya tienen `{#id-existente}` (incluso `{#mi-titulo-2}` más abajo en el archivo)
  **Cuando** se invoca `FormatIDs(raw)`
  **Entonces** aplica `Normalize`, omite frontmatter y bloques fenced, genera slugs en minúsculas ASCII (`a-z0-9-`, normalizando tildes y `ñ` → `n`, usando fallback `"clausula"` si no quedan alfanuméricos y desambiguando colisiones contra **todos** los IDs existentes y generados con `-2`, `-3`, ...), **nunca modifica** ningún `{#id-existente}`, devuelve `INVALID_FRONTMATTER` si el frontmatter está mal delimitado y cumple idempotencia (`FormatIDs(FormatIDs(x)) == FormatIDs(x)`).

**RF-8 — Propiedades algebraicas (`rapid`) y fuzzing sin pánicos.**

- **Dado** generadores de propiedades `pgregory.net/rapid` y un corpus seed para `FuzzParseDocument`
  **Cuando** se ejecutan `go test -race ./internal/domain/clause/...` y un ciclo corto de fuzzing
  **Entonces** se cumplen: (1) idempotencia de `Normalize`, (2) paridad BOM/CRLF/NFD vs. NFC/LF, (3) idempotencia y preservación de IDs existentes en `FormatIDs`, y (4) `ParseDocument` nunca entra en *panic* ante bytes arbitrarios.

## 4. Reglas de negocio

- El alcance de unicidad de `clause_id` es el documento `(doc_key, clause_id)` (`ADR-0002`).
- **Jerarquía de encabezados:** se permiten documentos que inicien en cualquier nivel ATX (`#`..`######`, p. ej. `##`) y saltos de nivel (p. ej. `##` → `####`). El `ParentID` de cada cláusula es siempre el encabezado precedente más cercano con `Level` estrictamente menor (`""` si no existe); en `SPEC-04`, `RenderDocument` ajustará subárboles reubicados por delta relativo de nivel (fallando con `MAX_HEADING_DEPTH_EXCEEDED` si algún nodo supera nivel 6).
- `goldmark.Markdown` debe instanciarse una sola vez a nivel de paquete (hallazgo de rendimiento en `spike/`).
- El paquete `internal/domain/clause` no importa paquetes de infraestructura, red, BD, filesystem ni CLI (`depguard`).
- Los códigos de error siguen exactamente el catálogo de [`docs/ARQUITECTURA.md`](../ARQUITECTURA.md) §7.

## 5. Contrato de API / Interfaces

Paquete Go `internal/domain/clause`:

```go
type RawScalar string // UnmarshalYAML exige yaml.ScalarNode (!!str/!!int/!!float, rechaza !!null/!!bool) preservando node.Value literal

type RawTerm struct {
    Value RawScalar `yaml:"value"`
    Unit  string    `yaml:"unit"`
}

type Frontmatter struct {
    DocKey  string             `yaml:"doc_key"`
    Title   string             `yaml:"title"`
    DocType string             `yaml:"doc_type"`
    Terms   map[string]RawTerm `yaml:"terms"`
}

type Clause struct {
    ID                string
    Level             int
    ParentID          string
    Position          int // índice 0-based entre hermanas
    RawHeading        string
    NormalizedHeading string
    NormalizedBody    string
    Links             []string // IDs internos referenciados (#target)
}

type Document struct {
    Meta          Frontmatter
    Preamble      string
    PreambleLinks []string // IDs internos referenciados desde el preámbulo
    Clauses       []Clause
    ByID          map[string]int
}

type DanglingRef struct {
    Code         string // "DANGLING_CLAUSE_REFERENCE"
    FromClauseID string // clause_id o "preambulo"
    TargetID     string
}

func Normalize(raw []byte) []byte
func StripOrdinalPrefix(heading string) string
func ParseDocument(raw []byte) (*Document, error)
func CheckDanglingRefs(doc *Document) []DanglingRef
func FormatIDs(raw []byte) ([]byte, error)
```

Errores tipados (`*ParseError` compatible con `errors.Is`/`errors.As`, campo `Code` en `UPPER_SNAKE_CASE`): `INVALID_FRONTMATTER`, `MISSING_REQUIRED_METADATA`, `INVALID_DOC_KEY`, `MISSING_CLAUSE_ID`, `INVALID_CLAUSE_ID`, `EMPTY_HEADING`, `DUPLICATE_CLAUSE_ID`, `SETEXT_HEADING_FORBIDDEN`, `NESTED_HEADING_FORBIDDEN`, `RAW_HTML_FORBIDDEN`, `UNSAFE_LINK_SCHEME`.

## 6. Modelo de datos

No aplica — dominio puro en memoria (la persistencia en PostgreSQL inicia en `SPEC-06`).

## 7. Interfaz

No aplica — paquete Go puro consumido por `SPEC-03..05` (CLI) y `SPEC-08` (`POST /parse`, `POST /format`).

## 8. Seguridad y privacidad

- Prohibido HTML crudo (bloque, comentarios o inline) y esquemas peligrosos (`javascript:`, `data:`, `vbscript:`) en enlaces Markdown, reduciendo superficie de inyección/XSS antes de cualquier renderizado futuro en `web/`.
- Ninguna función lee archivos, red ni variables de entorno (`depguard`).
- `FuzzParseDocument` verifica que entradas malformadas no provoquen *panics* ni desbordamientos de índice en extracción por rangos de bytes.

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria | `RF-1: Normalize elimina BOM, convierte CRLF/CR a LF, aplica NFC y recorta espacios finales` |
| RF-2 | Unitaria | `RF-2: ParseDocument valida frontmatter YAML estricto (KnownFields, EOF, doc_key y terms)` |
| RF-3 | Unitaria | `RF-3: ParseDocument exige ATX no vacio con {#id} unico y rechaza setext, anidados, HTML crudo y esquemas peligrosos` |
| RF-4 | Unitaria | `RF-4: Preambulo separado y edicion de hija no altera NormalizedBody del padre` |
| RF-5 | Unitaria | `RF-5: StripOrdinalPrefix iguala ordinales con puntuador sin alterar cardinales como 30 dias` |
| RF-6 | Unitaria | `RF-6: CheckDanglingRefs valida referencias desde clausulas y preambulo (incluyendo #preambulo) e ignora codigo/externos` |
| RF-7 | Unitaria | `RF-7: FormatIDs normaliza, omite frontmatter/fenced, evita colisiones globales, preserva IDs y es idempotente` |
| RF-8 | Property (`rapid`) + Fuzz | `RF-8: Propiedades rapid de Normalize/FormatIDs y FuzzParseDocument sin panicos` |

## 10. Fuera de alcance y decisiones diferidas

- Hashing `lexdag-*-v1`, normalización de unidades de `terms:` y `.lexdag/rules.yaml` → `SPEC-03`.
- Re-escritura/normalización de listas o énfasis CommonMark (p. ej., `*` vs. `-`) → diferida fuera de v1 (decisión de simplicidad en `ADR-0002`).
- Validación de referencias cruzadas entre *distintos* documentos (`otro-doc.md#id`) → diferida a v1.1.

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-19 | Creación en estado `En revisión` | Bootstrap SDD (`SPEC-02`) respaldado por `spike/` |
| 2026-12-19 | Ajustes de auditoría (`StripOrdinalPrefix` seguro ante cardinales, `INVALID_DOC_KEY`, `KnownFields`, `EMPTY_HEADING`, `UNSAFE_LINK_SCHEME`, `PreambleLinks` y `#preambulo`, bordes de `FormatIDs`) | Correcciones previas a aprobación humana |
| 2026-12-19 | Saneamiento estructural: corrección de mención de `FormatIDs` respecto al spike, `UnmarshalYAML` estricto para `RawTerm.Value`, regla explícita de saltos de nivel en encabezados y alineación de referencias a `CONTEXT.md` | Auditoría integral previa a aprobación humana |
| 2026-12-19 | Micro-ajustes finales (`RawScalar` en `RawTerm.Value` para preservar `KnownFields(true)` y precisión de atribución de enlaces en formato anidado/tablas/encabezados) y cambio de estado a `Aprobada` | Aprobación del líder humano |
| 2026-12-19 | Implementación completa de `internal/domain/clause` (`ENG-020..023`: `Normalize`, `StripOrdinalPrefix`, `ParseDocument`, `CheckDanglingRefs`, `FormatIDs`, `rawFrontmatter`/`rawTermInput` para rechazar `null` preservando `KnownFields(true)`, TDD `RF-1..RF-7`, `rapid` y `FuzzParseDocument` con 242k execs) verificada con `just ci` | Cierre de implementación (`Implementada`; pasa a `Verificada` tras CI en GitHub) |
