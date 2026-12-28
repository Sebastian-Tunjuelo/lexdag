---
name: lexdag-guardrails
description: "Compuertas automatizadas de arquitectura, RLS, inmutabilidad de auditoría, exclusiones HITL del CLI y disciplina SDD en lexdag."
---

# lexdag-guardrails

Skill propia del repositorio `lexdag` para ejecutar y diagnosticar de forma coordinada las cinco barreras de defensa estática del proyecto antes de abrir un PR o cerrar una `SPEC-NN`.

## Las 5 compuertas coordinadas

1. **`depguard` (`.golangci.yml` v2 — `just lint`)**
   - Garantiza que `internal/domain/` permanezca 100 % puro (sin red, BD, filesystem, HTTP ni CLI).
   - Permite `pgregory.net/rapid` únicamente en `*_test.go`.
2. **`sqlc vet` (`sqlc.yaml` — `just sqlc-vet`)**
   - Reglas CEL estáticas sin requerir BD viva:
     - `no-set-local`: prohíbe `SET LOCAL` en consultas.
     - `no-select-star`: defensa en profundidad en `sqlc.yaml` (en `sqlc v1.31.1`, el compilador expande `SELECT *` antes de evaluar CEL sobre `query.sql`, por lo que el bloqueo efectivo sobre el SQL crudo vive en `check-guardrails` vía `select-star-prohibido`).
     - `no-audit-logs-mutation`: prohíbe `UPDATE`, `DELETE FROM` y `TRUNCATE` sobre `audit_logs`.
3. **`check-spec` (`cmd/guardrails check-spec` — `just check-spec`)**
   - Valida las 12 secciones de cada `SPEC-NN`, cabecera obligatoria, formato `Dado/Cuando/Entonces`, citas individuales `RF-n` sin rangos en §9 y ausencia de preguntas bloqueantes cuando `Estado` es `Aprobada`.
4. **`check-guardrails` (`cmd/guardrails check-guardrails` — `just check-guardrails`)**
   - **`set-local-prohibido`:** detecta `SET LOCAL` combinado con `app.org_id` en `.sql` y `.go` de producción (ignorando comentarios).
   - **`select-star-prohibido`:** bloquea `SELECT *` y `RETURNING *` en los archivos crudos `internal/storage/postgres/queries/*.sql` (complementando a `sqlc vet`, que ya recibió el `*` expandido).
   - **`rls-faltante`:** toda tabla con columna `organization_id` en `internal/storage/postgres/migrations/*.sql` debe declarar `ENABLE ROW LEVEL SECURITY`, `FORCE ROW LEVEL SECURITY` y política con `NULLIF(current_setting('app.org_id', true), '')::uuid`, o estar en la lista cerrada de `ADR-0004` (`memberships`, `personal_access_tokens`, `outbox_jobs`).
   - **`audit-logs-inmutable`:** verifica `REVOKE UPDATE, DELETE` para `lexdag_app` y trigger `BEFORE UPDATE OR DELETE ON audit_logs`.
   - **`cli-comando-prohibido`:** inspecciona el AST de `internal/cli` y `cmd/lexdag` para impedir registrar `approve`, `merge`, `review`, `push`, `pull` o `clone`.
   - **`sqlc-config-invalida`:** valida `version: "2"`, `sql_package: "pgx/v5"` y reglas `vet` declaradas/activas en `sqlc.yaml`.
   - **`web-dependencia-prohibida`:** cuando exista `web/package.json`, prohíbe `react-markdown`, `remark*`, `rehype*`, `marked`, `markdown-it`, `showdown` y `micromark` (fuente única en Go vía `POST /parse` y `POST /format`).
   - **`pgvector-index-prohibido`:** prohíbe índices aproximados `USING hnsw` o `USING ivfflat` en `internal/storage/postgres/migrations/*.sql` (v1 usa scan exacto filtrado).
   - **`mcp-tool-prohibida`:** inspecciona el AST de `internal/mcpserver/` para impedir registrar cualquier `mcp.Tool` cuyo `Name` contenga `approve`, `merge`, `review` o `admin` (barrera HITL de `ADR-0003`).
5. **`check-e2e-quality` (`cmd/guardrails check-e2e-quality` — `just check-e2e-quality`)**
   - Audita `web/e2e/` (ignorando comentarios `//` y `/* ... */`) con 7 reglas anti-flakiness:
     - `e2e-sin-pruebas`: exige al menos un archivo `*.spec.ts` en `web/e2e/`.
     - `e2e-wait-for-timeout-prohibido`: prohíbe `waitForTimeout(`.
     - `e2e-force-true-prohibido`: prohíbe `force: true`.
     - `e2e-only-o-skip-prohibido`: prohíbe `test.only`, `test.describe.only`, `test.skip` y `test.fixme`.
     - `e2e-networkidle-prohibido`: prohíbe `'networkidle'` / `"networkidle"`.
     - `e2e-selector-fragil-prohibido`: prohíbe `xpath=`, `locator('//')`, `:nth-child(`, `:nth-of-type(` y `page.evaluate(`.
     - `e2e-sin-asercion`: exige al menos una llamada a `expect(` en cada `*.spec.ts`.

## Flujo recomendado

- Pipeline rápido sin BD: `just ci` (`check-spec`, `check-guardrails`, `sqlc-vet`, `lint`, `test`, `vuln`).
- Verificación completa con PostgreSQL 17 real: `just db-up`, `just migrate-up`, `just test-integration`.
- Verificación frontend y E2E: `just web-ci` (incluye `check-e2e-quality`) y `just web-e2e`.
- Nunca silenciar una regla de `check-guardrails` ni ampliar `rlsExceptions` sin aprobar primero una decisión nueva en `.agents/CONTEXT.md` §9 y el ADR correspondiente.
