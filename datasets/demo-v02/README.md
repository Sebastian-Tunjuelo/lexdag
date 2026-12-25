# Dataset demostrativo `demo-v02` (`lexdag`)

Este directorio contiene el corpus contractual sintético empleado por `just seed` (`lexdagd seed`) para inicializar un entorno local reproducible con PostgreSQL 17 y MinIO.

## Atribución y licencia (CC BY 4.0)

Los documentos canónicos (`csa-cloud.md`, `sla-cloud.md`, `dpa-cloud.md` y `nda-mutuo.md`) y la variante de borrador (`branches/propuesta-sla-2026/sla-cloud.md`) son traducciones y adaptaciones al español y al formato Markdown canónico de `lexdag` (encabezados ATX con `{#clause-id}` y frontmatter YAML con `terms:` tipados) derivadas de:

- **Common Paper Standard Agreements** (`CSA`, `DPA`, `Mutual-NDA`) — CC BY 4.0
- **Bonterms Standard Agreements** (`Cloud-Terms`, `Service-Level-Agreement`, `Data-Protection-Addendum`, `Mutual-NDA`) — CC BY 4.0

Consultar [`../../NOTICE`](../../NOTICE) para el detalle completo de atribución y cambios realizados.

## Contenido

- `csa-cloud.md` — Acuerdo de Servicios en la Nube (CSA).
- `sla-cloud.md` — Acuerdo de Nivel de Servicio (SLA).
- `dpa-cloud.md` — Anexo de Procesamiento de Datos (DPA).
- `nda-mutuo.md` — Acuerdo Mutuo de Confidencialidad (NDA).
- `.lexdag/rules.yaml` — Reglas interdocumento (`version: 1`) sin violaciones sobre la línea base.
- `branches/propuesta-sla-2026/sla-cloud.md` — Borrador de rama de trabajo listo para Pull Request (`SPEC-10`).
- `evidencias/resumen-auditoria-soc2-demo.txt` — Archivo sintético de evidencia sin datos personales reales (PII).

## Advertencia legal

Estos textos son **estrictamente demostrativos** y contienen datos ficticios sin PII. No constituyen asesoría legal ni son aptos para uso contractual real.
