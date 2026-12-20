package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
)

func buildLexdagBinary(t *testing.T) string {
	t.Helper()
	binName := "lexdag"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(t.TempDir(), binName)
	cmd := exec.Command("go", "build", "-o", binPath, "../../cmd/lexdag")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("no se pudo compilar cmd/lexdag: %v\n%s", err, string(out))
	}
	return binPath
}

func runGit(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Lexdag Test",
		"GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Lexdag Test",
		"GIT_COMMITTER_EMAIL=test@example.invalid",
	)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mustRunGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := runGit(t, dir, args...)
	if err != nil {
		t.Fatalf("git %v falló: %v\n%s", args, err, out)
	}
	return out
}

func setupDemoGitRepo(t *testing.T, binPath string) string {
	t.Helper()
	repo := t.TempDir()
	mustRunGit(t, repo, "init", "-b", "main")
	mustRunGit(t, repo, "config", "user.name", "Lexdag Test")
	mustRunGit(t, repo, "config", "user.email", "test@example.invalid")
	mustRunGit(t, repo, "config", "core.autocrlf", "false")
	mustRunGit(t, repo, "config", "merge.lexdag.name", "Driver de fusion semantica lexdag")

	driverCmd := `"` + filepath.ToSlash(binPath) + `" merge-driver %O %A %B %L %P`
	mustRunGit(t, repo, "config", "merge.lexdag.driver", driverCmd)

	writeTestFile(t, filepath.Join(repo, ".gitattributes"), "contratos/**/*.md merge=lexdag\n")

	slaRaw := readTestFile(t, filepath.Join("..", "..", "datasets", "demo-v01", "sla-cloud.md"))
	csaRaw := readTestFile(t, filepath.Join("..", "..", "datasets", "demo-v01", "csa-cloud.md"))
	rulesRaw := readTestFile(t, filepath.Join("..", "..", "datasets", "demo-v01", ".lexdag", "rules.yaml"))

	writeTestFile(t, filepath.Join(repo, "contratos", "sla-cloud.md"), slaRaw)
	writeTestFile(t, filepath.Join(repo, "contratos", "csa-cloud.md"), csaRaw)
	writeTestFile(t, filepath.Join(repo, "contratos", ".lexdag", "rules.yaml"), rulesRaw)

	mustRunGit(t, repo, "add", ".")
	mustRunGit(t, repo, "commit", "-m", "Commit base CC BY 4.0")
	return repo
}

func TestRF7_GitMergeDriverIntegration(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git no está disponible en PATH")
	}

	binPath := buildLexdagBinary(t)

	t.Run("RF-7: Escenario estrella Common Paper/Bonterms con git merge real (fusión limpia + lexdag check critical)", func(t *testing.T) {
		repo := setupDemoGitRepo(t, binPath)
		slaPath := filepath.Join(repo, "contratos", "sla-cloud.md")
		baseSLA := readTestFile(t, slaPath)

		// Rama A: reordena y renumera ## 4. Limitación de responsabilidad -> ## 7. (con ### 7.1 Tope general).
		mustRunGit(t, repo, "checkout", "-b", "rama-a")
		movedBlock := `## 4. Limitación de responsabilidad {#limitacion-responsabilidad}

Sujeto a la legislación aplicable, la responsabilidad acumulada derivada de este SLA queda limitada a los remedios exclusivos aquí previstos.

### 4.1 Tope general {#tope-general}

El tope general de indemnización equivale a 12 meses de tarifas pagadas por el Cliente antes del incidente.

`
		if !strings.Contains(baseSLA, movedBlock) {
			t.Fatalf("fixture base no contiene el bloque esperado de Limitación de responsabilidad")
		}
		branchASLA := strings.Replace(baseSLA, movedBlock, "", 1)
		branchASLA = strings.Replace(branchASLA, "## 5. Fallas múltiples", "## 4. Fallas múltiples", 1)
		branchASLA = strings.Replace(branchASLA, "## 6. Definiciones", "## 5. Definiciones", 1)
		branchASLA = strings.Replace(branchASLA, "## 7. Tabla de términos clave", "## 6. Tabla de términos clave", 1)
		branchASLA += "\n## 7. Limitación de responsabilidad {#limitacion-responsabilidad}\n\n" +
			"Sujeto a la legislación aplicable, la responsabilidad acumulada derivada de este SLA queda limitada a los remedios exclusivos aquí previstos.\n\n" +
			"### 7.1 Tope general {#tope-general}\n\n" +
			"El tope general de indemnización equivale a 12 meses de tarifas pagadas por el Cliente antes del incidente.\n"
		writeTestFile(t, slaPath, branchASLA)
		mustRunGit(t, repo, "add", "contratos/sla-cloud.md")
		mustRunGit(t, repo, "commit", "-m", "Rama A: reordena y renumera sección 4 -> 7")

		// Rama B: edita ### 4.1 Tope general (12 meses -> 6 meses) y baja uptime_sla_pct (99.9 -> 99.5).
		mustRunGit(t, repo, "checkout", "-b", "rama-b", "main")
		branchBSLA := strings.Replace(baseSLA, "12 meses de tarifas", "6 meses de tarifas", 1)
		branchBSLA = strings.Replace(branchBSLA, `value: "99.9"`, `value: "99.5"`, 1)
		writeTestFile(t, slaPath, branchBSLA)
		mustRunGit(t, repo, "add", "contratos/sla-cloud.md")
		mustRunGit(t, repo, "commit", "-m", "Rama B: cambia tope general y baja uptime_sla_pct")

		// Fusionar rama-b dentro de rama-a con el Git merge driver real.
		mustRunGit(t, repo, "checkout", "rama-a")
		mustRunGit(t, repo, "merge", "--no-edit", "rama-b")

		mergedRaw := readTestFile(t, slaPath)
		mergedDoc, err := clause.ParseDocument([]byte(mergedRaw))
		if err != nil {
			t.Fatalf("el archivo fusionado no parsea limpio: %v\n%s", err, mergedRaw)
		}
		if got := mergedDoc.Meta.Terms["uptime_sla_pct"].Value; got != "99.5" {
			t.Fatalf("uptime_sla_pct esperado 99.5, got %q", got)
		}
		idx := mergedDoc.ByID["tope-general"]
		if !strings.Contains(mergedDoc.Clauses[idx].NormalizedBody, "6 meses") {
			t.Fatalf("tope-general no preservó la edición de rama-b: %q", mergedDoc.Clauses[idx].NormalizedBody)
		}
		if strings.Index(mergedRaw, "{#tabla-terminos-clave}") > strings.Index(mergedRaw, "{#limitacion-responsabilidad}") {
			t.Fatalf("la fusión no preservó el reordenamiento de rama-a:\n%s", mergedRaw)
		}

		// Ejecutar el binario compilado: lexdag check contratos/ debe detectar TERM_RULE_VIOLATION.
		checkCmd := exec.Command(binPath, "check", filepath.Join(repo, "contratos"))
		checkOut, checkErr := checkCmd.CombinedOutput()
		if checkErr == nil {
			t.Fatalf("lexdag check debía fallar con exit 1 por TERM_RULE_VIOLATION, salida:\n%s", string(checkOut))
		}
		var exitErr *exec.ExitError
		if !errors.As(checkErr, &exitErr) || exitErr.ExitCode() != 1 {
			t.Fatalf("código de salida inesperado en lexdag check: %v\n%s", checkErr, string(checkOut))
		}
		outStr := string(checkOut)
		if !strings.Contains(outStr, dag.RuleFindingCodeViolation) || !strings.Contains(outStr, dag.RuleSeverityCritical) {
			t.Fatalf("salida de check sin TERM_RULE_VIOLATION/critical:\n%s", outStr)
		}
	})

	t.Run("RF-7: Escenario de conflicto real con git merge (unmerged con marcadores ours, base, theirs)", func(t *testing.T) {
		repo := setupDemoGitRepo(t, binPath)
		slaPath := filepath.Join(repo, "contratos", "sla-cloud.md")
		baseSLA := readTestFile(t, slaPath)

		mustRunGit(t, repo, "checkout", "-b", "rama-ours")
		oursSLA := strings.Replace(baseSLA, "12 meses de tarifas", "24 meses de tarifas", 1)
		writeTestFile(t, slaPath, oursSLA)
		mustRunGit(t, repo, "add", "contratos/sla-cloud.md")
		mustRunGit(t, repo, "commit", "-m", "Rama ours: tope 24 meses")

		mustRunGit(t, repo, "checkout", "-b", "rama-theirs", "main")
		theirsSLA := strings.Replace(baseSLA, "12 meses de tarifas", "6 meses de tarifas", 1)
		writeTestFile(t, slaPath, theirsSLA)
		mustRunGit(t, repo, "add", "contratos/sla-cloud.md")
		mustRunGit(t, repo, "commit", "-m", "Rama theirs: tope 6 meses")

		mustRunGit(t, repo, "checkout", "rama-ours")
		_, mergeErr := runGit(t, repo, "merge", "--no-edit", "rama-theirs")
		if mergeErr == nil {
			t.Fatalf("git merge debía fallar por conflicto en #tope-general")
		}

		status := mustRunGit(t, repo, "status", "--porcelain")
		if !strings.Contains(status, "UU contratos/sla-cloud.md") {
			t.Fatalf("git status --porcelain esperaba 'UU contratos/sla-cloud.md', got:\n%s", status)
		}

		conflicted := readTestFile(t, slaPath)
		for _, want := range []string{
			"<<<<<<< ours",
			"||||||| base",
			"=======",
			">>>>>>> theirs",
			"24 meses",
			"12 meses",
			"6 meses",
		} {
			if !strings.Contains(conflicted, want) {
				t.Fatalf("falta marcador/versión %q en archivo en conflicto:\n%s", want, conflicted)
			}
		}
	})
}
