# `lexdag` — Taskboard

**Corte del 2026-12-20.** Bootstrap SDD + `ADR-0001..0004` (*Proposed*) completados tras el Spike empírico en Go. `SPEC-01`, `SPEC-02`, `SPEC-03` y `SPEC-04` **`Implementada`** (`just ci` en verde incl. `govulncheck`, propiedades `rapid` y benchmarks 1k/10k con `benchstat`). **`SPEC-05`** redactada en estado **`En revisión`** esperando aprobación humana antes de iniciar `ENG-050..053`.

## Reglas del tablero

- **Estados:** `Por hacer` · `En curso` · `Bloqueado` · `Hecho` *(el roadmap completo de specs futuras vive en [`planning/pbp-development.md`](./pbp-development.md) §2 para no duplicarlo aquí).*
- **Límite WIP:** máximo **3 tareas `En curso`**.
- **Regla SDD:** ninguna tarea `ENG-nnn` pasa a `En curso` sin su `SPEC-NN` en estado `Aprobada`.
- **Definición de Hecho:** ver [`planning/pbp-development.md`](./pbp-development.md) §4.

---

## En curso (máximo 3)

Ninguna tarea en curso (`ENG-050..053` no pueden pasar a `En curso` hasta que el líder humano apruebe `SPEC-05`).

---

## Bloqueado — esperando decisión

| ID | Tarea | Spec | Motivo |
| -- | ----- | ---- | ------ |
| SPEC-05 | Revisión y aprobación humana de `SPEC-05` (`En revisión` → `Aprobada`) | [`SPEC-05`](../docs/specs/SPEC-05-cli-local-y-git-merge-driver.md) | Compuerta SDD + confirmación de preguntas no bloqueantes (PEM PKCS#8 `0600` local, `DUPLICATE_DOC_KEY` y `datasets/demo-v01/`) |

---

## Por hacer — Hito activo (`v0.1`)

### Implementación `SPEC-05` (habilitada al aprobar `SPEC-05`)

| ID | Tarea | Spec | Prioridad | Dependencias |
| -- | ----- | ---- | --------- | ------------ |
| ENG-050 | Binario `cmd/lexdag` + `internal/cli` (`spf13/cobra`, `--json`, exit codes, exclusiones HITL) y subcomandos `fmt` y `diff` | `SPEC-05` | P0 | `SPEC-05` (`Aprobada`), `ENG-043` |
| ENG-051 | Subcomandos `check` (gramática, `doc_key` único, refs y `.lexdag/rules.yaml`), `keygen` (PEM `0600`/`0644`) y `verify` (hashes y Ed25519 `v*`) | `SPEC-05` | P0 | `ENG-050`, `ENG-033` |
| ENG-052 | Subcomando `merge-driver` (protocolo Git `%O %A %B [%L] [%P]`, escritura segura en `%A` y marcadores `(ours, base, theirs)`) | `SPEC-05` | P0 | `ENG-050`, `ENG-042` |
| ENG-053 | Fixtures CC BY 4.0 en `datasets/demo-v01/`, tests integración `git merge` real (escenario estrella + conflicto), docs en `README.md` y `ADR-0001..0002` → `Accepted` | `SPEC-05` | P0 | `ENG-051`, `ENG-052` |

> Todas las specs del hito `v0.1` (`SPEC-01..SPEC-05`) están redactadas. Para el catálogo completo de specs futuras (`SPEC-06..SPEC-20`) consultar [`planning/pbp-development.md`](./pbp-development.md) §2.

---

## Hecho

| ID | Tarea | Fecha |
| -- | ----- | ----- |
| DOC-00 | Spike empírico en Go ([`spike/`](../spike/)): 8/8 tests PASS + benchmark 1,000 cláusulas (18.8 ms/op) | 2026-12-19 |
| DOC-01 | Bootstrap SDD + OSS (`LICENSE`, `NOTICE`, `SECURITY.md`, `GLOSSARY.md`, `AGENTS.md`, `.agents/CONTEXT.md`, `docs/ARQUITECTURA.md`, `planning/*`, `lexdag-spec`) | 2026-12-19 |
| DOC-02 | Redacción de `ADR-0001..0004` en estado `Proposed` respaldados por el Spike | 2026-12-19 |
| SPEC-00 | Creación de `docs/specs/_template.md` y `docs/specs/README.md` | 2026-12-19 |
| DOC-03 | Auditoría profunda y saneamiento integral (20 SPECs con UI HITL en `v0.2`, cierre de brechas en `ADR-0001..0004`, `ARQUITECTURA.md`, `SPEC-01`, `SPEC-02`) | 2026-12-19 |
| DOC-04 | Auditoría estructural y optimización final: retiro de `docs/research/`, `tools.mod` aislado, Ed25519 en `audit_logs`, aclaración `sync`/aprobación, limpieza de duplicaciones en `CONTEXT.md`/`taskboard.md`/`pbp-development.md`, recorte a 4 skills JIT y avisos de obsolescencia en `spike/` | 2026-12-19 |
| SPEC-01 | Revisión y aprobación humana de `SPEC-01` (con micro-ajustes finales) | 2026-12-19 |
| SPEC-02 | Revisión y aprobación humana de `SPEC-02` (con micro-ajustes finales) | 2026-12-19 |
| ENG-010 | Instalación local `golangci-lint` v2.16.0 + `mingw` (GCC 16.2.0); `git init -b main`, `go.mod` (`go 1.27`), `tools.mod` + `tools.sum`, `.gitattributes`, `.gitignore` | 2026-12-19 |
| ENG-011 | `justfile` portable (`check-spec`, `lint`, `test`, `vuln`, `ci`) y `.golangci.yml` v2 (`depguard` `list-mode: original` verificado empíricamente) | 2026-12-19 |
| ENG-012 | `cmd/guardrails` (`check-spec` + tests `RF-1..RF-7`) y `.github/workflows/ci.yml` | 2026-12-19 |
| ENG-013 | `README.md` inicial con disclaimer legal, verificación de base OSS y aislamiento de `spike/` | 2026-12-19 |
| ENG-020 | `Normalize` (BOM/CRLF/CR/NFC/trim) y frontmatter YAML estricto (`RawScalar` + `rawFrontmatter`/`rawTermInput` con `KnownFields(true)`) en `internal/domain/clause` | 2026-12-19 |
| ENG-021 | Parser estricto `goldmark` reutilizable (`WithAttribute`, `extension.Table`), preámbulo, cuerpo padre sin hijas y `StripOrdinalPrefix` seguro ante cardinales | 2026-12-19 |
| ENG-022 | Extracción de referencias cruzadas (`PreambleLinks`/`Clause.Links`, `#preambulo`, tablas/encabezados/formato anidado), `CheckDanglingRefs` y `FormatIDs` idempotente | 2026-12-19 |
| ENG-023 | Suite TDD `RF-1..RF-7`, propiedades `pgregory.net/rapid` y `FuzzParseDocument` (`RF-8`, 242k execs sin crashes) en `internal/domain/clause` | 2026-12-19 |
| SPEC-03 | Revisión y aprobación humana de `SPEC-03` (`INVALID_RULES_FILE` en `ARQUITECTURA.md` §7 y catálogo ISO-4217 v1) | 2026-12-20 |
| ENG-030 | `terms:` tipado exacto (`ParseTerm`, `NormalizeTerms`, `CompareTerms` sin `float64`, ISO-4217 v1) en `internal/domain/dag` | 2026-12-20 |
| ENG-031 | Parseo estricto, `HashRulesV1` y `EvaluateRules` para `.lexdag/rules.yaml` en `internal/domain/dag` | 2026-12-20 |
| ENG-032 | Hashing canónico `v1` (`HashPreambleV1`, `HashClauseV1`, `HashDocV1` incl. `level` y validación defensiva, `HashTreeV1`, `HashCommit`) | 2026-12-20 |
| ENG-033 | Ed25519 (`GenerateKeyPair`, `KeyID`, `SignCommit`, `VerifyCommit` `v*` + anti-*backdating* incl. rechazo `time.Time{}`), TDD `RF-1..RF-6`, `rapid` y fuzzing (`FuzzParseTerm` / `FuzzParseRules`) | 2026-12-20 |
| SPEC-04 | Revisión y aprobación humana de `SPEC-04` (`NO_COMMON_ANCESTOR` e `INVALID_COMMIT_GRAPH` en `ARQUITECTURA.md` §7 y `benchstat` en `tools.mod` + `just bench`) | 2026-12-20 |
| ENG-040 | `DiffDocuments` (LIS $O(n \log n)$ ortogonal, `LevelChanged`, `PreambleChanged`, `TermChanges`) y `DiffTrees` (`RulesChanged`) en `internal/domain/dag/diff.go` | 2026-12-20 |
| ENG-041 | `FindLCA` defensivo sobre `CommitGraph`/`MemoryCommitGraph` (DFS iterativo 3 colores: `MULTIPLE_LCA_DETECTED`, `NO_COMMON_ANCESTOR`, `INVALID_COMMIT_GRAPH`) en `internal/domain/dag/lca.go` | 2026-12-20 |
| ENG-042 | `RenderDocument` (`render.go`, escape YAML seguro e invariante ATX) y `ThreeWayMerge` (`merge.go`, todos los niveles, `delete-parent`, ciclos, orden y delta relativo `Level`) | 2026-12-20 |
| ENG-043 | Suite TDD `RF-1..RF-6`, propiedades `rapid` (`RF-7`) y benchmarks `testing.B` 1k/10k (`benchstat` en `tools.mod`) | 2026-12-20 |
