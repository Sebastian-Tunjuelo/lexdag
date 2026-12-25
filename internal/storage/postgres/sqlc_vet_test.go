package postgres

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func repoRootForDBTests(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return root
}

func TestRF5_SQLCGenerateIdempotentAndVet(t *testing.T) {
	t.Run("RF-5: sqlc generate es idempotente con pgx/v5 y sqlc vet pasa en verde rechazando SET LOCAL, SELECT * y mutaciones en audit_logs", func(t *testing.T) {
		root := repoRootForDBTests(t)
		outDir := filepath.Join(root, "internal", "storage", "postgres", "db")

		snapshot := func() map[string]string {
			entries, err := os.ReadDir(outDir)
			if err != nil {
				t.Fatalf("read generated db dir %s: %v", outDir, err)
			}
			m := make(map[string]string, len(entries))
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				b, readErr := os.ReadFile(filepath.Join(outDir, e.Name()))
				if readErr != nil {
					t.Fatalf("read %s: %v", e.Name(), readErr)
				}
				m[e.Name()] = string(b)
			}
			return m
		}

		// 1. sqlc generate debe ser idempotente.
		before := snapshot()
		genCmd := exec.Command("go", "tool", "-modfile", "tools.mod", "sqlc", "generate")
		genCmd.Dir = root
		if out, err := genCmd.CombinedOutput(); err != nil {
			t.Fatalf("sqlc generate falló: %v\n%s", err, string(out))
		}
		after := snapshot()
		if len(before) != len(after) {
			t.Fatalf("sqlc generate alteró cantidad de archivos: antes=%d después=%d", len(before), len(after))
		}
		for name, content := range before {
			if after[name] != content {
				t.Fatalf("sqlc generate no fue idempotente en %s", name)
			}
		}

		// 2. sqlc vet debe pasar sobre el repositorio real.
		vetCmd := exec.Command("go", "tool", "-modfile", "tools.mod", "sqlc", "vet")
		vetCmd.Dir = root
		if out, err := vetCmd.CombinedOutput(); err != nil {
			t.Fatalf("sqlc vet sobre repo real falló: %v\n%s", err, string(out))
		}

		// 3. Reglas CEL negativas sobre un directorio temporal sin BD viva.
		rulesRaw, err := os.ReadFile(filepath.Join(root, "sqlc.yaml"))
		if err != nil {
			t.Fatalf("read sqlc.yaml: %v", err)
		}
		rulesText := string(rulesRaw)
		rulesIdx := strings.Index(rulesText, "\nrules:\n")
		if rulesIdx < 0 {
			t.Fatalf("sqlc.yaml debe definir bloque rules:")
		}
		rulesBlock := rulesText[rulesIdx:]

		badQueries := []struct {
			name     string
			sql      string
			wantRule string
		}{
			{
				name:     "set local",
				sql:      "-- name: BadSetLocal :exec\nSET LOCAL app.org_id = 'abc';\n",
				wantRule: "no-set-local",
			},
			{
				name:     "update audit_logs",
				sql:      "-- name: BadUpdateAudit :exec\nUPDATE audit_logs SET action = 'x' WHERE id = $1;\n",
				wantRule: "no-audit-logs-mutation",
			},
			{
				name:     "delete audit_logs",
				sql:      "-- name: BadDeleteAudit :exec\nDELETE FROM audit_logs WHERE id = $1;\n",
				wantRule: "no-audit-logs-mutation",
			},
		}

		migDir := filepath.Join(root, "internal", "storage", "postgres", "migrations")
		migEntries, err := os.ReadDir(migDir)
		if err != nil {
			t.Fatalf("read migrations dir: %v", err)
		}
		migFiles := make(map[string][]byte)
		for _, e := range migEntries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
				continue
			}
			b, readErr := os.ReadFile(filepath.Join(migDir, e.Name()))
			if readErr != nil {
				t.Fatalf("read migration %s: %v", e.Name(), readErr)
			}
			migFiles[e.Name()] = b
		}

		for _, tc := range badQueries {
			t.Run(tc.name, func(t *testing.T) {
				tmp := t.TempDir()
				qDir := filepath.Join(tmp, "queries")
				tmpMigDir := filepath.Join(tmp, "migrations")
				if err := os.MkdirAll(qDir, 0o750); err != nil {
					t.Fatalf("mkdir queries: %v", err)
				}
				if err := os.MkdirAll(tmpMigDir, 0o750); err != nil {
					t.Fatalf("mkdir migrations: %v", err)
				}
				for name, content := range migFiles {
					if err := os.WriteFile(filepath.Join(tmpMigDir, name), content, 0o600); err != nil {
						t.Fatalf("write temp migration %s: %v", name, err)
					}
				}
				if err := os.WriteFile(filepath.Join(qDir, "bad.sql"), []byte(tc.sql), 0o600); err != nil {
					t.Fatalf("write bad.sql: %v", err)
				}

				cfgPath := filepath.Join(tmp, "sqlc.yaml")
				cfg := "version: \"2\"\nsql:\n  - engine: \"postgresql\"\n    schema: \"migrations\"\n    queries: \"queries\"\n    gen:\n      go:\n        package: \"db\"\n        out: \"db\"\n        sql_package: \"pgx/v5\"\n    rules:\n      - no-set-local\n      - no-select-star\n      - no-audit-logs-mutation\n" + rulesBlock
				if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
					t.Fatalf("write temp sqlc.yaml: %v", err)
				}

				cmd := exec.Command("go", "tool", "-modfile", "tools.mod", "sqlc", "vet", "-f", cfgPath)
				cmd.Dir = root
				out, err := cmd.CombinedOutput()
				if err == nil {
					t.Fatalf("sqlc vet debía rechazar %s (%s), pero devolvió 0", tc.name, tc.wantRule)
				}
				if !strings.Contains(string(out), tc.wantRule) {
					t.Fatalf("sqlc vet debía reportar %q, obtuve:\n%s", tc.wantRule, string(out))
				}
			})
		}

		// 4. SELECT * crudo se bloquea con check-guardrails (sqlc v1.31.1 expande * antes de evaluar CEL).
		t.Run("select star via check-guardrails", func(t *testing.T) {
			tmp := t.TempDir()
			qDir := filepath.Join(tmp, "internal", "storage", "postgres", "queries")
			if err := os.MkdirAll(qDir, 0o750); err != nil {
				t.Fatalf("mkdir queries: %v", err)
			}
			if err := os.WriteFile(filepath.Join(qDir, "bad.sql"), []byte("-- name: BadSelectStar :many\nSELECT * FROM organizations;\n"), 0o600); err != nil {
				t.Fatalf("write bad.sql: %v", err)
			}
			cmd := exec.Command("go", "run", "./cmd/guardrails", "check-guardrails", "--root", tmp)
			cmd.Dir = root
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("check-guardrails debía rechazar SELECT *, pero devolvió 0")
			}
			if !strings.Contains(string(out), "select-star-prohibido") {
				t.Fatalf("check-guardrails debía reportar select-star-prohibido, obtuve:\n%s", string(out))
			}
		})
	})
}
