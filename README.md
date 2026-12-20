# `lexdag`

Sistema open-source en Go de **control de versiones verificable para documentos legales y de compliance Tech/SaaS** (NDAs, SLAs, CSAs, DPAs), orientado a versionado estructural por cláusula, hashing canónico verificable, *Git merge driver* determinístico, gobernanza con Merge Gates *fail-closed*, RAG evaluado y MCP con control humano real (*human-in-the-loop*).

> **Aviso legal:** `lexdag` es una herramienta técnica de gestión y trazabilidad documental. **No constituye asesoría legal** (*not legal advice*).

## Estado actual

Proyecto desarrollado bajo metodología **Spec-Driven Development (SDD)** — hito **`v0.1` completado** (núcleo determinístico en Go + CLI local `lexdag` + *Git merge driver*, `ADR-0001` y `ADR-0002` en estado `accepted`).

- Arquitectura técnica: [`docs/ARQUITECTURA.md`](./docs/ARQUITECTURA.md)
- Roadmap por hitos (`v0.1`..`v1.0`): [`planning/pbp-development.md`](./planning/pbp-development.md)
- Especificaciones activas: [`docs/specs/README.md`](./docs/specs/README.md)
- Lenguaje ubicuo: [`GLOSSARY.md`](./GLOSSARY.md)
- Seguridad y modelo de amenazas: [`SECURITY.md`](./SECURITY.md)

## Uso del CLI (`v0.1`)

Requiere Go `1.27+`. Compila el binario único:

```bash
go build -o lexdag ./cmd/lexdag
```

Subcomandos disponibles (todos soportan `--json` y códigos de salida determinísticos: `0` éxito, `1` hallazgo/conflicto/diferencia de dominio, `2` error de invocación o E/S):

```bash
lexdag fmt [--write|-w | --check] <ruta...|->
lexdag diff [--exit-code] [--rules-base <r1.yaml>] [--rules-target <r2.yaml>] <base.md> <target.md>
lexdag check [--rules <path>] <ruta...>
lexdag keygen --out <dir-o-prefijo> [--force]
lexdag verify [rutas...] [--rules <path>] [--expected-hash <sha256>]
              [--commit <commit.json> --public-key <pub.pem> [--tree <ruta>] [--mode live|historical] [--revoked-at <rfc3339>] [--server-received-at <rfc3339>]]
lexdag merge-driver <base:%O> <ours:%A> <theirs:%B> [marker-size:%L] [pathname:%P]
```

> Por diseño *human-in-the-loop* (`ADR-0003`), el CLI **no** incluye `approve`, `merge`, `push`, `pull` ni `clone`.

### Ejemplo con los fixtures demostrativos (`datasets/demo-v01/`)

```bash
lexdag check datasets/demo-v01/
lexdag verify datasets/demo-v01/ --json
```

### Configuración del *Git merge driver*

En `.git/config`:

```ini
[merge "lexdag"]
    name = Driver de fusion semantica lexdag
    driver = lexdag merge-driver %O %A %B %L %P
```

En `.gitattributes` (acotado al directorio de contratos para no afectar `README.md`):

```text
contratos/**/*.md merge=lexdag
```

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
