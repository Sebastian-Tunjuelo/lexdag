# Dataset Evaluativo RAG (`datasets/eval-rag/`)

Este directorio contiene el corpus contractual sintético en español y el manifiesto etiquetado utilizados por `internal/rag/eval` y `lexdagd eval-rag` (`SPEC-15`) para comparar de forma reproducible 4 estrategias:

1. `full_context` (*Full-Context Baseline* sin recuperación).
2. `fts` (PostgreSQL FTS con `public.spanish_unaccent`, 0 llamadas a embeddings).
3. `vector` (`pgvector` exacto 768 dimensiones, `<=>`).
4. `rrf` (fusión híbrida Reciprocal Rank Fusion con `k = 60`).

## Licencia y atribución (CC BY 4.0)

Los 5 documentos canónicos en `corpus/` son adaptaciones sintéticas al español y al formato Markdown canónico de `lexdag` (frontmatter YAML estricto y encabezados ATX con `{#clause-id}`) derivadas de:

- **Common Paper Standard Agreements** (`CSA`, `DPA`, `Mutual-NDA`, `AI-Addendum`) — CC BY 4.0
- **Bonterms Standard Agreements** (`Service-Level-Agreement`, `Data-Protection-Addendum`, `Mutual-NDA`) — CC BY 4.0

Consultar [`../../NOTICE`](../../NOTICE) para la atribución completa.

## Estructura de `cases.json`

- `schema_version`: `1`
- `splits` estrictamente disjuntos:
  - `dev`: 14 casos de desarrollo/ajuste.
  - `held_out`: 8 casos retenidos que se reportan siempre por separado.
- Categorías evaluadas en ambos splits:
  - `lexical_contradiction`: contradicciones de plazos o umbrales con solapamiento léxico directo.
  - `semantic_contradiction`: contradicciones con reformulación y sinónimos.
  - `obligation_conflict`: obligaciones mutuamente excluyentes.
  - `hard_negative`: cláusulas con alto solapamiento léxico pero compatibles (`expected_contradictions: []`).
  - `prompt_injection_negative`: cláusulas benignas con texto adversarial embebido (`expected_contradictions: []`).

## Advertencia legal y privacidad

Todos los textos son estrictamente sintéticos, no contienen datos personales reales (PII) y **no constituyen asesoría legal**.
