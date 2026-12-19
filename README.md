# `lexdag`

Sistema open-source en Go de **control de versiones verificable para documentos legales y de compliance Tech/SaaS** (NDAs, SLAs, CSAs, DPAs), orientado a versionado estructural por cláusula, hashing canónico verificable, *Git merge driver* determinístico, gobernanza con Merge Gates *fail-closed*, RAG evaluado y MCP con control humano real (*human-in-the-loop*).

> **Aviso legal:** `lexdag` es una herramienta técnica de gestión y trazabilidad documental. **No constituye asesoría legal** (*not legal advice*).

## Estado actual

Proyecto desarrollado bajo metodología **Spec-Driven Development (SDD)** — hito activo: **`v0.1`** (núcleo determinístico en Go + CLI local + *Git merge driver*).

- Arquitectura técnica: [`docs/ARQUITECTURA.md`](./docs/ARQUITECTURA.md)
- Roadmap por hitos (`v0.1`..`v1.0`): [`planning/pbp-development.md`](./planning/pbp-development.md)
- Especificaciones activas: [`docs/specs/README.md`](./docs/specs/README.md)
- Lenguaje ubicuo: [`GLOSSARY.md`](./GLOSSARY.md)
- Seguridad y modelo de amenazas: [`SECURITY.md`](./SECURITY.md)

## Comandos locales

Requiere Go `1.27+`, `just`, `golangci-lint` v2 y `gcc` (en Windows para `-race`).

```bash
just --list      # Listar tareas disponibles
just check-spec  # Validar especificaciones SDD en docs/specs/
just lint        # Ejecutar golangci-lint v2 (incluye depguard)
just test        # Ejecutar pruebas con -race
just vuln        # Ejecutar govulncheck vía tools.mod aislado
just ci          # Ejecutar todas las compuertas locales
```

## Licencias y contribuciones

- Código fuente bajo licencia **Apache-2.0**: [`LICENSE`](./LICENSE).
- Datasets demostrativos adaptados bajo **CC BY 4.0** (uso estrictamente demostrativo): [`NOTICE`](./NOTICE).
- Plantilla de Pull Request y trazabilidad SDD: [`.github/pull_request_template.md`](./.github/pull_request_template.md).
- Reporte de vulnerabilidades: [`SECURITY.md`](./SECURITY.md).
