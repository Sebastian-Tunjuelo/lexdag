package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func writeTempFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func assertViolationRule(t *testing.T, violations []SpecViolation, wantRule string) {
	t.Helper()
	for _, v := range violations {
		if v.Rule == wantRule {
			return
		}
	}
	t.Fatalf("esperaba regla %q en violaciones, obtuve: %+v", wantRule, violations)
}

func TestRF6_CheckGuardrails(t *testing.T) {
	t.Run("RF-6: check-guardrails pasa en el repositorio real y detecta violaciones sinteticas", func(t *testing.T) {
		// 1. Repositorio real debe pasar con código 0.
		var stdout, stderr bytes.Buffer
		root := repoRoot(t)
		code := run([]string{"check-guardrails", "--root", root}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("check-guardrails falló sobre el repositorio real (code=%d): stderr=%s", code, stderr.String())
		}

		// 2. Skill propia lexdag-guardrails existe.
		skillPath := filepath.Join(root, ".agents", "skills", "lexdag-guardrails", "SKILL.md")
		if _, err := os.Stat(skillPath); err != nil {
			t.Fatalf("falta skill propia .agents/skills/lexdag-guardrails/SKILL.md: %v", err)
		}

		// 3. Caso negativo: SET LOCAL app.org_id en .sql y .go (pero no en comentarios).
		t.Run("set-local-prohibido sql", func(t *testing.T) {
			tmp := t.TempDir()
			writeTempFile(t, tmp, "q.sql", "SET LOCAL app.org_id = '123';")
			v, err := CheckGuardrails(tmp)
			if err != nil {
				t.Fatalf("CheckGuardrails error: %v", err)
			}
			assertViolationRule(t, v, "set-local-prohibido")
		})
		t.Run("set-local-prohibido go", func(t *testing.T) {
			tmp := t.TempDir()
			writeTempFile(t, tmp, "pkg/a.go", "package pkg\nconst q = \"SET LOCAL app.org_id = $1\"\n")
			v, err := CheckGuardrails(tmp)
			if err != nil {
				t.Fatalf("CheckGuardrails error: %v", err)
			}
			assertViolationRule(t, v, "set-local-prohibido")
		})
		t.Run("set-local solo en comentario no dispara", func(t *testing.T) {
			tmp := t.TempDir()
			writeTempFile(t, tmp, "pkg/a.go", "package pkg\n// SET LOCAL app.org_id esta prohibido\nvar x = 1\n")
			v, err := CheckGuardrails(tmp)
			if err != nil {
				t.Fatalf("CheckGuardrails error: %v", err)
			}
			if len(v) != 0 {
				t.Fatalf("esperaba 0 violaciones para comentario, obtuve: %+v", v)
			}
		})

		// 4. Caso negativo: tabla con organization_id sin FORCE RLS y sin política.
		t.Run("rls-faltante", func(t *testing.T) {
			tmp := t.TempDir()
			writeTempFile(t, tmp, "internal/storage/postgres/migrations/0001.sql", `
-- +goose Up
CREATE TABLE widgets (
    id uuid PRIMARY KEY,
    organization_id uuid NOT NULL
);
ALTER TABLE widgets ENABLE ROW LEVEL SECURITY;
-- +goose Down
DROP TABLE widgets;
`)
			v, err := CheckGuardrails(tmp)
			if err != nil {
				t.Fatalf("CheckGuardrails error: %v", err)
			}
			assertViolationRule(t, v, "rls-faltante")
		})

		// 5. Caso negativo: audit_logs sin REVOKE/trigger.
		t.Run("audit-logs-inmutable", func(t *testing.T) {
			tmp := t.TempDir()
			writeTempFile(t, tmp, "internal/storage/postgres/migrations/0001.sql", `
-- +goose Up
CREATE TABLE audit_logs (
    id uuid PRIMARY KEY,
    organization_id uuid NOT NULL
);
ALTER TABLE audit_logs ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_logs FORCE ROW LEVEL SECURITY;
CREATE POLICY p ON audit_logs FOR SELECT USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));
-- +goose Down
DROP TABLE audit_logs;
`)
			v, err := CheckGuardrails(tmp)
			if err != nil {
				t.Fatalf("CheckGuardrails error: %v", err)
			}
			assertViolationRule(t, v, "audit-logs-inmutable")
		})

		// 6. Caso negativo: comando CLI prohibido en cobra.Command (Use y Aliases).
		t.Run("cli-comando-prohibido", func(t *testing.T) {
			tmp := t.TempDir()
			writeTempFile(t, tmp, "internal/cli/bad.go", `package cli
import "github.com/spf13/cobra"
func bad() *cobra.Command {
	return &cobra.Command{Use: "approve [pr]", Aliases: []string{"merge"}}
}
`)
			v, err := CheckGuardrails(tmp)
			if err != nil {
				t.Fatalf("CheckGuardrails error: %v", err)
			}
			assertViolationRule(t, v, "cli-comando-prohibido")
		})
		t.Run("cli-comando-prohibido review", func(t *testing.T) {
			tmp := t.TempDir()
			writeTempFile(t, tmp, "internal/cli/bad_review.go", `package cli
import "github.com/spf13/cobra"
func bad() *cobra.Command {
	return &cobra.Command{Use: "review [pr]", Aliases: []string{"rev"}}
}
`)
			v, err := CheckGuardrails(tmp)
			if err != nil {
				t.Fatalf("CheckGuardrails error: %v", err)
			}
			assertViolationRule(t, v, "cli-comando-prohibido")
		})

		// 7. Caso negativo: sqlc.yaml inválido.
		t.Run("sqlc-config-invalida", func(t *testing.T) {
			tmp := t.TempDir()
			writeTempFile(t, tmp, "sqlc.yaml", "version: \"1\"\nsql: []\n")
			v, err := CheckGuardrails(tmp)
			if err != nil {
				t.Fatalf("CheckGuardrails error: %v", err)
			}
			assertViolationRule(t, v, "sqlc-config-invalida")
		})

		// 8. Caso negativo: dependencia prohibida en web/package.json.
		t.Run("web-dependencia-prohibida", func(t *testing.T) {
			tmp := t.TempDir()
			writeTempFile(t, tmp, "web/package.json", `{"dependencies":{"react":"19.0.0","react-markdown":"9.0.0"},"devDependencies":{"remark-gfm":"4.0.0"}}`)
			v, err := CheckGuardrails(tmp)
			if err != nil {
				t.Fatalf("CheckGuardrails error: %v", err)
			}
			assertViolationRule(t, v, "web-dependencia-prohibida")
		})
		for _, dep := range []string{"marked", "markdown-it", "showdown", "micromark"} {
			t.Run("web-dependencia-prohibida-"+dep, func(t *testing.T) {
				tmp := t.TempDir()
				writeTempFile(t, tmp, "web/package.json", `{"dependencies":{"react":"19.0.0","`+dep+`":"1.0.0"}}`)
				v, err := CheckGuardrails(tmp)
				if err != nil {
					t.Fatalf("CheckGuardrails error: %v", err)
				}
				assertViolationRule(t, v, "web-dependencia-prohibida")
			})
		}

		// 9. Caso negativo: SELECT * o RETURNING * en consultas SQL crudas (sqlc v1.31.1 expande * antes de vet).
		t.Run("select-star-prohibido", func(t *testing.T) {
			tmp := t.TempDir()
			writeTempFile(t, tmp, "internal/storage/postgres/queries/bad.sql", "-- name: BadSelectStar :many\nSELECT * FROM organizations;\n")
			v, err := CheckGuardrails(tmp)
			if err != nil {
				t.Fatalf("CheckGuardrails error: %v", err)
			}
			assertViolationRule(t, v, "select-star-prohibido")
		})

		// 10. Caso negativo: índices aproximados pgvector (HNSW / IVFFlat) prohibidos en v1.
		for _, idxType := range []string{"hnsw", "ivfflat"} {
			t.Run("pgvector-index-prohibido-"+idxType, func(t *testing.T) {
				tmp := t.TempDir()
				writeTempFile(t, tmp, "internal/storage/postgres/migrations/0012_bad.sql", `
-- +goose Up
CREATE INDEX idx_bad ON embeddings USING `+idxType+` (embedding vector_cosine_ops);
-- +goose Down
DROP INDEX idx_bad;
`)
				v, err := CheckGuardrails(tmp)
				if err != nil {
					t.Fatalf("CheckGuardrails error: %v", err)
				}
				assertViolationRule(t, v, "pgvector-index-prohibido")
			})
		}

		// 11. Caso negativo y limpio: regla AST mcp-tool-prohibida en internal/mcpserver/.
		for _, badTool := range []string{"approve_pr", "merge_pr", "submit_review", "org_admin_reset"} {
			t.Run("mcp-tool-prohibida-"+badTool, func(t *testing.T) {
				tmp := t.TempDir()
				writeTempFile(t, tmp, "internal/mcpserver/bad.go", `package mcpserver
import "github.com/modelcontextprotocol/go-sdk/mcp"
var t = &mcp.Tool{Name: "`+badTool+`"}
`)
				v, err := CheckGuardrails(tmp)
				if err != nil {
					t.Fatalf("CheckGuardrails error: %v", err)
				}
				assertViolationRule(t, v, "mcp-tool-prohibida")
			})
		}
		t.Run("mcp-tool-limpia", func(t *testing.T) {
			tmp := t.TempDir()
			writeTempFile(t, tmp, "internal/mcpserver/good.go", `package mcpserver
import "github.com/modelcontextprotocol/go-sdk/mcp"
var t = &mcp.Tool{Name: "search_clauses"}
`)
			v, err := CheckGuardrails(tmp)
			if err != nil {
				t.Fatalf("CheckGuardrails error: %v", err)
			}
			if len(v) != 0 {
				t.Fatalf("esperaba 0 violaciones para herramienta MCP limpia, obtuve: %+v", v)
			}
		})
	})
}
