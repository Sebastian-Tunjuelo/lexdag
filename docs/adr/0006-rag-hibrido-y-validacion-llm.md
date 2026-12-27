---
status: accepted
date: 2026-12-26
---

# ADR-0006: Motor RAG híbrido (`pgvector` exacto + FTS `unaccent` + RRF) y validación anti-*prompt injection* de salidas LLM

Para asistir a los revisores humanos en la detección de contradicciones entre cláusulas contractuales (`SPEC-14`) y ofrecer búsqueda semántica/léxica sobre repositorios contractuales sin añadir bases vectoriales externas ni comprometer el determinismo de las compuertas de fusión, decidimos construir un motor RAG híbrido sobre el mismo PostgreSQL 17 (`pgvector` + `unaccent`), combinando búsqueda léxica y vectorial exacta mediante *Reciprocal Rank Fusion* (RRF), aislando el texto contractual como dato no confiable ante el LLM y validando en servidor cada hallazgo antes de persistirlo.

## Decisiones clave

- **Almacenamiento `embeddings` direccionado por contenido bajo `FORCE RLS` y scan exacto v1 (sin HNSW):**
  - La tabla `embeddings` está acotada por `organization_id` y `repo_id` bajo `FORCE ROW LEVEL SECURITY` (con políticas dedicadas para `lexdag_app` y `lexdag_worker`, únicamente `SELECT, INSERT` sin `UPDATE`/`DELETE`), con clave única `(organization_id, repo_id, clause_hash, chunk_index, model, dimensions, task_type)`.
  - Al consultar un árbol post-merge de un PR (`MergedTree`) o el `HEAD` de una rama en búsqueda, el motor filtra el scan exacto de `pgvector` por `organization_id`, `repo_id`, parámetros del modelo y `clause_hash = ANY($active_clause_hashes)`, impidiendo contaminación con cláusulas eliminadas o pertenecientes a otras ramas.
  - Conforme a `.agents/CONTEXT.md` §2.4 y `D-13`, se prohíben índices aproximados `HNSW` e `IVFFlat` en v1 (verificado por la regla estática `pgvector-index-prohibido` en `cmd/guardrails`). Para el tamaño de repositorio Tech/SaaS objetivo (decenas a pocos miles de cláusulas por repositorio), el scan exacto filtrado por tenant/repo/snapshot ofrece *recall* 100 % sin costo de RAM adicional en Render/Neon Free.
  - Compatibilidad con `QueryExecModeSimpleProtocol` (Neon Free / PgBouncer): los vectores se envían en representación textual canónica de `pgvector-go` (`::text::vector(768)`) y las consultas de similitud devuelven únicamente metadatos y distancia/similitud escalar sin transferir los 768 flotantes de vuelta al servidor Go.
- **Chunking determinístico por cláusula y embeddings simétricos de 768 dimensiones (`gemini-embedding-001`):**
  - Cada cláusula se divide de forma determinística en chunks (`<= 1,600` runas, solapamiento `200` runas respetando límites de párrafo/oración y conservando el encabezado normalizado), reutilizando `clause_hash` (`dag.HashClauseV1`) para evitar recomputar embeddings ante renumeraciones o commits sin cambios en la cláusula.
  - En producción con Gemini (`google.golang.org/genai`), se usa el modelo vigente **`gemini-embedding-001`** con `OutputDimensionality = 768` (Matryoshka) y `TaskType = "SEMANTIC_SIMILARITY"`, aplicando **normalización L2 obligatoria en Go** tras la reducción dimensional (< 3072d) y validando ausencia de `NaN`/`Inf` y norma estrictamente positiva. El espacio simétrico permite reutilizar el mismo vector tanto para comparación cláusula-contra-cláusula (PRs) como para consultas de búsqueda.
- **FTS en español sin tildes (`public.spanish_unaccent`) y fusión RRF (`k = 60`):**
  - Las extensiones `vector` y `unaccent` se habilitan en la inicialización de PostgreSQL (`docker/postgres/init/01-roles.sql`), y la migración crea la configuración `public.spanish_unaccent` (`COPY = pg_catalog.spanish` anteponiendo el diccionario `public.unaccent` a `spanish_stem`), soportando columna generada `fts_vector tsvector STORED` con índice GIN.
  - La recuperación híbrida combina los rankings de FTS (`websearch_to_tsquery` con *fallback* a `plainto_tsquery` y `ts_rank_cd`) y distancia coseno exacta (`<=>`) mediante RRF ($\text{score}(c) = \sum_{r} \frac{1}{60 + \text{rank}_r(c)}$), agregando por `(doc_key, clause_id)` con desempate determinístico `(score DESC, doc_key ASC, clause_id ASC)`.
  - El motor expone modalidades explícitas (`hybrid`, `fts`, `vector`) — ejecutando `fts` sin invocar al `Embedder` ni escribir en `embeddings` — para habilitar la evaluación comparativa honesta de `SPEC-15`.
- **Defensa anti-*prompt injection*, validación normalizada en servidor y severidad `warning` (`D-13`):**
  - Todo contenido contractual enviado al LLM (`gemini-2.5-flash` por defecto en modo `gemini`) se encapsula en delimitadores estructurados explícitos (escapando etiquetas de cierre embebidas) bajo una instrucción de sistema que lo clasifica como **dato no confiable** y exige salida JSON estructurada.
  - Ninguna salida del LLM se persiste directamente: el servidor valida que `(source_doc_key, source_clause_id)` y `(related_doc_key, related_clause_id)` existan en `MergedTree`, sean distintos entre sí, y que ambos extractos (`source_excerpt`, `related_excerpt`) aparezcan como subcadenas dentro del texto normalizado de su respectiva cláusula; todo hallazgo inválido se descarta como alucinación.
  - Conforme a `D-13` (*"solo `terms:` emite `critical` automático"*) y `ADR-0003` (HITL), todo hallazgo validado de `rag_contradictions` recibe severidad forzada `"warning"` y el check concluye con `status = "passed"`, `critical_count = 0`, `warning_count = N` para informar al aprobador humano sin bloquear automáticamente el merge por falsos positivos. Solo errores operativos persistentes (`dead_letter` → `status = "error"`) o ejecuciones incompletas (`pending`/`running`) bloquean la Compuerta 4 (*fail-closed*).
- **Fakes determinísticos en CI (`LEXDAG_AI_PROVIDER=fake|gemini`):**
  - `internal/ai` desacopla el motor RAG de la red externa mediante interfaces `Embedder` y `ContradictionDetector`. En desarrollo local y CI el proveedor por defecto es `fake` (embeddings léxicos determinísticos de 768d L2-normalizados + detector determinístico configurable), permitiendo ejecutar toda la suite de pruebas contra PostgreSQL 17 real sin claves ni dependencia de red.

## Opciones consideradas

- **Índice HNSW o IVFFlat en `pgvector`:** descartado en v1 (`.agents/CONTEXT.md` §2.4) por consumo de memoria en Neon/Render Free, pérdida de *recall* bajo filtros selectivos multi-tenant/snapshot y ausencia de necesidad a escala v1.
- **Base vectorial externa (Qdrant, Pinecone, Weaviate):** descartado por romper el aislamiento transaccional bajo `FORCE RLS` en PostgreSQL y añadir infraestructura fuera del free-tier.
- **Emitir severidad `critical` desde el LLM en `rag_contradictions`:** descartado por `D-13`; un falso positivo probabilístico bloquearía fusiones legítimas y violaría el principio de que solo reglas determinísticas (`dangling_refs`, `term_rules`) bloquean automáticamente la Compuerta 4.
- **Usar `text-embedding-004` o `GET /search` con indexación perezosa:** descartado porque `text-embedding-004` está deprecado frente a `gemini-embedding-001` y porque `GET` debe permanecer 100 % libre de escrituras (`POST .../search` permite indexar perezosamente el `HEAD` y evita exponer texto de consulta en URLs/logs).

## Consecuencias

- La imagen PostgreSQL local (`pgvector/pgvector:pg17`) y el entorno cloud (`Neon Free`) deben tener habilitadas las extensiones `vector` y `unaccent` antes de aplicar la migración `0012`.
- `SPEC-14` reemplaza `NoopRAGAnalyzer` en `cmd/lexdagd` por el analizador RAG real, añade `POST /api/v1/orgs/{orgId}/repos/{repoId}/search` (regenerando `openapi.json` sin drift) y el comando CLI `lexdag search`.
- `SPEC-15` reutilizará directamente las modalidades `fts`, `vector` y `hybrid` de `internal/rag` y las interfaces de `internal/ai` para medir `Recall@K`, `MRR`, `Precision`, `Recall`, `FPR`, tokens, costo y latencia frente al *Full-Context baseline*.
- Este ADR pasa de `proposed` a `accepted` al cerrar el hito `v0.3` (`SPEC-16`).
