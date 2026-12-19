## Trazabilidad SDD (obligatoria)

- Tarea `ENG-___` / `DOC-__` o hallazgo `___`
- Enlace a `SPEC-__` y requisitos `RF-__` cubiertos
- Evidencia de verificación (salida o enlace de CI)

## Definición de Hecho

- [ ] La `SPEC-NN` estaba `Aprobada` antes de escribir código y el cambio respeta `.agents/CONTEXT.md` §2.4 (fuera de alcance).
- [ ] Las pruebas cubren individualmente los `RF-n` (o incluyen regresión Red → Green si corrigen un hallazgo).
- [ ] Pasan `just check-spec`, `golangci-lint run`, `go test -race ./...` y `just vuln` (`go tool -modfile=tools.mod govulncheck ./...`, más `check-e2e-quality` cuando toque `web/`).
- [ ] Si hay cambios de esquema SQL, la migración `goose` está versionada y verificada en CI.
- [ ] Revisión en dos ejes completada (`Standards` + `Spec`).
- [ ] `planning/taskboard.md`, `docs/specs/README.md` y `.agents/CONTEXT.md` (si aplica) actualizados en el mismo cambio.

## Guardrails críticos de `lexdag`

- [ ] `internal/domain/` se mantiene puro (sin imports de infra/red/BD/CLI; `depguard` en verde).
- [ ] Aislamiento multi-tenant por `organization_id` + RLS (`set_config('app.org_id', $1, true)`).
- [ ] `approve`/`merge` siguen siendo exclusivos de UI web y PAT `kind=agent` mantiene su techo duro.
- [ ] Cero PII o secretos en logs, telemetría, mensajes de commit o fixtures.
- [ ] Texto contractual delimitado como dato no confiable en prompts LLM / MCP.

*(Indicar qué puntos no aplican a este PR y por qué.)*
