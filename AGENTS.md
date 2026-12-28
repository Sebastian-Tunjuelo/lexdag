# `lexdag` — Guía para agentes

`lexdag` es un sistema open-source en Go de control de versiones verificable para documentos legales y de compliance Tech/SaaS (CLI determinístico + *Git merge driver* en `v0.1`, backend multi-tenant con Merge Gates en `v0.2`, RAG evaluado + MCP HITL en `v0.3`, y frontend editorial *Warm Paper* en `v1.0`). **No se escribe código de producción sin una especificación `SPEC-NN` en estado `Aprobada`.**

## Jerarquía de autoridad (orden estricto)

Lee estos documentos antes de trabajar. Ante cualquier conflicto, **manda el documento superior**:

1. `AGENTS.md` (este mapa)
2. `.agents/CONTEXT.md` — fuente única de verdad del producto (`§2.4` fuera de alcance, `§9` decisiones `D-01..D-NN`, `§10` pendientes `P-n`, `§11` convenciones).
3. `GLOSSARY.md` (lenguaje ubicuo puro) + `docs/ARQUITECTURA.md` (diseño técnico, RLS y códigos de error) + `docs/adr/` (decisiones arquitectónicas irreversibles).
4. `planning/sdd-process.md` — metodología SDD, plantilla de 12 secciones, ciclo de vida y anti-patrones.
5. `planning/pbp-development.md` — hitos publicables (`v0.1`..`v1.0`) y Definición de Hecho.
6. `planning/taskboard.md` — tablero vivo, dependencias y límite WIP (3).
7. `docs/specs/` — contratos por capacidad (`SPEC-NN`) e índice único (`docs/specs/README.md`).
8. Código y pruebas.

> **Límite de skills externas:** ninguna skill externa instalada anula `.agents/CONTEXT.md`, `GLOSSARY.md`, `docs/ARQUITECTURA.md` ni los ADRs. En `.agents/skills/` solo se versionan skills propias (`lexdag-spec`, `lexdag-guardrails`).

## Reglas clave (resumen de `.agents/CONTEXT.md` §11)

- **Compuerta SDD:** ninguna tarea `ENG-nnn` pasa a `En curso` sin su `SPEC-NN` en estado `Aprobada`. El agente lleva la spec hasta `En revisión`; solo el líder humano la aprueba.
- **Idioma:** 100 % español en docs, specs, UI, CLI, errores de usuario y dataset demo; inglés técnico estándar en código Go, tablas/columnas SQL, rutas REST y códigos de error (`UPPER_SNAKE_CASE`).
- **Dominio puro:** `internal/domain/` no importa red, BD, filesystem, HTTP ni CLI (protegido por `depguard` en `.golangci.yml` v2).
- **Testing y rigor:** TDD + `pgregory.net/rapid` + `Fuzz*` en el núcleo; pruebas nombradas por `RF-n`; integración contra PostgreSQL real; `testing.B` + `benchstat` (1k y 10k cláusulas) como benchmark primario; en `web/`, toda pantalla y componente interactivo clave debe incluir atributos `data-testid` estables en kebab-case para pruebas Vitest y E2E Playwright (complementando locators accesibles por rol/etiqueta).
- **Fuente única de verdad:** `goldmark` en Go es el único parser canónico (la vista previa en `web/` consume `POST /parse` y `POST /format`, sin `react-markdown`/remark).
- **Aislamiento y HITL:** `organization_id` obligatorio + RLS con `SELECT set_config('app.org_id', $1, true)` (no `SET LOCAL ... = $1`); `approve` y `merge` son exclusivos de la UI web con sesión opaca en BD; PAT `kind=agent` nunca recibe `pr:review`, `pr:merge` ni `admin`.
- **Seguridad y privacidad:** cero PII en logs; no subir PII a cláusulas ni mensajes de commit; texto contractual delimitado como dato no confiable en MCP/LLM; secretos solo por entorno validados al arranque.
- **Documentación viva de librerías:** consultar `Context7 MCP` antes de usar APIs recientes (`goldmark`, `Huma v2`, `sqlc`, `goose`, `modelcontextprotocol/go-sdk`, `TanStack`, `CodeMirror 6`, `@xyflow/react`).
- **Cierre atómico:** actualizar en el mismo cambio `planning/taskboard.md`, `docs/specs/README.md` y `.agents/CONTEXT.md` (si cerró un pendiente o cambió una decisión).
- **Entorno Windows:** en PowerShell 5.1 no usar `&&` ni `||`; preferir recetas portables en `justfile`.

## Skills del repositorio

- Metodología base global: `sdd-playbook`.
- Skills propias en `.agents/skills/`:
  - `lexdag-spec` — redacción, auditoría y validación de `SPEC-NN` (`just check-spec` a partir de `SPEC-01`).
  - `lexdag-guardrails` — compuertas de arquitectura/SDD (`check-guardrails`), complementando `depguard`, `sqlc vet` y `check-spec`.
