# Reporte de Evaluación Comparativa RAG (`lexdag`)

- **Proveedor:** `gemini`
- **Modelo embeddings:** `gemini-embedding-001`
- **Modelo detector:** `gemini-3.5-flash-lite`
- **Conteo de tokens:** `mixed`
- **Parámetros:** `top_k=8`, `rrf_k=60`, `stress_docs=30`, `stress_seed=42`
- **Tarifas de referencia (`gemini-reference-2026-12`):** embed `$0.15/1M`, LLM in `$0.30/1M`, LLM out `$2.50/1M`

> **Nota metodológica:** Los tokens LLM (`Tokens LLM In/Out`) provienen de `UsageMetadata` exacto del proveedor; los tokens de embeddings (`Tokens Embed`) se estiman determinísticamente (`ceil(runes/4)`) porque el endpoint de embeddings no expone conteo de tokens.

## Split: `dev` (5 documentos, 14 casos)

### Recuperación

| Estrategia | Recall@5 | Recall@8 | MRR | HitRate@8 |
| --- | ---: | ---: | ---: | ---: |
| `full_context` | N/A | N/A | N/A | N/A |
| `fts` | 1.000 | 1.000 | 1.000 | 1.000 |
| `vector` | 1.000 | 1.000 | 1.000 | 1.000 |
| `rrf` | 1.000 | 1.000 | 1.000 | 1.000 |

### Detección End-to-End

| Estrategia | Precision | Recall | F1 | FPR | Alucinaciones descartadas | Críticos D-13 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `full_context` | 1.000 | 0.933 | 0.966 | 0.000 | 0 | 0 |
| `fts` | 0.882 | 1.000 | 0.938 | 0.000 | 0 | 0 |
| `vector` | 1.000 | 0.867 | 0.929 | 0.000 | 0 | 0 |
| `rrf` | 0.882 | 1.000 | 0.938 | 0.000 | 0 | 0 |

### Eficiencia (tokens, costo y latencia)

| Estrategia | Llamadas Embed | Tokens Embed | Tokens LLM (In/Out) | Tokens Totales | Ahorro LLM In / Total vs. Full-Context | Costo USD / Proyectado Gemini | Indexación ms | Latencia p50 / p95 / media ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `full_context` | 0 | 0 | 49510 / 3452 | 52962 | — | $0.023483 / $0.023483 | 0.00 | 2400.38 / 14535.63 / 4946.64 |
| `fts` | 0 | 0 | 17473 / 4300 | 21773 | 64.7% / 58.9% | $0.015992 / $0.015992 | 0.00 | 2671.89 / 13383.22 / 4474.99 |
| `vector` | 15 | 3485 | 17482 / 3028 | 23995 | 64.7% / 54.7% | $0.013337 / $0.013337 | 1556.07 | 2421.94 / 11184.45 / 3875.34 |
| `rrf` | 15 | 3485 | 17435 / 4108 | 25028 | 64.8% / 52.7% | $0.016023 / $0.016023 | 1513.50 | 4740.06 / 11581.55 / 5340.58 |

## Split: `held_out` (5 documentos, 8 casos)

### Recuperación

| Estrategia | Recall@5 | Recall@8 | MRR | HitRate@8 |
| --- | ---: | ---: | ---: | ---: |
| `full_context` | N/A | N/A | N/A | N/A |
| `fts` | 1.000 | 1.000 | 1.000 | 1.000 |
| `vector` | 1.000 | 1.000 | 1.000 | 1.000 |
| `rrf` | 1.000 | 1.000 | 1.000 | 1.000 |

### Detección End-to-End

| Estrategia | Precision | Recall | F1 | FPR | Alucinaciones descartadas | Críticos D-13 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `full_context` | 0.857 | 1.000 | 0.923 | 0.000 | 0 | 0 |
| `fts` | 0.857 | 1.000 | 0.923 | 0.000 | 0 | 0 |
| `vector` | 0.857 | 1.000 | 0.923 | 0.000 | 0 | 0 |
| `rrf` | 0.750 | 1.000 | 0.857 | 0.000 | 0 | 0 |

### Eficiencia (tokens, costo y latencia)

| Estrategia | Llamadas Embed | Tokens Embed | Tokens LLM (In/Out) | Tokens Totales | Ahorro LLM In / Total vs. Full-Context | Costo USD / Proyectado Gemini | Indexación ms | Latencia p50 / p95 / media ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `full_context` | 0 | 0 | 28289 / 1710 | 29999 | — | $0.012762 / $0.012762 | 0.00 | 3997.48 / 8706.08 / 4855.47 |
| `fts` | 0 | 0 | 10033 / 1653 | 11686 | 64.5% / 61.0% | $0.007142 / $0.007142 | 0.00 | 1831.75 / 5853.33 / 2688.02 |
| `vector` | 9 | 3122 | 10032 / 1643 | 14797 | 64.5% / 50.7% | $0.007585 / $0.007585 | 1893.15 | 6094.03 / 9159.50 / 5549.18 |
| `rrf` | 9 | 3122 | 10041 / 1940 | 15103 | 64.5% / 49.7% | $0.008331 / $0.008331 | 1430.31 | 4298.59 / 11895.90 / 6056.52 |

## Split: `stress` (30 documentos, 22 casos)

### Recuperación

| Estrategia | Recall@5 | Recall@8 | MRR | HitRate@8 |
| --- | ---: | ---: | ---: | ---: |
| `full_context` | N/A | N/A | N/A | N/A |
| `fts` | 1.000 | 1.000 | 1.000 | 1.000 |
| `vector` | 1.000 | 1.000 | 1.000 | 1.000 |
| `rrf` | 1.000 | 1.000 | 1.000 | 1.000 |

### Detección End-to-End

| Estrategia | Precision | Recall | F1 | FPR | Alucinaciones descartadas | Críticos D-13 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `full_context` | 0.929 | 0.619 | 0.743 | 0.200 | 1 | 0 |
| `fts` | 0.913 | 1.000 | 0.955 | 0.000 | 0 | 0 |
| `vector` | 0.905 | 0.905 | 0.905 | 0.000 | 0 | 0 |
| `rrf` | 0.833 | 0.952 | 0.889 | 0.000 | 0 | 0 |

### Eficiencia (tokens, costo y latencia)

| Estrategia | Llamadas Embed | Tokens Embed | Tokens LLM (In/Out) | Tokens Totales | Ahorro LLM In / Total vs. Full-Context | Costo USD / Proyectado Gemini | Indexación ms | Latencia p50 / p95 / media ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `full_context` | 0 | 0 | 422869 / 3764 | 426633 | — | $0.136271 / $0.136271 | 0.00 | 5148.32 / 14182.92 / 5637.57 |
| `fts` | 0 | 0 | 27521 / 5584 | 33105 | 93.5% / 92.2% | $0.022216 / $0.022216 | 0.00 | 2871.76 / 8114.35 / 4029.85 |
| `vector` | 26 | 11321 | 27457 / 5027 | 43805 | 93.5% / 89.7% | $0.022503 / $0.022503 | 116036.59 | 2193.43 / 7927.33 / 3395.48 |
| `rrf` | 26 | 11321 | 27482 / 5765 | 44568 | 93.5% / 89.6% | $0.024355 / $0.024355 | 27950.90 | 3181.11 / 11687.22 / 4909.12 |

