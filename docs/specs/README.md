# Especificaciones (`docs/specs/`)

Índice único de las especificaciones SDD de `lexdag`. Consultar [`planning/sdd-process.md`](../../planning/sdd-process.md) para plantilla, ciclo de vida y calendario *Just-in-Time*.

> Actualizar este índice en el mismo cambio que crea o cambia de estado una spec. Ninguna tarea `ENG-nnn` puede empezar sin que su spec esté en estado `Aprobada` por el líder humano.

| Spec | Título | Estado | Hito / Etapa | Tareas |
| ---- | ------ | ------ | ------------ | ------ |
| [`SPEC-01`](./SPEC-01-scaffold-ci-y-base-oss.md) | Scaffold Go, CI y Base OSS | **Implementada** | `v0.1` — Etapa 1 | `ENG-010`, `ENG-011`, `ENG-012`, `ENG-013` |
| [`SPEC-02`](./SPEC-02-normalizacion-parser-fmt-y-referencias.md) | Normalización, Parser Estricto `goldmark`, `fmt` y Referencias | **Implementada** | `v0.1` — Etapa 2 | `ENG-020`, `ENG-021`, `ENG-022`, `ENG-023` |
| [`SPEC-03`](./SPEC-03-terminos-hashing-v1-y-firmas-ed25519.md) | `terms:` Tipado Exacto, Reglas Interdocumento, Hashing `v1` y Firmas Ed25519 | **Implementada** | `v0.1` — Etapa 3 | `ENG-030`, `ENG-031`, `ENG-032`, `ENG-033` |
| [`SPEC-04`](./SPEC-04-diff-lis-lca-merge-y-render.md) | Diff LIS $O(n \log n)$, LCA Defensivo, 3-Way Merge, `RenderDocument` y Benchmarks | **Implementada** | `v0.1` — Etapa 4 | `ENG-040`, `ENG-041`, `ENG-042`, `ENG-043` |
| [`SPEC-05`](./SPEC-05-cli-local-y-git-merge-driver.md) | CLI Local y *Git Merge Driver* | **Implementada** | `v0.1` — Etapa 5 | `ENG-050`, `ENG-051`, `ENG-052`, `ENG-053` |
| [`SPEC-06`](./SPEC-06-postgres-migraciones-rls-y-sqlc.md) | PostgreSQL, Migraciones `goose`, RLS (`memberships`) y `sqlc` | **Implementada** | `v0.2` — Etapa 6 | `ENG-060`, `ENG-061`, `ENG-062`, `ENG-063` |
| [`SPEC-07`](./SPEC-07-auth-sesiones-pats-rbac-csrf-y-huma.md) | Autenticación (Sesiones Opacas), PATs, RBAC, CSRF y Huma v2 | **Implementada** | `v0.2` — Etapa 7 | `ENG-070`, `ENG-071`, `ENG-072`, `ENG-073` |
| [`SPEC-08`](./SPEC-08-api-repos-ramas-commits-firmados-y-parse.md) | API de Repositorios, Ramas, Confirmaciones Firmadas, Claves Ed25519 y `/parse` `/format` | **Implementada** | `v0.2` — Etapa 8 | `ENG-080`, `ENG-081`, `ENG-082`, `ENG-083` |
| [`SPEC-09`](./SPEC-09-evidencias-s3-minio-y-dataset-seed.md) | Evidencias Trazables en S3/MinIO y Dataset Demostrativo (`just seed`) | **Implementada** | `v0.2` — Etapa 9 | `ENG-090`, `ENG-091`, `ENG-092`, `ENG-093` |
| [`SPEC-10`](./SPEC-10-prs-conflictos-sync-y-merge-gates.md) | Propuestas de Cambio (PRs), Sincronización con Conflictos y 4 Compuertas de Fusión (Merge Gates) con CAS | **Implementada** | `v0.2` — Etapa 10 | `ENG-100`, `ENG-101`, `ENG-102`, `ENG-103` |
| [`SPEC-11`](./SPEC-11-cli-remota.md) | CLI Remota (`lexdag` ↔ `lexdagd`) | **Implementada** | `v0.2` — Etapa 11 | `ENG-110`, `ENG-111`, `ENG-112`, `ENG-113` |
| [`SPEC-12`](./SPEC-12-ui-web-minima-gobernanza-hitl.md) | UI Web Mínima de Gobernanza HITL (*Warm Paper* Base) | **Implementada** | `v0.2` — Etapa 12 | `ENG-120`, `ENG-121`, `ENG-122`, `ENG-123` |
| [`SPEC-13`](./SPEC-13-outbox-transaccional-y-worker-pool.md) | Outbox Transaccional y Worker Pool Resiliente | **Implementada** | `v0.3` — Etapa 13 | `ENG-130`, `ENG-131`, `ENG-132`, `ENG-133` |
| [`SPEC-14`](./SPEC-14-rag-hibrido-y-deteccion-contradicciones.md) | Motor RAG Híbrido y Detección Asistida de Contradicciones | **Implementada** | `v0.3` — Etapa 14 | `ENG-140`, `ENG-141`, `ENG-142`, `ENG-143` |
| [`SPEC-15`](./SPEC-15-evaluacion-comparativa-rag.md) | Suite de Evaluación Comparativa RAG (*Full-Context Baseline* vs. FTS vs. Vector vs. RRF) | **Implementada** | `v0.3` — Etapa 15 | `ENG-150`, `ENG-151`, `ENG-152`, `ENG-153` |
| [`SPEC-16`](./SPEC-16-servidor-mcp-dual.md) | Servidor MCP Dual (`stdio` + `/mcp` Stateless), 6 Herramientas, Recursos `lexdag://` y Cierre de `P-3` | **Implementada** | `v0.3` — Etapa 16 | `ENG-160`, `ENG-161`, `ENG-162`, `ENG-163` |
| [`SPEC-17`](./SPEC-17-observabilidad-otel-y-despliegue-cloud.md) | Observabilidad OpenTelemetry, `Dockerfile` Multi-Stage y Despliegue Cloud Free-Tier | **Implementada** | `v1.0` — Etapa 17 | `ENG-170`, `ENG-171`, `ENG-172`, `ENG-173` |
| [`SPEC-18`](./SPEC-18-visor-editorial-warm-paper-e-historial.md) | Visor Editorial Completo *Warm Paper* e Historial (`web/`) | **Implementada** | `v1.0` — Etapa 18 | `ENG-180`, `ENG-181`, `ENG-182`, `ENG-183` |
| [`SPEC-19`](./SPEC-19-editor-codemirror-y-resolucion-conflictos.md) | Editor CodeMirror 6, Mutaciones Editoriales y Resolución Visual de Conflictos (`web/`) | **Implementada** | `v1.0` — Etapa 19 | `ENG-190`, `ENG-191`, `ENG-192`, `ENG-193` |
| [`SPEC-20`](./SPEC-20-grafo-dag-cloudflare-pages-y-e2e.md) | Grafo Interactivo Merkle DAG (`@xyflow/react`), Despliegue Cloudflare Pages (+ Functions) y Suite E2E Playwright | **Implementada** | `v1.0` — Etapa 20 | `ENG-200`, `ENG-201`, `ENG-202`, `ENG-203` |
