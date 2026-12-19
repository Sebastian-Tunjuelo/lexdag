# `lexdag` — Taskboard

**Corte del 2026-12-19.** Bootstrap SDD + `ADR-0001..0004` (*Proposed*) completados tras el Spike empírico en Go. `SPEC-01` **`Implementada`** (`ENG-010..013` verificados localmente con `just ci`). `SPEC-02` **`Aprobada`** y lista para iniciar `ENG-020`.

## Reglas del tablero

- **Estados:** `Por hacer` · `En curso` · `Bloqueado` · `Hecho` *(el roadmap completo de specs futuras vive en [`planning/pbp-development.md`](./pbp-development.md) §2 para no duplicarlo aquí).*
- **Límite WIP:** máximo **3 tareas `En curso`**.
- **Regla SDD:** ninguna tarea `ENG-nnn` pasa a `En curso` sin su `SPEC-NN` en estado `Aprobada`.
- **Definición de Hecho:** ver [`planning/pbp-development.md`](./pbp-development.md) §4.

---

## En curso (máximo 3)

Ninguna tarea en curso (lista para iniciar `ENG-020` de `SPEC-02`).

---

## Bloqueado — esperando decisión

Ninguna tarea bloqueada.

---

## Por hacer — Hito activo (`v0.1`)

### `SPEC-02` *(aprobada 2026-12-19 — lista para ejecutar)*

| ID | Tarea | Spec | Prioridad | Dependencias |
| -- | ----- | ---- | --------- | ------------ |
| ENG-020 | Implementar `Normalize` (BOM/CRLF/NFC/trim) y parser estricto de frontmatter YAML (`RawTerm` con `UnmarshalYAML`) | `SPEC-02` | P0 | `SPEC-02`, `ENG-011` |
| ENG-021 | Implementar parser estricto `goldmark` (`WithAttribute`), preámbulo, cuerpo sin hijas y `StripOrdinalPrefix` | `SPEC-02` | P0 | `ENG-020` |
| ENG-022 | Implementar extracción de referencias `[texto](#id)`, `CheckDanglingRefs` y `FormatIDs` (`fmt`) | `SPEC-02` | P0 | `ENG-021` |
| ENG-023 | Completar suite TDD, propiedades `rapid` y `FuzzParseDocument` en `internal/domain/clause` | `SPEC-02` | P0 | `ENG-022` |

### Siguiente redacción JIT del hito `v0.1`

| ID | Tarea | Spec | Prioridad | Dependencias |
| -- | ----- | ---- | --------- | ------------ |
| SPEC-03 | Redactar `SPEC-03` (`terms:` tipado exacto, hashing `v1` incl. `level` y firmas Ed25519) mientras se implementa `SPEC-02` | `SPEC-03` | P0 | `SPEC-02` |

> Para el catálogo completo de specs futuras (`SPEC-03..SPEC-20`) consultar [`planning/pbp-development.md`](./pbp-development.md) §2.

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
