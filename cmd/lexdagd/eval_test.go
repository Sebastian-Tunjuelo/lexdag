package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRF7_RunEvalRAGCommandValidation(t *testing.T) {
	t.Run("RF-7: RunEvalRAGCommand valida fail-closed LEXDAG_ALLOW_EVAL, rangos de flags (--top-k, --stress-docs, --splits, --strategies), clave Gemini y código de salida ante --check-thresholds", func(t *testing.T) {
		ctx := context.Background()
		envOf := func(m map[string]string) func(string) string {
			return func(k string) string { return m[k] }
		}

		// 1. Guardia fail-closed sin LEXDAG_ALLOW_EVAL=true.
		var out bytes.Buffer
		err := RunEvalRAGCommand(ctx, nil, envOf(map[string]string{
			"LEXDAG_APP_DSN": "postgres://invalid",
		}), &out)
		if err == nil || !strings.Contains(err.Error(), "LEXDAG_ALLOW_EVAL") {
			t.Fatalf("esperaba rechazo por LEXDAG_ALLOW_EVAL, obtuve: %v", err)
		}

		baseEnv := map[string]string{
			"LEXDAG_ALLOW_EVAL": "true",
			"LEXDAG_APP_DSN":    "postgres://lexdag_app:pw@localhost:5432/lexdag?sslmode=disable",
		}

		// 2. Falta LEXDAG_APP_DSN.
		if err := RunEvalRAGCommand(ctx, nil, envOf(map[string]string{
			"LEXDAG_ALLOW_EVAL": "true",
		}), &out); err == nil || !strings.Contains(err.Error(), "LEXDAG_APP_DSN") {
			t.Fatalf("esperaba rechazo por LEXDAG_APP_DSN faltante, obtuve: %v", err)
		}

		// 3. Flags fuera de rango / inválidos.
		badCases := []struct {
			name string
			args []string
		}{
			{"top-k cero", []string{"--top-k", "0"}},
			{"top-k > 20", []string{"--top-k", "21"}},
			{"stress-docs < 20", []string{"--stress-docs", "19"}},
			{"stress-docs > 50", []string{"--stress-docs", "51"}},
			{"split inválido", []string{"--splits", "dev,invalido"}},
			{"strategy inválida", []string{"--strategies", "rrf,bm25"}},
			{"provider inválido", []string{"--provider", "openai"}},
			{"arg posicional", []string{"extra"}},
		}
		for _, tc := range badCases {
			if err := RunEvalRAGCommand(ctx, tc.args, envOf(baseEnv), &out); err == nil {
				t.Fatalf("caso %q debía fallar", tc.name)
			}
		}

		// 4. --provider=gemini sin LEXDAG_GEMINI_API_KEY.
		if err := RunEvalRAGCommand(ctx, []string{"--provider", "gemini"}, envOf(baseEnv), &out); err == nil || !strings.Contains(err.Error(), "LEXDAG_GEMINI_API_KEY") {
			t.Fatalf("esperaba rechazo por LEXDAG_GEMINI_API_KEY faltante, obtuve: %v", err)
		}

		// 5. Integración opcional con PostgreSQL 17: VerifyRoleSafety, --out-json, --out-md y --check-thresholds.
		appDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_APP_DSN"))
		if appDSN == "" {
			if os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1" {
				t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero falta LEXDAG_TEST_APP_DSN")
			}
			return
		}

		// Superusuario debe rechazarse por VerifyRoleSafety.
		if suDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_SUPERUSER_DSN")); suDSN != "" {
			var suOut bytes.Buffer
			err := RunEvalRAGCommand(ctx, []string{
				"--dataset-dir", filepath.Join("..", "..", "datasets", "eval-rag"),
				"--splits", "dev",
				"--strategies", "fts",
			}, envOf(map[string]string{
				"LEXDAG_ALLOW_EVAL": "true",
				"LEXDAG_APP_DSN":    suDSN,
			}), &suOut)
			if err == nil {
				t.Fatal("esperaba rechazo de VerifyRoleSafety para SUPERUSER DSN")
			}
		}

		tmpDir := t.TempDir()
		outJSON := filepath.Join(tmpDir, "report.json")
		outMD := filepath.Join(tmpDir, "report.md")
		var passOut bytes.Buffer
		if err := RunEvalRAGCommand(ctx, []string{
			"--dataset-dir", filepath.Join("..", "..", "datasets", "eval-rag"),
			"--splits", "dev,held_out,stress",
			"--strategies", "full_context,fts,vector,rrf",
			"--provider", "fake",
			"--out-json", outJSON,
			"--out-md", outMD,
			"--check-thresholds",
		}, envOf(map[string]string{
			"LEXDAG_ALLOW_EVAL": "true",
			"LEXDAG_APP_DSN":    appDSN,
		}), &passOut); err != nil {
			t.Fatalf("eval-rag --check-thresholds debía pasar: %v\n%s", err, passOut.String())
		}
		if !strings.Contains(passOut.String(), "Compuertas de no-regresión: PASS") {
			t.Fatalf("salida no incluye PASS:\n%s", passOut.String())
		}
		if rawJSON, err := os.ReadFile(outJSON); err != nil || !json.Valid(rawJSON) {
			t.Fatalf("--out-json inválido o ausente: %v", err)
		}
		if rawMD, err := os.ReadFile(outMD); err != nil || !strings.Contains(string(rawMD), "### Eficiencia") {
			t.Fatalf("--out-md inválido o ausente: %v", err)
		}

		//Dataset sintético que fuerza incumplimiento de rrf_recall_dev (< 0.80) para validar salida de error en --check-thresholds.
		failDSDir := filepath.Join(tmpDir, "fail-ds")
		failCorpusDir := filepath.Join(failDSDir, "corpus")
		if err := os.MkdirAll(failCorpusDir, 0o750); err != nil {
			t.Fatal(err)
		}
		srcCorpusDir := filepath.Join("..", "..", "datasets", "eval-rag", "corpus")
		entries, err := os.ReadDir(srcCorpusDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			data, rErr := os.ReadFile(filepath.Join(srcCorpusDir, e.Name()))
			if rErr != nil {
				t.Fatal(rErr)
			}
			if wErr := os.WriteFile(filepath.Join(failCorpusDir, e.Name()), data, 0o600); wErr != nil {
				t.Fatal(wErr)
			}
		}
		rawCases, err := os.ReadFile(filepath.Join("..", "..", "datasets", "eval-rag", "cases.json"))
		if err != nil {
			t.Fatal(err)
		}
		var manifest map[string]any
		if err := json.Unmarshal(rawCases, &manifest); err != nil {
			t.Fatal(err)
		}
		casesList := manifest["cases"].([]any)
		for i := range casesList {
			c := casesList[i].(map[string]any)
			if c["split"] == "dev" {
				src := c["source"].(map[string]any)
				src["body"] = "zzzz qqqq xxxx yyyy"
				c["expected_relevant_clauses"] = []map[string]any{{"doc_key": "csa", "clause_id": "pago"}}
				c["expected_contradictions"] = []map[string]any{}
			}
		}
		badCasesBytes, _ := json.Marshal(manifest)
		if err := os.WriteFile(filepath.Join(failDSDir, "cases.json"), badCasesBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		var failOut bytes.Buffer
		err = RunEvalRAGCommand(ctx, []string{
			"--dataset-dir", failDSDir,
			"--splits", "dev",
			"--strategies", "rrf",
			"--top-k", "1",
			"--provider", "fake",
			"--check-thresholds",
		}, envOf(map[string]string{
			"LEXDAG_ALLOW_EVAL": "true",
			"LEXDAG_APP_DSN":    appDSN,
		}), &failOut)
		if err == nil || !strings.Contains(failOut.String(), "Compuertas de no-regresión: FAIL") {
			t.Fatalf("esperaba error y reporte FAIL ante violación de --check-thresholds; err=%v out=%s", err, failOut.String())
		}
	})
}
