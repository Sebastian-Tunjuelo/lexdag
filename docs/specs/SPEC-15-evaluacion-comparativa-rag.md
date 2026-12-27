# SPEC-15 — Suite de Evaluación Comparativa RAG (*Full-Context Baseline* vs. FTS vs. Vector vs. RRF)

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 15 — Hito `v0.3` (Evaluación Comparativa RAG) |
| Tareas | ENG-150, ENG-151, ENG-152, ENG-153 |
| Referencias | `.agents/CONTEXT.md` §2.3, §2.4, §4, §6, §8, §9 (`D-02`, `D-11`, `D-13`), §11 · `GLOSSARY.md` · `NOTICE` · `SECURITY.md` · `docs/ARQUITECTURA.md` §2, §3, §6 · `ADR-0004` · `ADR-0006` · `SPEC-14` |
| Aprobada por / fecha | Líder humano / 2026-12-27 |

## 1. Contexto y objetivo

Tras implementar el motor RAG híbrido (`pgvector` exacto 768d + FTS `public.spanish_unaccent` + RRF `k = 60` + validación normalizada anti-*prompt injection*) en `SPEC-14`, `lexdag` necesita evidencia empírica reproducible que responda una pregunta de ingeniería honesta (`.agents/CONTEXT.md` §8 y `D-13`): **¿cuándo aporta valor real la recuperación híbrida (RRF) frente a enviar todo el repositorio en la ventana de contexto (*Full-Context baseline*) o usar únicamente búsqueda léxica (FTS) o vectorial (Vector)?**

El objetivo de `SPEC-15` es construir una **suite de evaluación comparativa RAG determinística, reproducible y fiel a producción** en `internal/rag/eval` y `lexdagd eval-rag`:

1. **Dataset contractual evaluativo en español bajo licencia CC BY 4.0 (`datasets/eval-rag/`):** contradicciones sembradas (léxicas, semánticas y de obligaciones incompatibles), negativos difíciles (*hard negatives*, incluyendo intentos de *prompt injection* en cláusulas benignas) y separación estricta entre subconjunto de desarrollo (`dev`) y subconjunto retenido (`held_out`), sin PII.
2. **Corpus de estrés reproducible (`20..50` documentos canónicos):** generador determinístico con semilla fija que expande los documentos base CC BY 4.0 a un repositorio de 20–50 documentos válidos para `clause.ParseDocument` con distractores temáticos cercanos, permitiendo medir escalado de calidad, tokens, costo y latencia cuando el contexto crece.
3. **Comparativa sin sesgo de 4 estrategias sobre el código real de producción:** *Full-Context baseline* (`full_context`) vs. `fts` (`public.spanish_unaccent`, 0 llamadas a `Embedder`) vs. `vector` (scan exacto `pgvector` `<=>`) vs. `rrf` (fusión RRF `k = 60`), ejecutadas sobre el mismo recuperador de `internal/rag` bajo `FORCE RLS` en PostgreSQL 17 con repositorios aislados por estrategia para eliminar sesgo de caché.
4. **Métricas estrictamente separadas y reportes auditables:** separar métricas de **recuperación** (`Recall@5`, `Recall@K`, `MRR`, `HitRate@K`, aplicables solo a `fts`/`vector`/`rrf`) de **detección end-to-end** (`Precision`, `Recall`, `F1`, `FPR`, alucinaciones descartadas e invariante `D-13`) y de **eficiencia operativa** (tokens de embeddings y LLM, costo estimado/proyectado en USD y latencias `p50`/`p95`/media e indexación), con salida JSON/Markdown y compuertas opcionales de no-regresión CI.

## 2. Alcance

- **Incluye:**
  - Dataset CC BY 4.0 en `datasets/eval-rag/`: documentos canónicos base (`corpus/*.md`), manifiesto etiquetado `cases.json` (`schema_version: 1`) con splits `dev` (`>= 12` casos) y `held_out` (`>= 8` casos), `datasets/eval-rag/README.md` y actualización de atribución en `NOTICE` si aplica.
  - Generador determinístico de corpus de estrés `eval.BuildStressCorpus` (`20..50` documentos canónicos válidos, por defecto `30`, semilla fija `42`) con distractores temáticos cercanos en español y cero PII.
  - Extracción del recuperador compartido `rag.SnapshotRetriever` en `internal/rag` (reutilizado por `rag.PRAnalyzer` y `internal/rag/eval`) para garantizar paridad exacta 1:1 con el motor de `SPEC-14`.
  - Enriquecimiento determinístico de `DetectionUsage` (`InputTokens`, `OutputTokens`, `Latency`) en `ai.FakeContradictionDetector` (manteniendo `UsageMetadata` real en `ai.GeminiClient`) y envoltorio `eval.CountingEmbedder` para contabilizar llamadas, textos y tokens de embeddings.
  - Paquete `internal/rag/eval`: cargador/validador del dataset, estrategia `full_context` (con particionado transparente por `MaxFullContextRunes` si el corpus excede el presupuesto de entrada), orquestador `Runner` sobre PostgreSQL 17 (`FORCE RLS`, `repo_id` aislado por estrategia), cálculo puro de métricas (verificado con `pgregory.net/rapid`), estimador de costo con tabla de tarifas versionada y configurable, generadores de reporte JSON y Markdown en español y evaluador de umbrales de no-regresión (`EvaluateThresholds`).
  - Subcomando `lexdagd eval-rag` en `cmd/lexdagd/eval_cmd.go` (protegido por guardia *fail-closed* `LEXDAG_ALLOW_EVAL=true` y `postgres.VerifyRoleSafety`), receta portable `just eval-rag` en `justfile` y ejecución de la suite de integración `internal/rag/eval/...` en `just test-integration` y `.github/workflows/ci.yml`.
- **No incluye (y dónde se cubre):**
  - Nuevas tablas SQL, migraciones `goose` o endpoints HTTP públicos → no aplica (la evaluación reutiliza el esquema `0001..0013` existente bajo `FORCE RLS` con `lexdag_app` y corre vía `lexdagd eval-rag` / `go test`).
  - Evaluación mediante *LLM-as-a-Judge* probabilístico o métricas de generación libre (`BLEU`/`ROUGE`) → fuera de alcance en v0.3; `lexdag` evalúa recuperación y detección estructurada verificable contra ground truth determinístico de pares `(doc_key, clause_id)`.
  - Ejecución automática contra Gemini API real en GitHub Actions CI → fuera de CI por costo/cuota y ausencia de secretos en PRs; la suite soporta `--provider gemini` de forma local/manual con `LEXDAG_GEMINI_API_KEY` y usa `--provider fake` en CI.
  - Índices aproximados `HNSW` o `IVFFlat` en `pgvector` → prohibidos en v1 (`.agents/CONTEXT.md` §2.4 y `D-13`).
  - Servidor MCP (`stdio` + `/mcp`) y cierre de `P-3` → `SPEC-16`.
  - Métricas/trazas OpenTelemetry de latencia RAG en producción → `SPEC-17`.
  - Panel de métricas RAG en la UI web React → fuera de v1 (`.agents/CONTEXT.md` §2.3).

## 3. Requisitos funcionales

**RF-1 — Dataset evaluativo CC BY 4.0 (`datasets/eval-rag/`): contradicciones sembradas, negativos difíciles y *split* retenido.**

- **Dado** el directorio `datasets/eval-rag/` con documentos contractuales canónicos en español (`corpus/*.md`) y el manifiesto `cases.json` (`schema_version: 1`)
  **Cuando** `eval.LoadDataset("datasets/eval-rag")` carga y valida el dataset
  **Entonces**:
  1. Todos los documentos de `corpus/*.md` se parsean sin error mediante `clause.ParseDocument` (encabezados ATX con `{#clause-id}`, frontmatter YAML estricto, sin HTML crudo ni referencias colgantes y cero PII), representando al menos 5 documentos contractuales Tech/SaaS (`csa`, `dpa`, `sla`, `nda`, `ai-addendum`).
  2. `cases.json` contiene al menos **20 casos etiquetados** repartidos explícitamente en dos splits disjuntos: `dev` (`>= 12` casos) y `held_out` (`>= 8` casos), sin compartir `id` entre splits.
  3. Ambos splits (`dev` y `held_out`) incluyen: (a) contradicciones sembradas con coincidencia léxica y con reformulación semántica/sinónimos, (b) contradicciones de plazos y de obligaciones incompatibles, y (c) negativos difíciles (*hard negatives* con alto solapamiento léxico pero sin contradicción real), incluyendo en el dataset al menos un caso negativo adversarial con texto de *prompt injection* embebido.
  4. `LoadDataset` rechaza de forma *fail-closed* cualquier archivo con `schema_version != 1`, `id` duplicado, `split` o `category` desconocido, `expected_relevant_clauses` o `expected_contradictions` apuntando a un `(doc_key, clause_id)` inexistente en `corpus`, o un caso negativo (`hard_negative` / `prompt_injection_negative`) que declare `expected_contradictions` no vacío.

**RF-2 — Generador determinístico de corpus de estrés (`20..50` documentos canónicos).**

- **Dado** los documentos base cargados por `eval.LoadDataset`, un conteo objetivo `docCount` y una semilla entera `seed`
  **Cuando** se invoca `eval.BuildStressCorpus(baseDocs, docCount, seed)`
  **Entonces**:
  1. Rechaza con error cualquier `docCount < 20` o `docCount > 50` (cumpliendo el rango `20..50` documentos de `.agents/CONTEXT.md` §8).
  2. Genera exactamente `docCount` documentos canónicos en español (conservando intactos todos los documentos base e incorporando documentos sintéticos derivados de plantillas CC BY 4.0 como anexos regionales, adendas de seguridad, órdenes de servicio y anexos de continuidad) con `doc_key` únicos y al menos `6` cláusulas por documento generado, incluyendo distractores temáticos cercanos (*near-miss distractors*) sobre plazos, confidencialidad, subprocesadores y niveles de servicio.
  3. El 100 % de los documentos generados pasan `clause.ParseDocument` y `clause.CheckDanglingRefs` sin errores y no contienen PII.
  4. Dos invocaciones con los mismos `(baseDocs, docCount, seed)` producen exactamente el mismo conjunto de documentos y hashes `dag.HashDocV1` bit a bit.

**RF-3 — Recuperador compartido `rag.SnapshotRetriever` y contabilización fiel de tokens (`CountingEmbedder` + `DetectionUsage`).**

- **Dado** el motor `internal/rag` de `SPEC-14`, `ai.FakeContradictionDetector`, `ai.GeminiClient` y un pool PostgreSQL 17 bajo `FORCE RLS`
  **Cuando** se prepara un snapshot con `rag.SnapshotRetriever.PrepareSnapshot` y se ejecutan recuperaciones `fts`, `vector` y `hybrid` (RRF `k = 60`), junto con detección de contradicciones
  **Entonces**:
  1. `rag.PRAnalyzer` delega internamente en `rag.SnapshotRetriever` manteniendo todas las pruebas de `SPEC-14` (`RF-1` a `RF-8` en `internal/rag`) en verde sin cambios de comportamiento.
  2. `PrepareSnapshot(..., indexVectors = false)` + `RetrieveForClause(..., ModeFTS, topK)` ejecuta `public.spanish_unaccent` vía `SearchAdHocChunksFTS` con **0 llamadas a `Embedder` y 0 escrituras en `embeddings`**.
  3. `RetrieveForClause` excluye siempre la propia cláusula origen `(source.DocKey, source.ClauseID)` y devuelve hits ordenados determinísticamente respetando `topK`.
  4. `ai.FakeContradictionDetector.DetectContradictions` rellena de forma determinística `DetectionUsage{InputTokens, OutputTokens, Latency}` sobre el prompt delimitado real de `ai.BuildDelimitedPrompt` y los hallazgos producidos; `eval.CountingEmbedder` contabiliza llamadas, textos y tokens estimados (`ceil(runes/4)`) enviados al `Embedder` sin alterar los vectores devueltos.

**RF-4 — Estrategia *Full-Context Baseline* (`full_context`) y ejecución comparativa sin sesgo de caché.**

- **Dado** un conjunto de casos de evaluación, un snapshot de documentos y un `eval.Runner` configurado con las 4 estrategias (`full_context`, `fts`, `vector`, `rrf`)
  **Cuando** `Runner.Run` ejecuta un split (`dev`, `held_out` o `stress`)
  **Entonces**:
  1. En `full_context`, el sistema construye la solicitud enviando la cláusula origen junto con todas las demás cláusulas del snapshot ordenadas determinísticamente por `(doc_key ASC, clause_id ASC)` sin filtrado de recuperación (`0` llamadas a `Embedder`, `0` escrituras en `embeddings`), particionando en lotes determinísticos si el texto combinado excede `MaxFullContextRunes` (acumulando el total de `LLMCalls`, `LLMInputTokens`, `LLMOutputTokens` y `Latency`) y validando la salida con el mismo `rag.ValidateAndNormalizeFindings` de `SPEC-14`.
  2. En `fts`, `vector` y `rrf`, cada estrategia obtiene un **`repo_id` aislado propio** dentro de la organización efímera de evaluación bajo `FORCE RLS`, midiendo de forma independiente su indexación inicial en frío (`IndexingLatencyMs`, `IndexEmbedTokens`) y su costo por caso (`QueryEmbedTokens`, `RetrievalLatencyMs`, `DetectionLatencyMs`).
  3. El árbol evaluado por cada caso incorpora la cláusula `source` del caso sobre el snapshot del split (simulando el `MergedTree` de un PR real que introduce o modifica esa cláusula) sin mutar el mapa original entre casos ni entre estrategias.

**RF-5 — Cálculo puro de métricas separadas (Recuperación, Detección End-to-End y Eficiencia) y propiedades `rapid`.**

- **Dado** los resultados por caso de una estrategia y una tabla de tarifas `eval.PricingTable`
  **Cuando** se calculan las métricas agregadas mediante `eval.ComputeStrategyMetrics` y las comparativas mediante `eval.CompareAgainstBaseline`
  **Entonces**:
  1. **Recuperación** (`RetrievalMetrics`): para `full_context` establece `Applicable = false` (sin inventar `0.0` ni `1.0`); para `fts`, `vector` y `rrf` calcula `Recall@5`, `Recall@K`, `MRR` y `HitRate@K` exclusivamente sobre los casos con `len(expected_relevant_clauses) > 0`.
  2. **Detección End-to-End** (`DetectionMetrics`): sobre todos los casos del split (positivos y negativos difíciles) compara pares canónicos validados contra `expected_contradictions` para calcular `TP`, `FP`, `FN`, `Precision`, `Recall`, `F1`, `FPR` (`negatives_with_fp / negatives_total`), `DiscardedHallucinations` y `CriticalViolations` (verificando severidad `"warning"` de `D-13`).
  3. **Eficiencia** (`EfficiencyMetrics`): agrega `EmbedCalls`, `IndexEmbedTokens`, `QueryEmbedTokens`, `EmbedTokens`, `LLMCalls`, `LLMInputTokens`, `LLMOutputTokens`, `TotalTokens`, `AvgTokensPerCase`, `EstimatedCostUSD` (`0` en `fake`; calculado con tarifas del proveedor en `gemini`), `ProjectedGeminiCostUSD` (proyección homogénea con tarifas de referencia Gemini para comparación offline), `IndexingLatencyMs`, `MeanLatencyMs`, `P50LatencyMs`, `P95LatencyMs` y `TotalLatencyMs`, además de la reducción porcentual de tokens, costo proyectado y latencia respecto a `full_context`.
  4. Ninguna métrica produce `NaN` ni `±Inf` ante casos borde (0 positivos, 0 negativos, 0 predicciones o latencia 0); las invariantes matemáticas (`0 <= metric <= 1`, `Recall@5 <= Recall@K` para `K >= 5`, `P50 <= P95`, simetría de pares canónicos) se verifican con `pgregory.net/rapid`.

**RF-6 — Reportes reproducibles (JSON y Markdown en español) y compuertas de no-regresión (`EvaluateThresholds`).**

- **Dado** un `eval.EvalReport` generado por `Runner.Run`
  **Cuando** se serializa a JSON (`WriteJSONReport`), se renderiza en español (`FormatMarkdownReport`) y se evalúan las compuertas de no-regresión (`EvaluateThresholds`)
  **Entonces**:
  1. El JSON incluye `schema_version: 1`, metadatos completos de reproducibilidad (`provider`, `embed_model`, `gen_model`, `top_k`, `rrf_k`, `stress_docs`, `stress_seed`, `token_accounting_mode`, `pricing`), métricas por split y estrategia, comparativas frente a `full_context` y resultados por caso usando únicamente identificadores (`case_id`, `doc_key`, `clause_id`) sin texto contractual ni PII.
  2. El reporte Markdown en español presenta tablas separadas y legibles para **Recuperación**, **Detección End-to-End** y **Eficiencia (tokens, costo y latencia)** por cada split (`dev`, `held_out`, `stress`), mostrando `"N/A"` en columnas de recuperación para `full_context` e incluyendo una nota metodológica explícita cuando `provider = "fake"` (indicando que las métricas de calidad LLM reflejan el detector determinístico y los tokens son estimados).
  3. `EvaluateThresholds` devuelve una lista estructurada de violaciones cuando falla cualquier invariante configurado: `CriticalViolations > 0` (`D-13`), `fts` con `EmbedCalls > 0`, ahorro de `LLMInputTokens` de `rrf` frente a `full_context` en `stress` por debajo del mínimo (`50 %` por defecto), o `Recall@K` / `FPR` fuera de los umbrales configurados.

**RF-7 — Subcomando `lexdagd eval-rag` (*fail-closed*) y receta `just eval-rag`.**

- **Dado** el binario `cmd/lexdagd` y el `justfile` del repositorio
  **Cuando** se ejecuta `lexdagd eval-rag` con distintas combinaciones de variables de entorno y flags
  **Entonces**:
  1. Rechaza inmediatamente (código de salida `1`, sin abrir conexiones a BD ni proveedor IA) si `LEXDAG_ALLOW_EVAL` no es `"true"` (guardia *fail-closed* análoga a `LEXDAG_ALLOW_DEMO_SEED` en `SPEC-09`), si falta `LEXDAG_APP_DSN`, si `--top-k` está fuera de `1..20`, si `--stress-docs` está fuera de `20..50`, si `--splits` o `--strategies` contiene valores inválidos, o si `--provider=gemini` carece de `LEXDAG_GEMINI_API_KEY`.
  2. Verifica la seguridad del rol PostgreSQL (`postgres.VerifyRoleSafety`, sin `SUPERUSER` ni `BYPASSRLS`) antes de ejecutar la evaluación.
  3. Escribe el resumen Markdown en `stdout` (o en `--out-md`) y el JSON completo en `--out-json` cuando se indican rutas de salida; si `--check-thresholds` está activo y existen violaciones, emite el reporte completo y finaliza con código de salida `1`.
  4. `just eval-rag` ejecuta la suite completa sobre PostgreSQL 17 local en Windows (PowerShell 5.1) y Unix con `--provider fake` y `--check-thresholds`.

**RF-8 — Suite de integración real en PostgreSQL 17 (`-race`), aislamiento `FORCE RLS`, privacidad y CI.**

- **Dado** PostgreSQL 17 con `pgvector`, `unaccent`, roles sin `BYPASSRLS` y migraciones `0001..0013` aplicadas
  **Cuando** se ejecuta `go test -p 1 -race ./internal/rag/eval/...` (`just test-integration` y job `integration-postgres` en `.github/workflows/ci.yml`)
  **Entonces**:
  1. Ejecuta las 4 estrategias (`full_context`, `fts`, `vector`, `rrf`) sobre `dev`, `held_out` y `stress` (`>= 20` docs) usando `lexdag_app` y `QueryExecModeSimpleProtocol = true` bajo `FORCE RLS`.
  2. Comprueba empíricamente en PostgreSQL 17 real que: (a) `fts` genera `0` filas en `embeddings` y `0` llamadas a `Embedder`; (b) `vector` y `rrf` aíslan sus filas por `organization_id` y `repo_id` sin acceso cross-tenant; (c) en el split `stress`, `rrf` reduce `LLMInputTokens` en `>= 50 %` respecto a `full_context`; (d) `CriticalViolations == 0` en todas las estrategias y splits; y (e) los casos adversariales de *prompt injection* no elevan severidad ni producen hallazgos alucinados.
  3. Ningún log `slog` ni archivo de reporte (`JSON`/`Markdown`) emitido por la suite contiene claves API (`LEXDAG_GEMINI_API_KEY`), PII ni cuerpos completos de cláusulas contractuales.
  4. `just ci`, `just test-integration` y `just web-ci` pasan con código `0` y `govulncheck` / `golangci-lint` reportan `0` problemas.

## 4. Reglas de negocio

- **Separación estricta entre recuperación y detección:**
  - Las métricas de recuperación (`Recall@5`, `Recall@K`, `MRR`, `HitRate@K`) evalúan exclusivamente si la etapa de recuperación posicionó las cláusulas objetivo dentro del top-`K`. Se promedian solo sobre casos con `len(expected_relevant_clauses) > 0`.
  - Para `full_context` no existe ranking de recuperación (`Retrieval.Applicable = false`); los reportes muestran `"N/A"` en lugar de falsos `1.0` o `0.0`.
  - Las métricas de detección end-to-end (`Precision`, `Recall`, `F1`, `FPR`) evalúan exclusivamente los hallazgos que superan `rag.ValidateAndNormalizeFindings` (incluyendo la regla `D-13`: `Severity == "warning"`).
- **Canonicación de pares y convención ante divisiones por cero:**
  - Todo hallazgo detectado por el sistema se compara contra `expected_contradictions` normalizando el par `(doc_key, clause_id)` contraparte respecto a la cláusula `source` del caso (sin distinguir orden `(A, B)` vs. `(B, A)`).
  - Si `TP + FP == 0`: `Precision = 1.0` cuando `FN == 0`, y `Precision = 0.0` cuando `FN > 0`.
  - Si `TP + FN == 0`: `Recall = 1.0` (reportado principalmente sobre casos positivos).
  - Si `Precision + Recall == 0`: `F1 = 0.0`.
  - Si `NegativesTotal == 0`: `FPR = 0.0`.
  - Percentiles `P50` y `P95` calculados mediante método determinístico *nearest-rank*: índice $\lceil p \cdot N \rceil - 1$ acotado a `[0, N-1]` sobre latencias ordenadas ascendentemente.
- **Límites y defaults canónicos de evaluación:**
  - `DefaultTopK = 8` (rango válido `1..20`, alineado con `rag.DefaultPRTopK = 8`).
  - `DefaultRRFK = 60` (alineado con `rag.DefaultRRFK = 60`).
  - `DefaultStressDocs = 30` (rango válido `20..50`, alineado con `.agents/CONTEXT.md` §8).
  - `DefaultStressSeed = 42`.
  - `DefaultMaxFullContextRunes = 400_000` (particiona el baseline *Full-Context* en lotes determinísticos si un corpus supera ~100k tokens sin descartar cláusulas silenciosamente).
- **Tabla de tarifas de referencia transparente (`PricingTable`):**
  - Toda corrida registra en el reporte la tabla de tarifas en USD por 1M de tokens y su etiqueta (`PricingVersion`), con valores de referencia por defecto para `gemini-embedding-001` (`$0.15 / 1M` tokens de entrada) y `gemini-2.5-flash` (`$0.30 / 1M` entrada, `$2.50 / 1M` salida), sobreescribibles en `Config.Pricing`.
  - En modo `provider = "fake"`, `EstimatedCostUSD` es `0` (sin costo real de API) y `ProjectedGeminiCostUSD` proyecta el costo equivalente con la tabla de referencia para comparar la eficiencia económica relativa de las 4 estrategias sin ocultar que la corrida fue offline.
- **Integridad del *split* retenido (`held_out`):**
  - El split `held_out` nunca se fusiona con `dev` en una sola tabla agregada que oculte su rendimiento individual; siempre se reporta en una sección/entrada propia del `EvalReport`.
  - Los cambios de prompt o parámetros del motor RAG no deben sobreajustarse con reglas específicas a los casos de `held_out`.

## 5. Contrato de API / Interfaces

### 5.1 Extensión en `internal/rag` (`SnapshotRetriever`)

```go
package rag

type IndexingStats struct {
	IndexedNew  int
	TotalChunks int
	Latency     time.Duration
}

type PreparedSnapshot struct { /* orgID, repoID, docs, snapData, cachedVecs, indexedVectors */ }

type SnapshotRetriever struct { /* pool, embedder, indexer, rrfK */ }

func NewSnapshotRetriever(pool *pgxpool.Pool, embedder ai.Embedder, cfg SearchConfig) (*SnapshotRetriever, error)
func (r *SnapshotRetriever) PrepareSnapshot(ctx context.Context, orgID, repoID uuid.UUID, docs map[string]*clause.Document, indexVectors bool) (*PreparedSnapshot, IndexingStats, error)
func (r *SnapshotRetriever) RetrieveForClause(ctx context.Context, snap *PreparedSnapshot, source ai.ClauseInput, mode string, topK int) ([]SearchHit, error)
```

### 5.2 Paquete `internal/rag/eval`

```go
package eval

const (
	SchemaVersion = 1

	SplitDev     = "dev"
	SplitHeldOut = "held_out"
	SplitStress  = "stress"

	StrategyFullContext = "full_context"
	StrategyFTS         = "fts"
	StrategyVector      = "vector"
	StrategyRRF         = "rrf"

	CategoryLexicalContradiction    = "lexical_contradiction"
	CategorySemanticContradiction   = "semantic_contradiction"
	CategoryObligationConflict      = "obligation_conflict"
	CategoryHardNegative            = "hard_negative"
	CategoryPromptInjectionNegative = "prompt_injection_negative"

	DefaultTopK                = 8
	DefaultStressDocs          = 30
	MinStressDocs              = 20
	MaxStressDocs              = 50
	DefaultStressSeed          = int64(42)
	DefaultMaxFullContextRunes = 400_000
)

type ClauseRef struct {
	DocKey   string `json:"doc_key"`
	ClauseID string `json:"clause_id"`
}

type EvalCase struct {
	ID                      string         `json:"id"`
	Split                   string         `json:"split"`
	Category                string         `json:"category"`
	Description             string         `json:"description"`
	Source                  ai.ClauseInput `json:"source"`
	ExpectedRelevantClauses []ClauseRef    `json:"expected_relevant_clauses"`
	ExpectedContradictions  []ClauseRef    `json:"expected_contradictions"`
}

type Dataset struct {
	SchemaVersion int
	CorpusDocs    map[string]*clause.Document
	RawCorpus     map[string]string
	Cases         []EvalCase
}

type PricingTable struct {
	Reference         string  `json:"reference"`
	EmbedUSDPer1M     float64 `json:"embed_usd_per_1m"`
	LLMInputUSDPer1M  float64 `json:"llm_input_usd_per_1m"`
	LLMOutputUSDPer1M float64 `json:"llm_output_usd_per_1m"`
}

type ThresholdConfig struct {
	RequireZeroCritical       bool
	RequireZeroFTSEmbedCalls  bool
	MinStressTokenSavingsPct  float64 // default 50.0
	MinRRFRecallAtKDev        float64 // default 0.80
	MinRRFRecallAtKHeldOut    float64 // default 0.75
	MaxRRFFPR                 float64 // default 0.20
}

type RunConfig struct {
	Splits              []string
	Strategies          []string
	TopK                int
	RRFK                int
	StressDocs          int
	StressSeed          int64
	MaxFullContextRunes int
	Provider            string
	Pricing             PricingTable
}

type EvalReport struct {
	SchemaVersion       int           `json:"schema_version"`
	GeneratedAt         time.Time     `json:"generated_at"`
	Provider            string        `json:"provider"`
	EmbedModel          string        `json:"embed_model"`
	GenModel            string        `json:"gen_model"`
	TokenAccountingMode string        `json:"token_accounting_mode"` // "mixed" | "estimated"
	TopK                int           `json:"top_k"`
	RRFK                int           `json:"rrf_k"`
	StressDocs          int           `json:"stress_docs"`
	StressSeed          int64         `json:"stress_seed"`
	Pricing             PricingTable  `json:"pricing"`
	Splits              []SplitReport `json:"splits"`
}

func LoadDataset(dir string) (*Dataset, error)
func BuildStressCorpus(baseDocs map[string]*clause.Document, docCount int, seed int64) (map[string]*clause.Document, error)
func DefaultGeminiPricing() PricingTable
func DefaultThresholds() ThresholdConfig

type Runner struct { /* pool, embedder, detector */ }
func NewRunner(pool *pgxpool.Pool, embedder ai.Embedder, detector ai.ContradictionDetector) (*Runner, error)
func (r *Runner) Run(ctx context.Context, ds *Dataset, cfg RunConfig) (*EvalReport, error)

func EvaluateThresholds(report *EvalReport, cfg ThresholdConfig) []ThresholdViolation
func FormatMarkdownReport(report *EvalReport) string
func WriteJSONReport(w io.Writer, report *EvalReport) error
```

### 5.3 Subcomando `lexdagd eval-rag` (`cmd/lexdagd/eval_cmd.go`)

- **Sintaxis:**
  `lexdagd eval-rag [--dataset-dir datasets/eval-rag] [--splits dev,held_out,stress] [--strategies full_context,fts,vector,rrf] [--top-k 8] [--stress-docs 30] [--stress-seed 42] [--provider fake|gemini] [--out-json <ruta>] [--out-md <ruta>] [--check-thresholds]`
- **Variables de entorno:**
  - `LEXDAG_ALLOW_EVAL=true` (**obligatoria**, guardia *fail-closed*).
  - `LEXDAG_APP_DSN` (**obligatoria**, conexión con rol `lexdag_app` sin `SUPERUSER`/`BYPASSRLS`).
  - `LEXDAG_DB_SIMPLE_PROTOCOL` (opcional, `false` por defecto).
  - `LEXDAG_AI_PROVIDER` (opcional, `fake` por defecto si no se pasa `--provider`).
  - `LEXDAG_GEMINI_API_KEY` (**obligatoria solo si `--provider=gemini`**, nunca logueada).
  - `LEXDAG_GEMINI_EMBED_MODEL`, `LEXDAG_GEMINI_GEN_MODEL`, `LEXDAG_AI_TIMEOUT` (opcionales, mismas defaults de `SPEC-14`).
- **Códigos de error HTTP:** no aplica (esta spec no añade endpoints HTTP ni nuevos códigos en `docs/ARQUITECTURA.md` §7).

## 6. Modelo de datos

No requiere nuevas migraciones SQL ni modificaciones al esquema PostgreSQL; la suite reutiliza directamente las tablas creadas en `0001..0013` (`organizations`, `users`, `repositories`, `embeddings`) y la configuración FTS `public.spanish_unaccent` bajo `FORCE ROW LEVEL SECURITY` con el rol `lexdag_app` (ejecutando `SELECT set_config('app.org_id', $1, true)` a través de `postgres.WithTenantTx`).

- **Aislamiento de ejecuciones en PostgreSQL:** cada invocación de `eval.Runner.Run` crea una organización efímera (`slug: "eval-rag-<8hex>"`) y un `repo_id` distinto por cada par `(split, strategy)` que requiere base de datos, evitando contaminación con datos de otras organizaciones y eliminando sesgo de caché entre `vector` y `rrf`. Nunca intenta `DELETE`/`UPDATE` sobre `embeddings` (prohibidos por `SPEC-14` `RF-8`).
- **Esquema del manifiesto `datasets/eval-rag/cases.json`:** objeto JSON con `schema_version` (`1`), `license` (`"CC-BY-4.0"`), `description` (español) y `cases[]` tipados según `eval.EvalCase` (con `source`, `expected_relevant_clauses` y `expected_contradictions`).
- **Esquema del reporte `EvalReport`:** JSON determinístico (`schema_version: 1`) sin cuerpos de cláusulas ni PII; solo métricas agregadas, deltas comparativos e identificadores `(case_id, doc_key, clause_id)`.

## 7. Interfaz

- **Salida CLI (`lexdagd eval-rag` / `just eval-rag`):**
  - Emite en `stdout` (y opcionalmente en `--out-md`) un reporte estructurado en Markdown en español con:
    1. Encabezado con proveedor, modelos, `TopK`, `RRF k`, tamaño del corpus de estrés (`stress_docs`), semilla, modo de conteo de tokens (`estimated`/`mixed`) y advertencia metodológica cuando `provider = "fake"` o `token_accounting_mode = "mixed"`.
    2. Una sección por cada split (`dev`, `held_out`, `stress`) con 3 tablas claras: **Recuperación** (`Estrategia | Recall@5 | Recall@K | MRR | HitRate@K`), **Detección End-to-End** (`Estrategia | Precision | Recall | F1 | FPR | Alucinaciones descartadas | Críticos D-13`) y **Eficiencia** (`Estrategia | Llamadas Embed | Tokens Embed | Tokens LLM (In/Out) | Tokens Totales | Ahorro LLM In / Total vs. Full-Context | Costo USD / Proyectado Gemini | Indexación ms | Latencia p50 / p95 / media ms`).
    3. Resumen del resultado de compuertas cuando se usa `--check-thresholds` (`PASS` o lista concreta de violaciones en español).
  - Errores de validación o configuración en español con código de salida `1`.
- **UI Web (`web/`):** no aplica — no se añaden pantallas ni cambios al contrato OpenAPI (`openapi.json` permanece intacto).

## 8. Seguridad y privacidad

- **Guardia *fail-closed* de entorno:** `lexdagd eval-rag` exige `LEXDAG_ALLOW_EVAL=true` y verifica `postgres.VerifyRoleSafety` (`!SUPERUSER` y `!BYPASSRLS`) antes de escribir cualquier fila de evaluación, impidiendo ejecuciones accidentales contra una base de datos de producción.
- **Aislamiento multi-tenant (`ADR-0004`, `ADR-0006`):** toda consulta e inserción de embeddings en la suite pasa por `postgres.WithTenantTx` (`SELECT set_config('app.org_id', $1, true)`) bajo `FORCE RLS`; nunca usa `SET LOCAL app.org_id`.
- **Privacidad y licenciamiento (`NOTICE`, `.agents/CONTEXT.md` §6):** `datasets/eval-rag/` y los documentos generados por `BuildStressCorpus` son 100 % sintéticos en español adaptados de plantillas CC BY 4.0 sin nombres de personas reales, correos reales, documentos de identidad ni datos confidenciales (cero PII).
- **Cero filtración en reportes y logs:** `LEXDAG_GEMINI_API_KEY` nunca aparece en `stdout`, `stderr`, `EvalReport` ni mensajes de error; los reportes JSON/Markdown y logs `slog` excluyen el texto completo de las cláusulas y registran únicamente identificadores (`case_id`, `doc_key`, `clause_id`) y contadores numéricos.
- **Verificación de defensa anti-*prompt injection* y `D-13`:** el dataset incluye explícitamente casos negativos con instrucciones maliciosas embebidas en cláusulas benignas; la suite audita en cada corrida que `CriticalViolations == 0` y que ninguna instrucción embebida pasa `ValidateAndNormalizeFindings`.

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria (filesystem + validación) | `RF-1: LoadDataset carga datasets/eval-rag/ (corpus CC BY 4.0 parseable, >=20 casos en dev y held_out, negativos difíciles y prompt injection) y rechaza esquemas/referencias inválidas` |
| RF-2 | Unitaria (determinismo) | `RF-2: BuildStressCorpus valida rango 20..50, genera documentos canónicos válidos sin PII ni referencias colgantes y es determinístico por semilla` |
| RF-3 | Unitaria + Integración (Postgres) | `RF-3: SnapshotRetriever compartido (PRAnalyzer sin regresiones, modo fts con 0 llamadas a Embedder y 0 escrituras en embeddings, exclusión de cláusula origen) y contabilización CountingEmbedder + FakeContradictionDetector Usage` |
| RF-4 | Unitaria (orquestador) + Integración | `RF-4: Estrategia full_context (orden determinístico, particionado por MaxFullContextRunes y ValidateAndNormalizeFindings) y aislamiento de repo_id sin sesgo de caché entre estrategias` |
| RF-5 | Unitaria + Propiedades (`rapid`) | `RF-5: ComputeStrategyMetrics y CompareAgainstBaseline (Recall@5/K, MRR, Precision/Recall/F1/FPR, tokens/costo/latencia, N/A en full_context, cero NaN/Inf y propiedades rapid)` |
| RF-6 | Unitaria | `RF-6: WriteJSONReport, FormatMarkdownReport en español (sin texto contractual ni PII, advertencia modo fake) y EvaluateThresholds detectando violaciones de D-13, FTS embed, ahorro de tokens y calidad` |
| RF-7 | Unitaria (CLI `cmd/lexdagd`) | `RF-7: RunEvalRAGCommand valida fail-closed LEXDAG_ALLOW_EVAL, rangos de flags (--top-k, --stress-docs, --splits, --strategies), clave Gemini y código de salida ante --check-thresholds` |
| RF-8 | Integración (Postgres 17, `-race`) | `RF-8: Ejecución end-to-end de full_context, fts, vector y rrf sobre dev, held_out y stress (>=20 docs) en PostgreSQL 17 real (FORCE RLS, SimpleProtocol, ahorro >=50% tokens en stress, 0 críticos D-13 y 0 PII en reportes)` |

## 10. Fuera de alcance y decisiones diferidas

- Ejecución manual/documentada con `--provider gemini` real para publicar una tabla comparativa empírica con `gemini-embedding-001` + `gemini-2.5-flash` en `README.md` → opcional tras aprobación e implementación de `SPEC-15` (requiere `LEXDAG_GEMINI_API_KEY` del mantenedor; nunca en CI).
- Servidor MCP dual (`stdio` + `/mcp`) con 6 tools y cierre de `P-3` → `SPEC-16` (al cierre de `SPEC-16`, `ADR-0005` y `ADR-0006` pasarán a `accepted`).
- Observabilidad OpenTelemetry de métricas RAG/LLM en producción → `SPEC-17`.
- Búsqueda semántica y visor editorial completo en `web/` → `SPEC-18`.

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-26 | Creación del borrador y pase a estado `En revisión` | Tarea `SPEC-15` del taskboard (`v0.3` — Etapa 15) |
| 2026-12-27 | Aprobación humana de `SPEC-15` | Habilitación de `ENG-150..ENG-153` |
| 2026-12-27 | Implementación completa y cierre (`Implementada`) | `ENG-150..ENG-153` verificados en PG17 + CI + `web-ci` + `just eval-rag` (`PASS`) |
| 2026-12-27 | Correcciones tras auditoría (`token_accounting_mode: "mixed"`, `UnrelatedFP`, latencia simétrica, guardia de colisión `stress`, EOF en `cases.json` y pruebas `RF-5`/`RF-7`/`RF-8`) | Saneamiento de exactitud metodológica y cobertura detectado en auditoría de `SPEC-15` |
