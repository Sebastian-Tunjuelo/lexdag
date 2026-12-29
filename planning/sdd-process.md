# `lexdag` — Proceso de desarrollo: Spec-Driven Development (SDD)

> **Propósito.** Definir cómo se construye `lexdag`: qué es una especificación, dónde vive, quién la aprueba, su ritmo *Just-in-Time* y cómo se integra con pruebas, ADRs y el taskboard.
>
> Jerarquía de autoridad en [`AGENTS.md`](../AGENTS.md). Documentos hermanos: [`docs/ARQUITECTURA.md`](../docs/ARQUITECTURA.md), [`planning/pbp-development.md`](./pbp-development.md), [`planning/taskboard.md`](./taskboard.md). Fuente de verdad: [`.agents/CONTEXT.md`](../.agents/CONTEXT.md).

---

## 1. Principio central

**La especificación se escribe, se revisa y se aprueba antes de escribir código de producción.** El código implementa la spec, las pruebas verifican la spec y el taskboard rastrea la spec. La única excepción es un **spike** aislado declarado explícitamente (como el directorio temporal `spike/`, retirado tras `v1.0`).

## 2. Reglas de tamaño y caja de tiempo

- Cada `SPEC-NN` cubre una capacidad atómica ejecutable en **1–2 sesiones enfocadas** (legible en `< 20 min`).
- **Control de tiempo:** si una SPEC supera **1.5×** su caja de tiempo, se recortan elementos opcionales antes de seguir.
- Nombres de archivo en `kebab-case` sin tildes dentro de `docs/specs/`.

## 3. Estructura de `docs/specs/`

```text
docs/specs/
├── README.md        # Único índice de specs creadas y su estado
├── _template.md     # Plantilla obligatoria de 12 secciones
├── SPEC-01-scaffold-ci-y-base-oss.md
├── SPEC-02-normalizacion-parser-fmt-y-referencias.md
└── ...
```

Las 12 secciones son obligatorias. Si una no aplica, se escribe `"No aplica — <motivo concreto>"`; nunca se elimina. Cada `RF-n` lleva al menos un criterio `**Dado** ... **Cuando** ... **Entonces** ...` verificable y aparece citado **individualmente** (sin rangos) en §9 Pruebas.

## 4. Ciclo de vida de una spec

```mermaid
flowchart LR
  B[Borrador] --> R[En revisión]
  R -->|cambios| B
  R -->|aprobación humana| A[Aprobada]
  A --> I[Implementada]
  I --> V[Verificada]
  A -->|cambio de alcance| R
  V -->|reemplazada| O[Obsoleta]
```

| Estado | Quién puede cambiarlo |
|---|---|
| `Borrador` → `En revisión` | Persona o agente tras validar con `just check-spec` |
| `En revisión` → `Aprobada` | **Solo el líder humano** (cero preguntas bloqueantes) |
| `Aprobada` → `Implementada` | Quien cierra la última tarea `ENG` asociada |
| `Implementada` → `Verificada` | Quien acredita §9 en verde en CI / validación operativa |
| `Verificada` → `Obsoleta` | Quien crea la spec sustituta |

## 5. Calendario de redacción (Just-in-Time)

Solo se redactan `SPEC-01` y `SPEC-02` al arranque. La `SPEC-(N+1)` se redacta mientras se implementa la `SPEC-N`.

| Hito | Specs | Pendientes de `CONTEXT.md` §10 que cierra |
|---|---|---|
| `v0.1` | `SPEC-01`..`SPEC-05` | — |
| `v0.2` | `SPEC-06`..`SPEC-12` | `P-1` (`SPEC-06`), `P-2` (`SPEC-08`) |
| `v0.3` | `SPEC-13`..`SPEC-16` | `P-3` (`SPEC-16`) |
| `v1.0` | `SPEC-17`..`SPEC-20` | — |

## 6. Relación con pruebas, PRs y cierre atómico

- **Pruebas:** cada criterio `Dado/Cuando/Entonces` se convierte en pruebas nombradas por `RF-n`.
- **Cierre atómico:** al cerrar una spec o tarea relevante, actualizar [`planning/taskboard.md`](./taskboard.md), [`docs/specs/README.md`](../docs/specs/README.md) y [`.agents/CONTEXT.md`](../.agents/CONTEXT.md) (solo si cambió una decisión o cerró un pendiente) en el mismo cambio.
- **PRs:** usar [`.github/pull_request_template.md`](../.github/pull_request_template.md).

## 7. Anti-patrones

- Escribir las 20 specs de golpe antes de `SPEC-01`.
- Iniciar código mientras la spec está `En revisión`.
- Mezclar dos ecosistemas (p. ej., CLI Go + frontend React) en una sola spec.
- Copiar párrafos de `CONTEXT.md` o `ARQUITECTURA.md` en vez de enlazarlos.
- Usar rangos (`RF-1 a RF-5`) en §9 Pruebas o aprobar con preguntas bloqueantes abiertas.
- Implementar algo listado en `.agents/CONTEXT.md` §2.4.
