# SPEC-03 — `terms:` Tipado Exacto, Reglas Interdocumento, Hashing `v1` y Firmas Ed25519

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 3 — Hito `v0.1` (`terms:` Tipado Exacto, Hashing `v1` y Firmas Ed25519) |
| Tareas | ENG-030, ENG-031, ENG-032, ENG-033 |
| Referencias | `.agents/CONTEXT.md` §2.1, §4, §9 (`D-06`, `D-08`), §10 (`P-2`), §11 · `GLOSSARY.md` · `docs/ARQUITECTURA.md` §2, §7 · `ADR-0001` · `ADR-0002` · `SPEC-02` |
| Aprobada por / fecha | Sebastián Tunjuelo / 2026-12-20 |

## 1. Contexto y objetivo

Una vez que `internal/domain/clause` (`SPEC-02`) normaliza y parsea cada documento canónico preservando `terms:` en crudo (`RawScalar`), `lexdag` necesita el motor determinístico de integridad y comparación cuantitativa en el paquete puro `internal/domain/dag`: normalización exacta de términos de portada sin punto flotante, evaluación de reglas interdocumento (`.lexdag/rules.yaml`), hashing canónico versionado `lexdag-*-v1` (corrigiendo la omisión de `level` detectada en el spike) y firmas/verificación `crypto/ed25519` con `key_id` y protección anti-*backdating*.

Esta especificación cubre el núcleo criptográfico y cuantitativo del hito `v0.1` (`ADR-0001`, `.agents/CONTEXT.md` `D-06` y `D-08`) sin introducir aún diff/merge (`SPEC-04`), comandos CLI (`SPEC-05`) ni persistencia en PostgreSQL (`SPEC-06`).

## 2. Alcance

- **Incluye:**
  - Normalización y comparación exacta de `terms:` (`ParseTerm`, `NormalizeTerms`, `CompareTerms`) sobre aritmética exacta (`math/big`, sin `float64`), separando duración exacta (`seconds`/`minutes`/`hours`/`days`), duración calendario (`months`/`years` con `1 year = 12 months`), dinero en unidades menores + código ISO-4217 y porcentaje decimal exacto.
  - Parseo estricto (`KnownFields(true)`), hashing canónico (`HashRulesV1`) y evaluación determinística (`EvaluateRules`) de reglas interdocumento `.lexdag/rules.yaml` con operadores `=`, `<=` y `>=`.
  - Hashing canónico binario `v1` con prefijos de longitud `uint64` big-endian y separación de dominio: `HashPreambleV1`, `HashClauseV1`, `HashDocV1` (incluyendo `level`), `HashTreeV1` y `HashCommit` / `HashCommitV1`.
  - Gestión criptográfica pura Ed25519: `KeyID`, `GenerateKeyPair`, `SignCommit` y `VerifyCommit` (despachador por versión `v*` + modo en vivo vs. histórico con `revoked_at` y `server_received_at`).
  - Pruebas unitarias por `RF-n`, propiedades algebraicas `pgregory.net/rapid` y fuzzing (`FuzzParseTerm`, `FuzzParseRules`).
- **No incluye (y dónde se cubre):**
  - Diff ortogonal LIS $O(n \log n)$, LCA defensivo, 3-way merge y `RenderDocument` → `SPEC-04`.
  - Comandos CLI `lexdag check`, `lexdag keygen`, `lexdag verify` y lectura/escritura de archivos o keychain del SO → `SPEC-05` / `SPEC-11`.
  - Persistencia de `user_keys`/`server_keys`, registro de `server_received_at` en servidor y firma de `audit_logs` → `SPEC-06` y `SPEC-08`.
  - Anclaje externo de `HEAD` (timestamping/blockchain) → fuera de alcance en v1 (`.agents/CONTEXT.md` §2.4).

## 3. Requisitos funcionales

**RF-1 — Normalización y comparación exacta de términos de portada (`terms:`).**

- **Dado** términos crudos `clause.RawTerm` con valores decimales exactos en las dimensiones admitidas: duración exacta (`seconds`, `minutes`, `hours`, `days` y sus singulares), duración calendario (`months`, `years` y sus singulares), dinero en monedas ISO-4217 del catálogo v1 (`USD`, `EUR`, `GBP`, `CAD`, `MXN`, `COP`, `BRL`, `PEN`, `ARS`, `CHF`, `AUD` con 2 decimales; `CLP`, `JPY`, `KRW` con 0 decimales) y porcentaje (`percent`)
  **Cuando** se invocan `ParseTerm`, `NormalizeTerms` y `CompareTerms`
  **Entonces** se convierten sin `float64` ni pérdida de precisión a su unidad canónica (`seconds` para duración exacta, `months` con `1 year = 12 months` para calendario, unidades menores enteras + código ISO-4217 para dinero, y decimal canónico sin ceros sobrantes para `percent`), de modo que `24 hours == 1 days`, `1 years == 12 months`, `"99.9"` == `"99.90"` (`percent`) y `"100.5"` == `"100.50"` (`USD`).

- **Dado** un término con valor vacío, no numérico, en notación científica (`1e5`), `NaN`/`Inf`, duración negativa, precisión más fina que la unidad menor de su moneda (p. ej. `10.123 USD`), unidad desconocida, o una comparación entre dimensiones incompatibles (`days` vs. `months`/`years`, `USD` vs. `EUR`, `percent` vs. `days`)
  **Cuando** se invocan `ParseTerm` o `CompareTerms`
  **Entonces** devuelve un error tipado `*DomainError` con código `UNSUPPORTED_TERM_UNIT`.

**RF-2 — Parseo estricto, hashing y evaluación de reglas interdocumento (`.lexdag/rules.yaml`).**

- **Dado** un archivo `.lexdag/rules.yaml` válido en memoria (`version: 1` y una lista `rules` con `id` único acorde a `^[a-z0-9][a-z0-9_-]*$`, `left`/`right` con `doc_key` válido y `term` no vacío, `op` en `{"=", "<=", ">="}` y `message` opcional) junto con los documentos parseados de un repositorio contractual
  **Cuando** se invocan `ParseRules(raw)`, `HashRulesV1(rs)` y `EvaluateRules(rs, docs)`
  **Entonces** `ParseRules` decodifica con `yaml.Decoder.KnownFields(true)`, `HashRulesV1` produce un SHA-256 hex determinístico independiente del orden de declaración de las reglas en el YAML (ordenadas por `id` con prefijos de longitud y etiqueta `lexdag-rules-v1`), y `EvaluateRules` devuelve `0` hallazgos si todas las comparaciones exactas se cumplen o un `RuleFinding` con `Severity: "critical"` por cada regla violada, documento/término ausente o dimensión incompatible.

- **Dado** un `.lexdag/rules.yaml` con YAML malformado, `version != 1`, campos desconocidos, `id` duplicado o inválido, `doc_key` inválido u operador fuera de `{"=", "<=", ">="}`
  **Cuando** se invoca `ParseRules(raw)`
  **Entonces** rechaza la entrada con `*DomainError` de código `INVALID_RULES_FILE`.

**RF-3 — Hashing canónico `v1` de preámbulo, cláusula y documento (`HashPreambleV1`, `HashClauseV1`, `HashDocV1`).**

- **Dado** un `*clause.Document` válido (con preámbulo opcional, `terms:` y cláusulas) y una copia donde únicamente cambia la numeración ordinal del encabezado (`## 4. Limitación` → `## 7. Limitación`) o el orden de las claves de `terms:` en el YAML
  **Cuando** se invocan `HashPreambleV1`, `HashClauseV1` y `HashDocV1`
  **Entonces** toda codificación usa etiqueta de dominio (`lexdag-preamble-v1`, `lexdag-clause-v1`, `lexdag-doc-v1`) y prefijos `uint64` big-endian sin ambigüedad de concatenación; renumerar un ordinal preserva exactamente `clause_hash`; `doc_tree_hash` es idéntico ante distinto orden de `terms:` o representaciones equivalentes (`1 years` vs. `12 months`, `99.9` vs. `99.90`); y cambiar el `Level` de una cláusula (`##` → `###`), su `Position`, su `ParentID`, un cardinal del título (`30 días` → `60 días`) o el `Preamble` cambia obligatoriamente `doc_tree_hash`.

- **Dado** un `*clause.Document` cuyo `terms:` contiene una unidad o valor inválido
  **Cuando** se invoca `HashDocV1(doc)`
  **Entonces** devuelve `*DomainError` con código `UNSUPPORTED_TERM_UNIT`.

**RF-4 — Hashing canónico `v1` de árbol de repositorio y confirmación (`HashTreeV1`, `HashCommit`).**

- **Dado** una lista de entradas `(doc_key, doc_tree_hash)` (en cualquier orden), un `rules_hash` opcional y un `CommitPayload` versión `"v1"` con `RepoTreeHash`, `ParentHashes` (en cualquier orden), `AuthorID`, `TimestampRFC3339UTC`, `Message` y `GateAttestationHash` opcional
  **Cuando** se invocan `HashTreeV1(entries, rulesHash)` y `HashCommit(payload)`
  **Entonces** ordenan determinísticamente `entries` por `doc_key` y `ParentHashes` lexicográficamente sin mutar los slices de entrada, aplican separación de dominio (`lexdag-tree-v1`, `lexdag-commit-v1`) con prefijos `uint64` big-endian y devuelven SHA-256 hex en minúsculas de 64 caracteres; rechazan `doc_key` duplicados/inválidos, padres duplicados, `TimestampRFC3339UTC` que no esté en formato RFC 3339 UTC (`Z`) o versiones desconocidas.

**RF-5 — Generación de claves Ed25519, `key_id` y firma de confirmaciones (`GenerateKeyPair`, `KeyID`, `SignCommit`).**

- **Dado** una fuente aleatoria `io.Reader` (o `nil`, que usa `crypto/rand.Reader`) y un `CommitPayload` versión `"v1"` válido
  **Cuando** se invocan `GenerateKeyPair`, `KeyID(pub)` y `SignCommit(payload, priv)`
  **Entonces** `KeyID` calcula un identificador determinístico SHA-256 hex con separación de dominio (`lexdag-key-v1`) sobre la clave pública de 32 bytes, y `SignCommit` calcula `CommitHash`, firma el mensaje separado por dominio (`lexdag-sig-v1` + `CommitHash`) con `crypto/ed25519` y devuelve un `SignedCommit` con `CommitHash`, `KeyID` y `SignatureHex` (128 caracteres hexadecimales).

**RF-6 — Verificación criptográfica versionada `v*`, revocación y protección anti-*backdating* (`VerifyCommit`).**

- **Dado** un `SignedCommit` firmado con `SignCommit`, su `KeyRecord{KeyID, PublicKey, RevokedAt}` y `VerifyOptions{Mode, ServerReceivedAt}`
  **Cuando** se invoca `VerifyCommit(sc, key, opts)`
  **Entonces**:
  1. Despacha el recálculo según `sc.Payload.Version` (soportando `"v1"` de forma permanente y rechazando versiones no reconocidas con `INVALID_SIGNATURE`).
  2. Aprueba si la clave no está revocada, `CommitHash` coincide con el recomputado y la firma Ed25519 es válida.
  3. Rechaza con `*DomainError{Code: "INVALID_SIGNATURE"}` ante cualquier alteración de `Payload`, `CommitHash`, `KeyID`, `SignatureHex`, clave pública incorrecta o versión desconocida.
  4. En modo `VerifyModeLive`, rechaza siempre con `INVALID_SIGNATURE` cualquier clave con `RevokedAt != nil`.
  5. En modo `VerifyModeHistorical` con `RevokedAt != nil`, aprueba únicamente si `opts.ServerReceivedAt != nil && opts.ServerReceivedAt.Before(*key.RevokedAt)` (estricto `<`), ignorando el `TimestampRFC3339UTC` autodeclarado por el cliente para impedir *backdating*; si `ServerReceivedAt == nil` o `>= RevokedAt`, falla cerrado con `INVALID_SIGNATURE`.

**RF-7 — Propiedades algebraicas (`rapid`) y fuzzing sin pánicos.**

- **Dado** generadores de propiedades `pgregory.net/rapid` y un corpus seed para `FuzzParseTerm` y `FuzzParseRules`
  **Cuando** se ejecutan `go test -race ./internal/domain/dag/...` y un ciclo corto de fuzzing
  **Entonces** se verifican: (1) invarianza de orden en `HashDocV1`/`HashTreeV1`/`HashCommit`, (2) no colisión ante fronteras de prefijo de longitud (`("ab","c")` vs. `("a","bc")`), (3) equivalencia exacta de unidades y separación `days` vs. `months`/`years`, (4) round-trip de `SignCommit`/`VerifyCommit` y rechazo ante manipulación de 1 bit, y (5) ausencia total de *panics* en `FuzzParseTerm` y `FuzzParseRules`.

## 4. Reglas de negocio

- **Cero `float64` en aritmética de términos:** todos los valores de `terms:` se representan y comparan con aritmética exacta (`*big.Rat` / `*big.Int`), nunca flotantes binarios.
- **Separación estricta de dimensiones:** `duration_exact` (`seconds`/`minutes`/`hours`/`days`), `duration_calendar` (`months`/`years`), `money:<ISO-4217>` y `percent` nunca se convierten entre sí.
- **Preámbulo vacío vs. presente:** cuando `doc.Preamble == ""`, `DocHashResult.PreambleHash` es `""` (codificado con longitud `0` en `lexdag-doc-v1`); cuando `doc.Preamble != ""`, es `HashPreambleV1(doc.Preamble)`.
- **Versionado permanente `v*`:** `HashCommit` y `VerifyCommit` despachan explícitamente por `Version` (`"v1"`), garantizando que una futura versión `"v2"` nunca invalide confirmaciones históricas `"v1"` (`ADR-0001`).
- **Pureza del dominio:** `internal/domain/dag` no importa `os`, `io/fs`, `net`, `database/sql` ni CLI (`depguard`). La lectura de `.lexdag/rules.yaml` desde disco corresponde al CLI (`SPEC-05`) o al servidor (`SPEC-08`), que pasan `[]byte` al dominio.
- **Reglas de severidad:** las violaciones de `EvaluateRules` emiten siempre `Severity: "critical"` (`.agents/CONTEXT.md` `D-13`).

## 5. Contrato de API / Interfaces

Paquete Go `internal/domain/dag`:

```go
const (
	HashVersionV1 = "v1"

	ErrCodeUnsupportedTermUnit = "UNSUPPORTED_TERM_UNIT"
	ErrCodeInvalidRulesFile    = "INVALID_RULES_FILE"
	ErrCodeInvalidSignature    = "INVALID_SIGNATURE"
	ErrCodeInvalidDocKey       = "INVALID_DOC_KEY"
)

type DomainError struct {
	Code    string
	Message string
	Cause   error
}
// Implementa Error(), Unwrap() y Is(target error) bool por Code.

type TermDimension string

const (
	DimDurationExact    TermDimension = "duration_exact"
	DimDurationCalendar TermDimension = "duration_calendar"
	DimMoney            TermDimension = "money"
	DimPercent          TermDimension = "percent"
)

type CanonicalTerm struct {
	Dimension      TermDimension
	Currency       string // ISO-4217 solo si Dimension == DimMoney
	CanonicalUnit  string // "seconds" | "months" | "<ISO-4217>:minor" | "percent"
	CanonicalValue string // decimal exacto normalizado o entero de unidades menores
	exact          *big.Rat
}

type RuleRef struct {
	DocKey string `yaml:"doc_key"`
	Term   string `yaml:"term"`
}

type Rule struct {
	ID      string  `yaml:"id"`
	Left    RuleRef `yaml:"left"`
	Op      string  `yaml:"op"` // "=", "<=", ">="
	Right   RuleRef `yaml:"right"`
	Message string  `yaml:"message"`
}

type RuleSet struct {
	Version int    `yaml:"version"`
	Rules   []Rule `yaml:"rules"`
}

type RuleFinding struct {
	RuleID   string
	Severity string // "critical"
	Code     string // "TERM_RULE_VIOLATION" | "UNSUPPORTED_TERM_UNIT"
	Message  string
}

type DocHashResult struct {
	DocTreeHash  string
	PreambleHash string
	ClauseHashes map[string]string
	Terms        map[string]CanonicalTerm
}

type TreeEntry struct {
	DocKey      string
	DocTreeHash string
}

type CommitPayload struct {
	Version             string   // "v1"
	RepoTreeHash        string
	ParentHashes        []string
	AuthorID            string   // UUID opaco (sin PII)
	TimestampRFC3339UTC string   // RFC 3339 UTC con sufijo Z
	Message             string
	GateAttestationHash string   // vacío fuera de commits de fusión
}

type KeyPair struct {
	KeyID      string
	PublicKey  ed25519.PublicKey
	PrivateKey ed25519.PrivateKey
}

type KeyRecord struct {
	KeyID     string
	PublicKey ed25519.PublicKey
	RevokedAt *time.Time
}

type SignedCommit struct {
	Payload      CommitPayload
	CommitHash   string
	KeyID        string
	SignatureHex string
}

type VerifyMode int

const (
	VerifyModeLive VerifyMode = iota
	VerifyModeHistorical
)

type VerifyOptions struct {
	Mode             VerifyMode
	ServerReceivedAt *time.Time
}

func ParseTerm(raw clause.RawTerm) (CanonicalTerm, error)
func NormalizeTerms(raw map[string]clause.RawTerm) (map[string]CanonicalTerm, error)
func CompareTerms(a, b CanonicalTerm) (int, error)

func ParseRules(raw []byte) (RuleSet, error)
func HashRulesV1(rs RuleSet) string
func EvaluateRules(rs RuleSet, docs map[string]*clause.Document) []RuleFinding

func HashPreambleV1(preamble string) string
func HashClauseV1(clauseID, normalizedHeading, normalizedBody string) string
func HashDocV1(doc *clause.Document) (DocHashResult, error)
func HashTreeV1(entries []TreeEntry, rulesHash string) (string, error)
func HashCommitV1(payload CommitPayload) (string, error)
func HashCommit(payload CommitPayload) (string, error)

func KeyID(pub ed25519.PublicKey) (string, error)
func GenerateKeyPair(randReader io.Reader) (KeyPair, error)
func SignCommit(payload CommitPayload, priv ed25519.PrivateKey) (SignedCommit, error)
func VerifyCommit(sc SignedCommit, key KeyRecord, opts VerifyOptions) error
```

## 6. Modelo de datos

No aplica — dominio puro en memoria (la persistencia de `commits`, `commit_documents`, `user_keys` y `server_keys` inicia en `SPEC-06` y `SPEC-08`).

## 7. Interfaz

No aplica — paquete Go puro consumido por `SPEC-04` (diff/merge), `SPEC-05` (CLI `check`, `keygen`, `verify`) y `SPEC-08`/`SPEC-10` (servidor).

## 8. Seguridad y privacidad

- **Separación criptográfica de dominio:** cada algoritmo antepone su etiqueta fija (`lexdag-preamble-v1`, `lexdag-clause-v1`, `lexdag-doc-v1`, `lexdag-rules-v1`, `lexdag-tree-v1`, `lexdag-commit-v1`, `lexdag-key-v1`, `lexdag-sig-v1`), evitando reutilización de firmas o colisiones entre tipos de objeto.
- **Anti-*backdating* (`P-2` / `ADR-0001`):** `VerifyCommit` nunca confía en el `TimestampRFC3339UTC` autodeclarado por el cliente para evaluar revocación; en `VerifyModeLive` rechaza toda clave revocada y en `VerifyModeHistorical` exige `ServerReceivedAt < RevokedAt` (*fail-closed* si falta `ServerReceivedAt`).
- **Privacidad y secretos:** `AuthorID` es un identificador opaco (UUID); el paquete nunca registra claves privadas ni escribe archivos en disco (`depguard`).

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria | `RF-1: ParseTerm y CompareTerms normalizan unidades exactas y rechazan incompatibles o invalidas` |
| RF-2 | Unitaria | `RF-2: ParseRules, HashRulesV1 y EvaluateRules validan YAML estricto, hashean determinísticamente y detectan violaciones` |
| RF-3 | Unitaria | `RF-3: HashPreambleV1, HashClauseV1 y HashDocV1 excluyen ordinales, incluyen level y normalizan terms` |
| RF-4 | Unitaria | `RF-4: HashTreeV1 y HashCommit ordenan entradas y padres determinísticamente y validan formato UTC` |
| RF-5 | Unitaria | `RF-5: GenerateKeyPair, KeyID y SignCommit generan identificadores y firmas Ed25519 con separacion de dominio` |
| RF-6 | Unitaria | `RF-6: VerifyCommit despacha por version, detecta manipulacion y aplica politica anti-backdating con revoked_at` |
| RF-7 | Property (`rapid`) + Fuzz | `RF-7: Propiedades rapid de hashing/unidades/firmas y fuzzing de ParseTerm y ParseRules sin panicos` |

## 10. Fuera de alcance y decisiones diferidas

- Firma Ed25519 de `audit_logs` y rotación en tabla `server_keys` → `SPEC-06` y `SPEC-08` (cierre formal de `P-2`).
- Formato en disco de claves privadas CLI (PEM cifrado / keychain del SO) → `SPEC-05` y `SPEC-11`.
- Evaluación de reglas con expresiones aritméticas compuestas (`a + b <= c`) → diferida fuera de v1 (v1 cubre operadores `=`, `<=`, `>=` según `.agents/CONTEXT.md` `D-08`).

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-19 | Creación en estado `En revisión` | Tarea `SPEC-03` del taskboard (`v0.1` — Etapa 3) |
| 2026-12-20 | Aprobación humana (`INVALID_RULES_FILE` añadido a `docs/ARQUITECTURA.md` §7 y catálogo ISO-4217 v1 confirmado) y cambio de estado a `Aprobada` | Aprobación del líder humano |
| 2026-12-20 | Implementación completa de `internal/domain/dag` (`ENG-030..033`: `errors.go`, `terms.go`, `rules.go`, `hash.go`, `crypto.go`, TDD `RF-1..RF-6`, `rapid` y fuzzing `FuzzParseTerm` 287k execs / `FuzzParseRules` 212k execs sin crashes) verificada con `check-spec`, `golangci-lint` (0 issues) y `go test -race ./...` | Cierre de implementación (`Implementada`; `govulncheck` pendiente por entorno sin red) |
| 2026-12-20 | Endurecimiento tras revisión (`VerifyCommit` rechaza `time.Time{}` zero-value en `ServerReceivedAt`/`RevokedAt`; `HashDocV1` valida `Clause.ID` no vacío/único y `Level`/`Position >= 0`; tests ampliados para `>=`, `leftDoc == nil`, `right` término ausente, `UNSUPPORTED_TERM_UNIT` en `EvaluateRules`, `DomainError.Unwrap()` y `VerifyMode` inválido) y verificación completa con `just ci` (incl. `govulncheck`) | Endurecimiento y verificación integral sin pendientes |
| 2026-12-28 | Corrección ISO-4217: `CLP` pasa de 2 a 0 decimales en el catálogo v1 (`AUD-20`) | Remediación de auditoría v1 (Sesión 4), decisión humana §2.2 confirmada |
