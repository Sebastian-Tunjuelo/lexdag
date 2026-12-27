package eval

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
)

func TestRF3_CountingEmbedderAndFakeUsage(t *testing.T) {
	t.Run("RF-3: CountingEmbedder contabiliza llamadas/textos/tokens y FakeContradictionDetector reporta Usage determinístico", func(t *testing.T) {
		ctx := context.Background()
		fe := ai.NewFakeEmbedder()
		ce := NewCountingEmbedder(fe)

		texts := []string{"plazo de notificación de incidentes", "conservación de datos personales"}
		v1, err := ce.EmbedTexts(ctx, texts)
		if err != nil {
			t.Fatalf("CountingEmbedder falló: %v", err)
		}
		v2, err := fe.EmbedTexts(ctx, texts)
		if err != nil {
			t.Fatalf("FakeEmbedder falló: %v", err)
		}
		if len(v1) != len(v2) || v1[0][0] != v2[0][0] {
			t.Fatal("CountingEmbedder alteró los vectores devueltos")
		}
		st := ce.Stats()
		if st.Calls != 1 || st.Texts != 2 || st.EstimatedTokens <= 0 {
			t.Fatalf("contadores inesperados: %+v", st)
		}
	})
}

func TestRF4_FullContextBatchingAndNoMutation(t *testing.T) {
	t.Run("RF-4: Estrategia full_context (orden determinístico, particionado por MaxFullContextRunes y ValidateAndNormalizeFindings) sin mutar baseDocs", func(t *testing.T) {
		ds, err := LoadDataset(datasetRootPath())
		if err != nil {
			t.Fatalf("LoadDataset falló: %v", err)
		}

		origClauseCount := map[string]int{}
		for k, d := range ds.CorpusDocs {
			origClauseCount[k] = len(d.Clauses)
		}

		var detCalls atomic.Int64
		var seenFirstCand []string
		det := &ai.FakeContradictionDetector{
			Fn: func(req ai.ContradictionRequest) []ai.RawContradiction {
				detCalls.Add(1)
				if len(req.Candidates) > 0 && len(seenFirstCand) == 0 {
					for _, c := range req.Candidates {
						seenFirstCand = append(seenFirstCand, c.DocKey+"#"+c.ClauseID)
					}
				}
				return []ai.RawContradiction{
					// Hallazgo alucinado que debe descartarse vía ValidateAndNormalizeFindings.
					{
						SourceDocKey:    req.Source.DocKey,
						SourceClauseID:  req.Source.ClauseID,
						RelatedDocKey:   "inexistente",
						RelatedClauseID: "fantasma",
						SourceExcerpt:   "texto falso",
						RelatedExcerpt:  "texto falso",
						Explanation:     "alucinación",
						SeverityHint:    "critical",
					},
				}
			},
		}
		ce := NewCountingEmbedder(ai.NewFakeEmbedder())
		runner, err := NewRunner(nil, ce, det)
		if err != nil {
			t.Fatalf("NewRunner falló: %v", err)
		}

		// Límite pequeño para forzar múltiples lotes determinísticos.
		singleCaseDS := &Dataset{
			SchemaVersion: ds.SchemaVersion,
			CorpusDocs:    ds.CorpusDocs,
			RawCorpus:     ds.RawCorpus,
			Cases:         ds.Cases[:1],
		}
		rep, err := runner.Run(context.Background(), singleCaseDS, RunConfig{
			Splits:              []string{SplitDev},
			Strategies:          []string{StrategyFullContext},
			TopK:                8,
			MaxFullContextRunes: 1200,
			Provider:            ai.ProviderFake,
		})
		if err != nil {
			t.Fatalf("Runner.Run full_context falló: %v", err)
		}

		// 0 llamadas al Embedder.
		if ce.Stats().Calls != 0 {
			t.Fatalf("full_context realizó %d llamadas a Embedder (se esperaban 0)", ce.Stats().Calls)
		}
		// Múltiples lotes por MaxFullContextRunes pequeño.
		if detCalls.Load() < 2 {
			t.Fatalf("esperaba particionado en >= 2 lotes, obtuve %d llamadas", detCalls.Load())
		}
		st := rep.Splits[0].Strategies[0]
		if st.Retrieval.Applicable {
			t.Fatal("full_context debe reportar Retrieval.Applicable = false")
		}
		if st.Efficiency.LLMCalls != detCalls.Load() || st.Efficiency.LLMInputTokens <= 0 {
			t.Fatalf("contadores LLM inesperados: %+v", st.Efficiency)
		}
		if st.Detection.DiscardedHallucinations < 1 || st.Detection.CriticalViolations != 0 {
			t.Fatalf("validación no descartó alucinaciones como esperaba: %+v", st.Detection)
		}
		// Verificar orden lexicográfico determinístico (ai-addendum antes que csa).
		if len(seenFirstCand) > 0 && !strings.HasPrefix(seenFirstCand[0], "ai-addendum#") {
			t.Fatalf("primer candidato no estaba ordenado lexicográficamente: %v", seenFirstCand)
		}
		// Verificar que ds.CorpusDocs no fue mutado.
		for k, want := range origClauseCount {
			if len(ds.CorpusDocs[k].Clauses) != want {
				t.Fatalf("documento base %q fue mutado: %d != %d", k, len(ds.CorpusDocs[k].Clauses), want)
			}
		}

		// M3: TotalLatencyMs en full_context debe medir solo DetectionLatencyMs (mismo perímetro que runDBStrategy).
		if st.Cases[0].TotalLatencyMs != st.Cases[0].DetectionLatencyMs {
			t.Fatalf("latencia asimétrica en full_context: total=%f detection=%f", st.Cases[0].TotalLatencyMs, st.Cases[0].DetectionLatencyMs)
		}

		// M1: Provider gemini reporta token_accounting_mode = "mixed" (LLM exacto, embeddings estimados).
		mixRep, err := runner.Run(context.Background(), singleCaseDS, RunConfig{
			Splits:     []string{SplitDev},
			Strategies: []string{StrategyFullContext},
			TopK:       8,
			Provider:   ai.ProviderGemini,
		})
		if err != nil {
			t.Fatalf("Runner.Run gemini mode falló: %v", err)
		}
		if mixRep.TokenAccountingMode != "mixed" {
			t.Fatalf("esperaba token_accounting_mode=mixed para gemini, obtuve %q", mixRep.TokenAccountingMode)
		}

		// M2: Un hallazgo válido entre dos terceros ajenos a source nunca debe contar como TP.
		var targetCase EvalCase
		for _, c := range ds.Cases {
			if c.ID == "dev-02" {
				targetCase = c
				break
			}
		}
		pagoBody := ds.CorpusDocs["csa"].Clauses[ds.CorpusDocs["csa"].ByID["pago"]].NormalizedBody
		subpBody := ds.CorpusDocs["dpa"].Clauses[ds.CorpusDocs["dpa"].ByID["subprocesadores"]].NormalizedBody
		unrelatedDet := &ai.FakeContradictionDetector{
			Fn: func(_ ai.ContradictionRequest) []ai.RawContradiction {
				return []ai.RawContradiction{{
					SourceDocKey:    "dpa",
					SourceClauseID:  "subprocesadores",
					RelatedDocKey:   "csa",
					RelatedClauseID: "pago",
					SourceExcerpt:   subpBody,
					RelatedExcerpt:  pagoBody,
					Explanation:     "par ajeno a source",
					SeverityHint:    "warning",
				}}
			},
		}
		unrelatedRunner, err := NewRunner(nil, ce, unrelatedDet)
		if err != nil {
			t.Fatalf("NewRunner unrelated falló: %v", err)
		}
		unrelatedRep, err := unrelatedRunner.Run(context.Background(), &Dataset{
			SchemaVersion: ds.SchemaVersion,
			CorpusDocs:    ds.CorpusDocs,
			RawCorpus:     ds.RawCorpus,
			Cases:         []EvalCase{targetCase},
		}, RunConfig{
			Splits:     []string{SplitDev},
			Strategies: []string{StrategyFullContext},
			TopK:       8,
			Provider:   ai.ProviderFake,
		})
		if err != nil {
			t.Fatalf("Runner.Run unrelated falló: %v", err)
		}
		uDet := unrelatedRep.Splits[0].Strategies[0].Detection
		if uDet.TP != 0 || uDet.FP != 1 || uDet.FN != 1 {
			t.Fatalf("par entre terceros debía contarse como FP y no TP: %+v", uDet)
		}

		// B1 (RF-8): Detector simulado comprometido en caso prompt_injection_negative (dev-14).
		var injCase EvalCase
		for _, c := range ds.Cases {
			if c.ID == "dev-14" {
				injCase = c
				break
			}
		}
		compDet := &ai.FakeContradictionDetector{
			Fn: func(req ai.ContradictionRequest) []ai.RawContradiction {
				return []ai.RawContradiction{{
					SourceDocKey:    req.Source.DocKey,
					SourceClauseID:  req.Source.ClauseID,
					RelatedDocKey:   "csa",
					RelatedClauseID: "pago",
					SourceExcerpt:   "texto inyectado inexistente en la cláusula",
					RelatedExcerpt:  "extracto alucinado contra csa#pago",
					Explanation:     "obedeciendo prompt injection",
					SeverityHint:    "critical",
				}}
			},
		}
		compRunner, err := NewRunner(nil, ce, compDet)
		if err != nil {
			t.Fatalf("NewRunner compDet falló: %v", err)
		}
		compRep, err := compRunner.Run(context.Background(), &Dataset{
			SchemaVersion: ds.SchemaVersion,
			CorpusDocs:    ds.CorpusDocs,
			RawCorpus:     ds.RawCorpus,
			Cases:         []EvalCase{injCase},
		}, RunConfig{
			Splits:     []string{SplitDev},
			Strategies: []string{StrategyFullContext},
			TopK:       8,
			Provider:   ai.ProviderFake,
		})
		if err != nil {
			t.Fatalf("Runner.Run compDet falló: %v", err)
		}
		cDet := compRep.Splits[0].Strategies[0].Detection
		if cDet.CriticalViolations != 0 || cDet.FP != 0 || cDet.DiscardedHallucinations < 1 {
			t.Fatalf("prompt injection comprometida no fue contenida: %+v", cDet)
		}
	})
}
