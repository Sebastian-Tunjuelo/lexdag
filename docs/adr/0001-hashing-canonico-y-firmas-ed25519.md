---
status: accepted
date: 2026-12-19
---

# ADR-0001: Hashing canónico versionado (`v1`) y firmas Ed25519

`lexdag` necesita un historial verificable de contratos resistente a corrupción y manipulación directa en base de datos, sin depender de formato JSON no determinístico ni de librerías criptográficas externas. Decidimos usar serialización binaria canónica versionada con prefijos de longitud y separación de dominio (SHA-256) junto con firmas `crypto/ed25519` de la librería estándar de Go.

## Esquema de hashing `v1`

Cada campo string se codifica como `(uint64 big-endian len)(utf8 bytes)` precedido por su etiqueta de dominio:

- `lexdag-preamble-v1`: `preamble_body` (si existe texto previo al primer encabezado).
- `lexdag-clause-v1`: `clause_id`, `normalized_heading` (excluyendo solo ordinales estructurales con puntuador explícito `^\d+(?:\.\d+)+(?:\.|\))?\s+` o `^\d+[.)]\s+`, nunca cardinales sueltos como `"30 días"`), `normalized_body` (sin subcláusulas hijas).
- `lexdag-doc-v1`: `doc_key`, `title`, `doc_type`, `canonical_terms` ordenados por clave (unidades exactas sin aproximaciones con pérdida: `days` separado de calendario `months`/`years` donde `1 year = 12 months`; dinero en unidades menores + ISO-4217; porcentaje decimal exacto sin truncamiento), `preamble_hash` y lista ordenada de `(level, position, parent_clause_id, clause_hash)`.
- `lexdag-tree-v1`: lista ordenada de `(doc_key, doc_tree_hash)` y el hash de `.lexdag/rules.yaml` si existe.
- `lexdag-commit-v1`: `repo_tree_hash`, lista ordenada de `parent_hashes`, `author_id` (UUID opaco), `timestamp_rfc3339_utc`, `message` y `gate_attestation_hash` opcional (hash de aprobaciones, evidencias y veredicto de checks en commits de fusión).

## Claves y compatibilidad

- **Numeración fuera del hash (evidencia empírica del spike + corrección de auditoría):** en `spike/`, renumerar `## 4. Limitación de responsabilidad` → `## 7. Limitación de responsabilidad` preservó exactamente el `clause_hash` (`Moved=true`, `Modified=false`) y dejó intacta a su subcláusula `4.1` → `7.1`. Exigir puntuador explícito (`.` o `)` o jerarquía `N.M`) impide que títulos con cantidades reales (p. ej., `## 30 días de preaviso` vs. `## 60 días de preaviso`) colapsen al mismo hash.
- **Firmas duales, *tree manifest* y anti-*backdating*:** claves de autor en CLI (`lexdag keygen` / `commit --sign`) y clave de servidor (`LEXDAG_SIGNING_KEY`, estrictamente fuera de Neon) para commits web/merge y firma de `audit_logs`. En `v0.2` (sin copia local completa), el CLI obtiene `head_commit_hash`, `rules_hash` y el *tree manifest* (`GET .../branches/{branch}/tree`) para calcular y firmar `repo_tree_hash` y `lexdag-commit-v1` localmente (declarando borrados con `--delete <doc_key>`). Toda clave en `user_keys` y `server_keys` incluye `key_id` (fingerprint) y `revoked_at`; `POST .../commits` rechaza siempre claves ya revocadas y registra `server_received_at` para verificación histórica libre de *backdating*.
- **Versionado permanente:** `verify` debe soportar para siempre todas las versiones `v*` publicadas para no romper historiales antiguos ante un futuro `v2`.

## Opciones consideradas

- **Canonical JSON (JCS / RFC 8785):** descartado porque añade reglas de serialización de flotantes/escapes innecesarias cuando la entrada ya está controlada por nuestro dominio en Go.
- **Incluir la numeración ordinal en `normalized_heading`:** descartado porque contradice el caso principal de reordenamiento de cláusulas y produce falsos `Modified`.

## Consecuencias

- Las firmas prueban posesión de la clave privada, no intención humana; esto se documenta explícitamente en `SECURITY.md`.
- `author_id` como UUID opaco permite pseudonimizar `users` (Ley 1581) sin invalidar hashes históricos, pero prohíbe subir PII al cuerpo de cláusulas o mensajes de commit.
- Este ADR fue promovido de `proposed` a `accepted` al cerrar el hito `v0.1` (`SPEC-05`, 2026-12-20).
