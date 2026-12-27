package eval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
)

func datasetRootPath() string {
	return filepath.Join("..", "..", "..", "datasets", "eval-rag")
}

func TestRF1_LoadDataset(t *testing.T) {
	t.Run("RF-1: LoadDataset carga datasets/eval-rag/ (corpus CC BY 4.0 parseable, >=20 casos en dev y held_out, negativos difíciles y prompt injection) y rechaza esquemas/referencias inválidas", func(t *testing.T) {
		ds, err := LoadDataset(datasetRootPath())
		if err != nil {
			t.Fatalf("LoadDataset falló: %v", err)
		}
		if ds.SchemaVersion != SchemaVersion {
			t.Fatalf("schema_version inesperada: %d", ds.SchemaVersion)
		}
		if len(ds.CorpusDocs) < 5 {
			t.Fatalf("esperaba >= 5 documentos base en corpus, obtuve %d", len(ds.CorpusDocs))
		}
		for _, want := range []string{"csa", "dpa", "sla", "nda", "ai-addendum"} {
			if _, ok := ds.CorpusDocs[want]; !ok {
				t.Fatalf("falta documento base requerido %q", want)
			}
		}

		dev := ds.CasesForSplit(SplitDev)
		held := ds.CasesForSplit(SplitHeldOut)
		if len(dev) < 12 || len(held) < 8 || len(ds.Cases) < 20 {
			t.Fatalf("conteos insuficientes: total=%d dev=%d held_out=%d", len(ds.Cases), len(dev), len(held))
		}

		checkSplitCategories := func(name string, cases []EvalCase) {
			cats := map[string]int{}
			for _, c := range cases {
				cats[c.Category]++
			}
			for _, req := range []string{
				CategoryLexicalContradiction,
				CategorySemanticContradiction,
				CategoryObligationConflict,
				CategoryHardNegative,
				CategoryPromptInjectionNegative,
			} {
				if cats[req] == 0 {
					t.Fatalf("split %s carece de categoría %s", name, req)
				}
			}
		}
		checkSplitCategories(SplitDev, dev)
		checkSplitCategories(SplitHeldOut, held)

		// Rechazo fail-closed de schema_version inválido.
		tmpDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(tmpDir, "corpus"), 0o750); err != nil {
			t.Fatal(err)
		}
		for key, raw := range ds.RawCorpus {
			if err := os.WriteFile(filepath.Join(tmpDir, "corpus", key+".md"), []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		badSchema := manifestFile{SchemaVersion: 99, Cases: ds.Cases}
		b, _ := json.Marshal(badSchema)
		if err := os.WriteFile(filepath.Join(tmpDir, "cases.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadDataset(tmpDir); err == nil {
			t.Fatal("esperaba error para schema_version != 1")
		}

		// Rechazo fail-closed de referencia inexistente.
		casesBadRef := make([]EvalCase, len(ds.Cases))
		copy(casesBadRef, ds.Cases)
		casesBadRef[0].ExpectedRelevantClauses = []ClauseRef{{DocKey: "csa", ClauseID: "no-existe"}}
		b, _ = json.Marshal(manifestFile{SchemaVersion: 1, Cases: casesBadRef})
		if err := os.WriteFile(filepath.Join(tmpDir, "cases.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadDataset(tmpDir); err == nil {
			t.Fatal("esperaba error para expected_relevant_clauses inexistente")
		}

		// Rechazo fail-closed de caso negativo con expected_contradictions no vacío.
		casesBadNeg := make([]EvalCase, len(ds.Cases))
		copy(casesBadNeg, ds.Cases)
		for i := range casesBadNeg {
			if isNegativeCategory(casesBadNeg[i].Category) {
				casesBadNeg[i].ExpectedContradictions = []ClauseRef{{DocKey: "csa", ClauseID: "pago"}}
				break
			}
		}
		b, _ = json.Marshal(manifestFile{SchemaVersion: 1, Cases: casesBadNeg})
		if err := os.WriteFile(filepath.Join(tmpDir, "cases.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadDataset(tmpDir); err == nil {
			t.Fatal("esperaba error para caso negativo con expected_contradictions no vacío")
		}

		// Rechazo fail-closed de id duplicado.
		casesDupID := make([]EvalCase, len(ds.Cases))
		copy(casesDupID, ds.Cases)
		casesDupID[1].ID = casesDupID[0].ID
		b, _ = json.Marshal(manifestFile{SchemaVersion: 1, Cases: casesDupID})
		if err := os.WriteFile(filepath.Join(tmpDir, "cases.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadDataset(tmpDir); err == nil {
			t.Fatal("esperaba error para id duplicado")
		}
		// Rechazo fail-closed de datos adicionales tras el JSON principal.
		if err := os.WriteFile(filepath.Join(tmpDir, "cases.json"), append(b, []byte(` {"extra":true}`)...), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadDataset(tmpDir); err == nil {
			t.Fatal("esperaba error para JSON con tokens residuales")
		}
	})
}

func TestRF2_BuildStressCorpus(t *testing.T) {
	t.Run("RF-2: BuildStressCorpus valida rango 20..50, genera documentos canónicos válidos sin PII ni referencias colgantes y es determinístico por semilla", func(t *testing.T) {
		ds, err := LoadDataset(datasetRootPath())
		if err != nil {
			t.Fatalf("LoadDataset falló: %v", err)
		}

		if _, err := BuildStressCorpus(ds.CorpusDocs, 19, DefaultStressSeed); err == nil {
			t.Fatal("esperaba error para docCount < 20")
		}
		if _, err := BuildStressCorpus(ds.CorpusDocs, 51, DefaultStressSeed); err == nil {
			t.Fatal("esperaba error para docCount > 50")
		}

		c1, err := BuildStressCorpus(ds.CorpusDocs, 30, DefaultStressSeed)
		if err != nil {
			t.Fatalf("BuildStressCorpus(30) falló: %v", err)
		}
		c2, err := BuildStressCorpus(ds.CorpusDocs, 30, DefaultStressSeed)
		if err != nil {
			t.Fatalf("BuildStressCorpus(30) repeat falló: %v", err)
		}
		if len(c1) != 30 || len(c2) != 30 {
			t.Fatalf("esperaba 30 documentos, obtuve %d y %d", len(c1), len(c2))
		}
		for k, d1 := range c1 {
			d2, ok := c2[k]
			if !ok {
				t.Fatalf("falta documento %q en segunda corrida", k)
			}
			if len(d1.Clauses) < 6 {
				t.Fatalf("documento %q tiene menos de 6 cláusulas: %d", k, len(d1.Clauses))
			}
			h1, err := dag.HashDocV1(d1)
			if err != nil {
				t.Fatalf("HashDocV1(%s) d1 falló: %v", k, err)
			}
			h2, err := dag.HashDocV1(d2)
			if err != nil {
				t.Fatalf("HashDocV1(%s) d2 falló: %v", k, err)
			}
			if h1.DocTreeHash != h2.DocTreeHash {
				t.Fatalf("hash no determinístico para %q: %s != %s", k, h1.DocTreeHash, h2.DocTreeHash)
			}
		}

		// B2: verificar que colisiones con prefijos regionales y -ext- no causan bucle infinito.
		collided := make(map[string]*clause.Document, len(ds.CorpusDocs)+len(stressRegions)+1)
		for k, d := range ds.CorpusDocs {
			collided[k] = d
		}
		for _, reg := range stressRegions {
			collided["anexo-seguridad-"+reg+"-01"] = ds.CorpusDocs["csa"]
		}
		collided["anexo-seguridad-ext-01"] = ds.CorpusDocs["csa"]
		c3, err := BuildStressCorpus(collided, 25, DefaultStressSeed)
		if err != nil {
			t.Fatalf("BuildStressCorpus con colisiones falló: %v", err)
		}
		if len(c3) != 25 {
			t.Fatalf("esperaba 25 documentos tras colisión, obtuve %d", len(c3))
		}
	})
}
