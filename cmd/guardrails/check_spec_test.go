package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const validSpecFixture = `# SPEC-99 — Capacidad de prueba

| Campo | Valor |
| --- | --- |
| Estado | Aprobada |
| Etapa | 1 — Prueba |
| Tareas | ENG-990 |
| Referencias | .agents/CONTEXT.md §1 |
| Aprobada por / fecha | Líder / 2026-12-19 |

## 1. Contexto y objetivo
Contexto.

## 2. Alcance
Alcance.

## 3. Requisitos funcionales

**RF-1 — Primer requisito.**

- **Dado** un estado inicial
  **Cuando** ocurre una acción
  **Entonces** se observa un resultado.

**RF-2 — Segundo requisito con bloque cercado.**

` + "```markdown\n## 99. Falso encabezado dentro de codigo\nRF-1 a RF-9\n```" + `

- **Dado** otro estado
  **Cuando** ocurre otra acción
  **Entonces** se cumple el contrato.

## 4. Reglas de negocio
Reglas.

## 5. Contrato de API / Interfaces
Contrato.

## 6. Modelo de datos
No aplica — prueba.

## 7. Interfaz
No aplica — prueba.

## 8. Seguridad y privacidad
Seguridad.

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Unitaria | ` + "`RF-1: primer requisito`" + ` |
| RF-2 | Unitaria | ` + "`RF-2: segundo requisito`" + ` |

## 10. Fuera de alcance y decisiones diferidas
Ninguna.

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-19 | Creación | Prueba |
`

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return root
}

func TestRF1_GoModToolsModGitAttributesAndGitIgnore(t *testing.T) {
	t.Run("RF-1: go.mod declara Go 1.27 limpio, tools.mod fija herramientas sin @latest, .gitattributes y .gitignore", func(t *testing.T) {
		root := repoRoot(t)

		goMod, err := os.ReadFile(filepath.Join(root, "go.mod"))
		if err != nil {
			t.Fatalf("read go.mod: %v", err)
		}
		goModStr := string(goMod)
		if !strings.Contains(goModStr, "module github.com/Sebastian-Tunjuelo/lexdag") {
			t.Fatalf("go.mod debe declarar el módulo oficial de lexdag")
		}
		if !strings.Contains(goModStr, "go 1.27") {
			t.Fatalf("go.mod debe declarar go 1.27")
		}
		if strings.Contains(goModStr, "govulncheck") || strings.Contains(goModStr, "deadcode") {
			t.Fatalf("go.mod raíz no debe contaminarse con herramientas de desarrollo")
		}

		toolsMod, err := os.ReadFile(filepath.Join(root, "tools.mod"))
		if err != nil {
			t.Fatalf("read tools.mod: %v", err)
		}
		toolsModStr := string(toolsMod)
		if strings.Contains(toolsModStr, "@latest") {
			t.Fatalf("tools.mod no debe usar @latest")
		}
		for _, want := range []string{"tool (", "golang.org/x/vuln/cmd/govulncheck", "golang.org/x/tools/cmd/deadcode"} {
			if !strings.Contains(toolsModStr, want) {
				t.Fatalf("tools.mod debe contener %q", want)
			}
		}

		if _, err := os.Stat(filepath.Join(root, "tools.sum")); err != nil {
			t.Fatalf("tools.sum debe existir junto a tools.mod: %v", err)
		}

		gitAttrs, err := os.ReadFile(filepath.Join(root, ".gitattributes"))
		if err != nil {
			t.Fatalf("read .gitattributes: %v", err)
		}
		if !strings.Contains(string(gitAttrs), "* text=auto eol=lf") {
			t.Fatalf(".gitattributes debe contener '* text=auto eol=lf'")
		}

		gitIgnore, err := os.ReadFile(filepath.Join(root, ".gitignore"))
		if err != nil {
			t.Fatalf("read .gitignore: %v", err)
		}
		ig := string(gitIgnore)
		for _, want := range []string{"/dist/", ".env", ".agents/skills/*", "!.agents/skills/lexdag-spec/", "!.agents/skills/lexdag-guardrails/"} {
			if !strings.Contains(ig, want) {
				t.Fatalf(".gitignore debe incluir %q", want)
			}
		}
	})
}

func TestRF2_JustfilePortable(t *testing.T) {
	t.Run("RF-2: just --list y just check-spec ejecutan sin sintaxis exclusiva de shell", func(t *testing.T) {
		root := repoRoot(t)
		raw, err := os.ReadFile(filepath.Join(root, "justfile"))
		if err != nil {
			t.Fatalf("read justfile: %v", err)
		}
		jf := string(raw)
		if strings.Contains(jf, "&&") || strings.Contains(jf, "||") || strings.Contains(jf, "pwsh.exe") {
			t.Fatalf("justfile no debe usar &&, || ni exigir pwsh.exe")
		}
		for _, recipe := range []string{"check-spec:", "lint:", "test:", "vuln:", "ci:"} {
			if !strings.Contains(jf, recipe) {
				t.Fatalf("justfile debe definir receta %s", recipe)
			}
		}
		if _, err := exec.LookPath("just"); err == nil {
			cmd := exec.Command("just", "--list")
			cmd.Dir = root
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("just --list falló: %v\n%s", err, string(out))
			}
		}
	})
}

func TestRF3_DepguardConfigV2(t *testing.T) {
	t.Run("RF-3: depguard rechaza import prohibido en internal/domain y acepta paquetes puros", func(t *testing.T) {
		root := repoRoot(t)
		raw, err := os.ReadFile(filepath.Join(root, ".golangci.yml"))
		if err != nil {
			t.Fatalf("read .golangci.yml: %v", err)
		}
		cfg := string(raw)
		for _, want := range []string{`version: "2"`, "depguard", "internal/domain", "!$test", "database/sql", "net/http", "pgregory.net/rapid"} {
			if !strings.Contains(cfg, want) {
				t.Fatalf(".golangci.yml debe contener %q", want)
			}
		}
	})
}

func TestRF4_CheckSpecValidator(t *testing.T) {
	t.Run("RF-4: check-spec aprueba specs validas y rechaza seccion faltante, RF sin citar y rangos", func(t *testing.T) {
		// 1. Fixture válido con bloque cercado que contiene encabezados/rangos falsos.
		if v := ValidateSpec("SPEC-99.md", validSpecFixture); len(v) != 0 {
			t.Fatalf("esperaba 0 violaciones en fixture válido, obtuve: %+v", v)
		}

		// 2. Specs reales del repositorio deben pasar vía CLI.
		var stdout, stderr bytes.Buffer
		specsDir := filepath.Join(repoRoot(t), "docs", "specs")
		code := run([]string{"check-spec", "--dir", specsDir}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("check-spec sobre docs/specs falló (code=%d): stderr=%s", code, stderr.String())
		}

		// 3. Casos negativos verificados.
		cases := []struct {
			name     string
			mutate   func(string) string
			wantRule string
		}{
			{
				name:     "seccion faltante",
				mutate:   func(s string) string { return strings.Replace(s, "## 8. Seguridad y privacidad", "Seguridad", 1) },
				wantRule: "seccion-faltante",
			},
			{
				name:     "RF omitido en §9",
				mutate:   func(s string) string { return strings.Replace(s, "| RF-2 | Unitaria | `RF-2: segundo requisito` |", "", 1) },
				wantRule: "rf-sin-prueba",
			},
			{
				name: "rango en §9",
				mutate: func(s string) string {
					return strings.Replace(s, "| RF-1 | Unitaria | `RF-1: primer requisito` |", "| RF-1 a RF-2 | Unitaria | `rangos` |", 1)
				},
				wantRule: "rango-rf-prohibido",
			},
			{
				name:     "RF sin Entonces",
				mutate:   func(s string) string { return strings.Replace(s, "**Entonces** se observa un resultado.", "se observa un resultado.", 1) },
				wantRule: "criterio-incompleto",
			},
			{
				name: "pregunta bloqueante en Aprobada",
				mutate: func(s string) string {
					return strings.Replace(s, "Ninguna a la fecha de esta versión.", "| # | Pregunta | Propuesta | Resp | Fecha | Bloquea |\n| - | - | - | - | - | - |\n| 1 | Dudas | P | L | 2026-12-20 | Sí |", 1)
				},
				wantRule: "pregunta-bloqueante-en-aprobada",
			},
			{
				name: "pregunta no bloqueante en Aprobada es valida",
				mutate: func(s string) string {
					return strings.Replace(s, "Ninguna a la fecha de esta versión.", "| # | Pregunta | Propuesta | Resp | Fecha | Bloquea |\n| - | - | - | - | - | - |\n| 1 | Nota | P | L | 2026-12-20 | No |", 1)
				},
				wantRule: "",
			},
			{
				name:     "cabecera incompleta",
				mutate:   func(s string) string { return strings.Replace(s, "| Referencias | .agents/CONTEXT.md §1 |", "", 1) },
				wantRule: "cabecera-incompleta",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tmpDir := t.TempDir()
				specPath := filepath.Join(tmpDir, "SPEC-99-test.md")
				if err := os.WriteFile(specPath, []byte(tc.mutate(validSpecFixture)), 0o600); err != nil {
					t.Fatalf("write fixture: %v", err)
				}
				var outBuf, errBuf bytes.Buffer
				exitCode := run([]string{"check-spec", "--dir", tmpDir}, &outBuf, &errBuf)
				if tc.wantRule == "" {
					if exitCode != 0 {
						t.Fatalf("esperaba código 0, obtuve %d: %s", exitCode, errBuf.String())
					}
					return
				}
				if exitCode == 0 {
					t.Fatalf("esperaba código != 0 para %s, obtuve 0", tc.name)
				}
				if !strings.Contains(errBuf.String(), tc.wantRule) {
					t.Fatalf("esperaba regla %q en stderr, obtuve:\n%s", tc.wantRule, errBuf.String())
				}
			})
		}
	})
}

func TestRF5_CIWorkflow(t *testing.T) {
	t.Run("RF-5: ci.yml ejecuta check-spec, golangci-lint v2, go test -race y govulncheck vía tools.mod", func(t *testing.T) {
		raw, err := os.ReadFile(filepath.Join(repoRoot(t), ".github", "workflows", "ci.yml"))
		if err != nil {
			t.Fatalf("read ci.yml: %v", err)
		}
		ci := string(raw)
		for _, want := range []string{
			"ubuntu-latest",
			"go-version-file: go.mod",
			"go run ./cmd/guardrails check-spec",
			"golangci-lint-action",
			"go test -race ./...",
			"govulncheck ./...",
			"tools.mod",
		} {
			if !strings.Contains(ci, want) {
				t.Fatalf("ci.yml debe contener %q", want)
			}
		}
	})
}

func TestRF6_OSSBaseAndDisclaimer(t *testing.T) {
	t.Run("RF-6: LICENSE Apache-2.0, NOTICE CC BY 4.0, SECURITY.md y README.md con disclaimer existen", func(t *testing.T) {
		root := repoRoot(t)
		checks := map[string]string{
			"LICENSE":                             "Apache License",
			"NOTICE":                              "CC BY 4.0",
			"SECURITY.md":                         "No constituye asesoría legal",
			"README.md":                           "No constituye asesoría legal",
			".github/pull_request_template.md":    "Trazabilidad SDD",
		}
		for rel, substr := range checks {
			b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			if err != nil {
				t.Fatalf("archivo OSS requerido %s no existe: %v", rel, err)
			}
			if !strings.Contains(string(b), substr) {
				t.Fatalf("archivo %s debe contener %q", rel, substr)
			}
		}
	})
}

func TestRF7_SpikeIsolatedFromRootModule(t *testing.T) {
	t.Run("RF-7: go list ./... desde la raiz excluye spike/", func(t *testing.T) {
		cmd := exec.Command("go", "list", "./...")
		cmd.Dir = repoRoot(t)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go list ./... falló: %v\n%s", err, string(out))
		}
		if strings.Contains(string(out), "spike") {
			t.Fatalf("go list ./... no debe incluir paquetes de spike/: %s", string(out))
		}
	})
}
