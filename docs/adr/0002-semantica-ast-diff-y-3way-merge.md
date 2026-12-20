---
status: accepted
date: 2026-12-19
---

# ADR-0002: Semántica AST (`goldmark`), diff ortogonal (LIS) y 3-way merge

Git compara contratos por líneas de texto y falla ante reordenamientos con renumeración y ediciones concurrentes sobre subcláusulas. Decidimos construir un modelo determinístico en Go puro sobre `yuin/goldmark`, con gramática estricta, diff con banderas ortogonales vía LIS $O(n \log n)$, LCA defensivo y entrega `v0.1` como CLI + *Git merge driver* (sin almacén `.lexdag/` ni protocolo `push`/`pull`).

## Decisiones clave (partiendo de `spike/` y endurecidas en auditoría)

- **Parser `yuin/goldmark`:** usar `parser.WithAttribute()` + `extension.Table` con **`WithAutoHeadingID()` desactivado** y reutilizar una única instancia de `goldmark.Markdown`. En el spike, `node.AttributeString("id")` devolvió `[]byte` y convivió sin fricción con tablas GFM y bloques de código fenced (`#` dentro de código no se interpreta como encabezado).
- **Normalización y gramática estricta:** strip BOM UTF-8, `CRLF/CR → LF`, Unicode NFC (`golang.org/x/text/unicode/norm`), trim de espacios/tabs al final de línea y saltos extremos por cláusula. `doc_key` validado (`^[a-z0-9][a-z0-9_-]*$`) y frontmatter YAML con `KnownFields(true)`. Solo encabezados ATX de nivel superior no vacíos con `{#clause-id}` explícito y **único por documento** `(doc_key, clause_id)`; se rechazan encabezados setext, encabezados dentro de listas/blockquotes, HTML crudo (bloque o inline) y esquemas de enlace peligrosos (`javascript:`, `data:`, `vbscript:`). Se admite `#preambulo` como texto inicial antes del primer encabezado, incluido en referencias cruzadas, diff (`PreambleChanged`), 3-way merge y Gate 1.
- **Formato de origen real:** en GitHub, `CommonPaper/CSA` usa listas numeradas con `<span class="header_2" id="1">` y `Bonterms/SLA` usa `**1. Service Levels**.`; ambos requieren conversión previa al formato canónico ATX + `{#id}`.
- **Cuerpo sin hijas:** `normalized_body` se extrae por rangos de bytes del fuente normalizado hasta el siguiente encabezado, de modo que editar una subcláusula no altera el hash de su padre.
- **Referencias y términos:** enlaces `[texto](#clause-id)` (y `#preambulo` cuando el preámbulo no está vacío, incluyendo enlaces originados en el propio preámbulo) verificados determinísticamente contra IDs del documento; `terms:` tipado como `{value, unit}` en unidades exactas sin aproximaciones con pérdida (`days` separado de calendario `months`/`years` con `1 year = 12 months`, dinero en unidades menores + ISO-4217, porcentaje decimal exacto) y reglas comparativas cross-documento en `.lexdag/rules.yaml` (cambios en `.lexdag/rules.yaml` también entran en diff y Gate 1).
- **Diff ortogonal ($O(n \log n)$), merge en todos los niveles y `RenderDocument`:** `Modified` (`clause_hash` distinto) y `Moved` son banderas independientes; aprovechando que cada `clause_id` es único en el documento, `Moved` se calcula reduciendo LCS a **LIS** (*Longest Increasing Subsequence* con *patience sorting*) en **$O(n \log n)$ tiempo y $O(n)$ memoria** (evita la matriz DP de ~800 MB en 10,000 cláusulas sobre Render 512 MB). Se registran además `MetadataChanged`, `PreambleChanged` y `RulesChanged`. Se permiten saltos de nivel en encabezados (p. ej. iniciar en `##` o pasar de `##` a `####`; el padre es el encabezado precedente más cercano con nivel estrictamente menor). El 3-way merge fusiona orden de hermanas en **todos los niveles** (no solo raíz), detecta explícitamente `delete-parent` vs. `edit/add-child` como conflicto `409`, y serializa de vuelta a Markdown canónico vía **`RenderDocument`** (frontmatter canónico, ajuste de profundidad `#` por **delta relativo** al mover un subárbol bajo otro padre con error `MAX_HEADING_DEPTH_EXCEEDED` si algún nodo supera nivel 6, preservando texto de títulos sin renumeración silenciosa). LCA se ejecuta en Go puro y devuelve error explícito ante >1 ancestro común. En servidor (`v0.2`), el 3-way merge se calcula fuera de transacción y se aplica con compare-and-swap (`UPDATE branches SET head=$new WHERE head=$expected`).
- **Puente CLI ↔ servidor:** `v0.1` opera sobre archivos locales y *Git merge driver* (`git config merge.lexdag.driver`). En `v0.2`, `lexdag commit --sign` obtiene `head_commit_hash`, `rules_hash` y el *tree manifest* (`GET .../tree`), firma `repo_tree_hash` y el commit localmente (soportando `--delete <doc_key>`) y envía `POST .../commits` con `expected_parent_hash`.

## Opciones consideradas

- **Reimplementar un store `.lexdag/` y `push`/`pull`/`clone`:** descartado por complejidad desproporcionada frente a integrar `v0.1` como merge driver de Git y enviar commits directos por API en `v0.2`.
- **Detectar `Moved` por posición absoluta:** descartado porque insertar una cláusula al inicio marca todas las siguientes como movidas.
- **Categorías excluyentes (`Moved` vs. `Modified`):** descartado porque una cláusula puede moverse y editarse simultáneamente.

## Consecuencias

- Benchmark de referencia del spike: **18.8 ms/op** (15.0 MB/op) para parsear y hashear dos documentos de 1,000 cláusulas y ejecutar el diff LCS. En `SPEC-04` se medirá también 10,000 cláusulas con `benchstat`.
- Este ADR fue promovido de `proposed` a `accepted` al cerrar el hito `v0.1` (`SPEC-05`, 2026-12-20).
