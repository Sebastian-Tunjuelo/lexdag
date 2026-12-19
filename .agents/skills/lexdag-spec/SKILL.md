---
name: lexdag-spec
description: "Especialización de sdd-playbook para redactar, auditar y validar especificaciones SPEC-NN de lexdag antes de escribir código."
---

# lexdag-spec

Skill propia del repositorio `lexdag` derivada de `sdd-playbook` (Modo 2). Úsala siempre que redactes, revises o audites una especificación en `docs/specs/SPEC-NN-*.md`.

## Fuentes vivas a leer antes de redactar o auditar

1. [`.agents/CONTEXT.md`](../../../.agents/CONTEXT.md) — alcance (§2), fuera de alcance (§2.4), decisiones `D-01..D-15` (§9), pendientes `P-1..P-3` (§10) y convenciones (§11).
2. [`GLOSSARY.md`](../../../GLOSSARY.md) — vocabulario canónico del dominio.
3. [`docs/ARQUITECTURA.md`](../../../docs/ARQUITECTURA.md) — módulos, RLS, auth, flujos y catálogo de códigos de error.
4. [`docs/adr/`](../../../docs/adr/) — ADRs vigentes (`Proposed` o `Accepted`).
5. [`planning/sdd-process.md`](../../../planning/sdd-process.md) — plantilla de 12 secciones y ciclo de vida.
6. [`planning/taskboard.md`](../../../planning/taskboard.md) y [`docs/specs/README.md`](../../../docs/specs/README.md) — tareas y dependencias.

## Banderas rojas específicas de `lexdag`

Detener y corregir o reportar si una spec incurre en cualquiera de estos puntos:

- Incluye elementos bloqueados por `.agents/CONTEXT.md` §2.4 (`.docx`/PDF, `.lexdag/` + `push`/`pull`, `approve`/`merge` en CLI, diff3 intra-cláusula, HNSW en v1, `react-markdown`/remark en `web/`).
- Usa `SET LOCAL app.org_id = $1` en lugar de `SELECT set_config('app.org_id', $1, true)`.
- Pone `outbox_jobs` o lookups pre-tenant dentro de RLS sin documentar cómo reclama tareas el worker o cómo resuelve el login.
- Permite que un PAT `kind=agent` ejecute `approve`/`merge` o reciba `pr:review`, `pr:merge` o `admin`.
- Reintroduce efectos secundarios en métodos `GET` (el re-disparo de checks va en `POST .../checks/retry`).
- Introduce un import de infraestructura dentro de `internal/domain/`.
- Usa rangos en §9 Pruebas (`RF-1 a RF-5`) en lugar de citar cada `RF-n` individualmente.
- Marca una spec como `Aprobada` (solo el líder humano puede hacerlo) o deja preguntas bloqueantes abiertas.
- Copia párrafos completos de `CONTEXT.md` o `ARQUITECTURA.md` en lugar de enlazarlos.

## Validación automatizada

- A partir de `SPEC-01`, ejecutar `just check-spec` (`go run ./cmd/guardrails check-spec`) y exigir salida `0` antes de proponer `En revisión`.
- Entregar siempre al líder humano: archivos tocados, salida del validador, preguntas abiertas (con propuesta), concreciones nuevas y recordatorio de no escribir código hasta aprobación.
