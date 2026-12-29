# `lexdag`

Sistema open-source en Go de **control de versiones verificable para documentos legales y de compliance Tech/SaaS** (NDAs, SLAs, CSAs, DPAs), orientado a versionado estructural por cláusula, hashing canónico verificable, *Git merge driver* determinístico, gobernanza con Merge Gates *fail-closed*, RAG evaluado y MCP con control humano real (*human-in-the-loop*).

> **Aviso legal:** `lexdag` es una herramienta técnica de gestión y trazabilidad documental. **No constituye asesoría legal** (*not legal advice*).

## Estado actual

Proyecto desarrollado bajo metodología **Spec-Driven Development (SDD)** — **hitos `v0.1` (`SPEC-01..SPEC-05`), `v0.2` (`SPEC-06..SPEC-12`), `v0.3` (`SPEC-13..SPEC-16`) y `v1.0` (`SPEC-17..SPEC-20`) completados**; **`ADR-0001..ADR-0006` en estado `accepted`**. Sin pendientes abiertos.

- Arquitectura técnica: [`docs/ARQUITECTURA.md`](./docs/ARQUITECTURA.md)
- Roadmap por hitos (`v0.1`..`v1.0`): [`planning/pbp-development.md`](./planning/pbp-development.md)
- Especificaciones activas: [`docs/specs/README.md`](./docs/specs/README.md)
- Lenguaje ubicuo: [`GLOSSARY.md`](./GLOSSARY.md)
- Seguridad y modelo de amenazas: [`SECURITY.md`](./SECURITY.md)
- Despliegue cloud y observabilidad OpenTelemetry: [`docs/DESPLIEGUE.md`](./docs/DESPLIEGUE.md)

## Uso del CLI (`v0.1` local + `v0.2`/`v0.3` remoto y MCP)

Requiere Go `1.27+`. Compila el binario único:

```bash
go build -o lexdag ./cmd/lexdag
```

Subcomandos locales `v0.1` (todos soportan `--json` y códigos de salida determinísticos: `0` éxito, `1` hallazgo/conflicto/diferencia de dominio, `2` error de invocación o E/S):

```bash
lexdag fmt [--write|-w | --check] <ruta...|->
lexdag diff [--exit-code] [--rules-base <r1.yaml>] [--rules-target <r2.yaml>] <base.md> <target.md>
lexdag check [--rules <path>] <ruta...>
lexdag keygen --out <dir-o-prefijo> [--force]
lexdag verify [rutas...] [--rules <path>] [--expected-hash <sha256>]
              [--commit <commit.json> --public-key <pub.pem> [--tree <ruta>] [--mode live|historical] [--revoked-at <rfc3339>] [--server-received-at <rfc3339>]]
lexdag merge-driver <base:%O> <ours:%A> <theirs:%B> [marker-size:%L] [pathname:%P]
```

Subcomandos remotos `v0.2` y `v0.3` contra `lexdagd` (autenticación exclusivamente con PAT guardado en el keychain del SO o `LEXDAG_TOKEN`; metadatos no sensibles en `config.json` `0600`):

```bash
lexdag auth login --server <url> [--token-stdin] [--repo <uuid|slug>] [--key <priv.pem>]
lexdag auth status | logout | keys register|list|revoke
lexdag repo create|list|view|update
lexdag branch create|list|view|delete
lexdag commit --branch <rama> -m <msg> [--sign] [--key <priv.pem>] [--delete <doc_key>...] [--rules <path> | --delete-rules] [rutas...]
lexdag blame <doc_key> [<clause_id>] [--branch <rama>] [--limit <n>]
lexdag evidence add-clause-ref|upload|list|view|download
lexdag pr create|list|view|update|diff|sync|citation add|list|remove|checks [--retry]|gates
lexdag search <consulta> [--branch <rama>] [--mode hybrid|fts|vector] [--limit <n>]
lexdag verify --remote-commit <commit-hash> [--repo <uuid|slug>]
lexdag mcp serve [--skip-warmup] [--warmup-timeout 10s]
```

> Por diseño *human-in-the-loop* (`ADR-0003`), el CLI **no** incluye `approve`, `merge`, `review`, `push`, `pull` ni `clone`. La aprobación y fusión de PRs se realizan únicamente desde la interfaz web.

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
just ci             # Ejecutar todas las compuertas locales Go
just eval-rag       # Ejecutar evaluación comparativa RAG (full_context vs fts/vector/rrf)
just check-e2e-quality # Validar reglas anti-flakiness de la suite Playwright (web/e2e/)
just web-install    # Instalar dependencias de web/ con npm ci
just web-gen-api    # Regenerar OpenAPI 3.1 offline (lexdagd openapi) y schema.d.ts
just web-dev        # Levantar UI web editorial y HITL en http://localhost:5173
just web-ci         # Verificar no-drift OpenAPI, check-e2e-quality, typecheck, Vitest y build
just web-e2e        # Ejecutar suite E2E Playwright en Chromium contra stack real
just obs-up         # Levantar grafana/otel-lgtm local (http://localhost:3000)
just obs-down       # Detener grafana/otel-lgtm local
just docker-build   # Construir imagen multi-stage nonroot de lexdagd
```

## Workspace editorial *Warm Paper*, Grafo DAG y E2E (`web/`, `v1.0`)

Aplicación React 19 + Vite + TypeScript estricto + Tailwind CSS v4 + `shadcn/ui` + TanStack Router/Query + CodeMirror 6 + `@xyflow/react` en estética *Warm Paper* (fuentes `Newsreader`, `DM Sans` y `JetBrains Mono` autoalojadas). Consume `lexdagd` mediante proxy local en desarrollo o **Cloudflare Pages Functions** (`/api/*` y `/healthz`) en producción, manteniendo cookies *first-party* `HttpOnly` y cabecera `X-LexDAG-CSRF: 1`, sin almacenamiento de sesiones en `localStorage` ni segundo parser Markdown en JavaScript. En `v1.0`, el visor editorial presenta `normalized_body` como texto canónico plano (`whitespace-pre-wrap`) provisto por el parser Go (`D-14`), sin renderizado HTML de tablas, enlaces ni código inline Markdown.

- **Grafo interactivo Merkle DAG (`/orgs/:orgId/repos/:repoId/graph`):** layout puro y determinístico (`main` en carril `0`, ramas divergentes en carriles `>= 1`), aristas diferenciadas para primer/segundo padre, índice accesible por teclado y verificación Ed25519 exclusivamente bajo demanda (`D-17`).
- **Cloudflare Pages + Pages Functions:** proxy *fail-closed* (`web/functions/_lib/proxy.ts`), allowlist estricta (`/api/v1/*` y `/healthz`, sin exponer `/mcp`), `_routes.json`, `_headers` y `wrangler.toml` documentados en [`docs/DESPLIEGUE.md`](./docs/DESPLIEGUE.md).
- **Testing y `data-testid`:** todas las pantallas y controles interactivos clave exponen atributos `data-testid` estables en kebab-case (complementando locators accesibles por rol/etiqueta). La suite real `web/e2e/lexdag-v1.spec.ts` (4 escenarios secuenciales en Chromium contra `lexdagd` + PostgreSQL 17 + MinIO + `just seed`) se audita automáticamente con `just check-e2e-quality`.

```bash
go run ./cmd/lexdagd openapi --out web/src/lib/api/openapi.json
just web-dev
just web-ci
just web-e2e
```

## Servidor MCP dual (`stdio` + `/mcp` Stateless, `v0.3`)

`lexdag` expone un servidor **Model Context Protocol (MCP)** dual construido sobre `github.com/modelcontextprotocol/go-sdk` con exactamente **6 herramientas** (`search_clauses`, `get_clause`, `get_pr_status`, `create_draft_commit`, `open_pull_request`, `attach_clause_citation`) y **4 recursos/plantillas** `lexdag://` (`repos`, `tree`, `documents/{docKey}`, `rules`). Todo texto contractual se delimita en `<datos_contractuales_no_confiables>` contra *indirect prompt injection*, y las acciones `approve`/`merge` permanecen bloqueadas fuera de MCP (política HITL en [`ADR-0003`](./docs/adr/0003-auth-hitl-y-modelo-de-tokens.md)).

- **Transporte local `stdio` (`lexdag mcp serve`):** ejecuta un ping inicial `GET /healthz` (sin despertar PostgreSQL) y reserva `stdout` exclusivamente para tramas JSON-RPC 2.0 (diagnósticos en `stderr`).
  ```bash
  export LEXDAG_TOKEN="lxd_agt_..."
  npx @modelcontextprotocol/inspector go run ./cmd/lexdag mcp serve --server http://localhost:8080 --org <ORG_UUID> --repo <REPO_SLUG>
  ```
- **Transporte remoto `/mcp` (`StreamableHTTPHandler` `Stateless: true`):** montado directamente en `chi` fuera de Huma v2 (`LEXDAG_MCP_ENABLED=true` por defecto). Exige estrictamente **`Authorization: Bearer <PAT kind=agent>`** (rechaza cookies con `401` y PAT `kind=personal` con `403`, cierre de `P-3` → `D-18`).
  ```bash
  npx @modelcontextprotocol/inspector --transport http --server-url http://localhost:8080/mcp --header "Authorization: Bearer lxd_agt_..."
  ```

## Observabilidad OpenTelemetry y despliegue cloud (`v1.0`, `SPEC-17`)

`lexdagd` exporta trazas, métricas y logs vía **OTLP/HTTP** (`http/protobuf`) cuando se define `OTEL_EXPORTER_OTLP_ENDPOINT` (modo no-op sin tráfico de red si está vacía o con `OTEL_SDK_DISABLED=true`), y emite logs `slog` JSON en `stderr` correlacionados con `trace_id`/`span_id` y redacción defensiva anti-PII/secretos. El despliegue reproducible en **Render Free + Neon Free + Cloudflare R2** (`Dockerfile` distroless `nonroot`, `render.yaml`, `deploy/neon/roles-template.sql` y consultas Grafana TraceQL/PromQL/LogQL) está documentado en [`docs/DESPLIEGUE.md`](./docs/DESPLIEGUE.md).

## Licencias y contribuciones

- Código fuente bajo licencia **Apache-2.0**: [`LICENSE`](./LICENSE).
- Datasets demostrativos adaptados bajo **CC BY 4.0** (uso estrictamente demostrativo): [`NOTICE`](./NOTICE).
- Plantilla de Pull Request y trazabilidad SDD: [`.github/pull_request_template.md`](./.github/pull_request_template.md).
- Reporte de vulnerabilidades: [`SECURITY.md`](./SECURITY.md).
