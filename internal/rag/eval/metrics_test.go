package eval

import (
	"math"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	"pgregory.net/rapid"
)

func assertFinite(t interface {
	Helper()
	Fatalf(string, ...any)
}, name string, v float64) {
	t.Helper()
	if math.IsNaN(v) || math.IsInf(v, 0) {
		t.Fatalf("métrica %s no finita: %v", name, v)
	}
}

func TestRF5_ComputeStrategyMetricsAndRapid(t *testing.T) {
	t.Run("RF-5: ComputeStrategyMetrics y CompareAgainstBaseline (Recall@5/K, MRR, Precision/Recall/F1/FPR, tokens/costo/latencia, N/A en full_context, cero NaN/Inf y propiedades rapid)", func(t *testing.T) {
		pricing := DefaultGeminiPricing()

		// 1. full_context debe reportar Retrieval.Applicable = false y costo real 0 en provider fake.
		emptyRes := ComputeStrategyMetrics(StrategyFullContext, nil, nil, 8, 0, 0, 0, "fake", pricing)
		if emptyRes.Retrieval.Applicable {
			t.Fatal("full_context no debe tener Retrieval.Applicable = true")
		}
		assertFinite(t, "precision", emptyRes.Detection.Precision)
		assertFinite(t, "recall", emptyRes.Detection.Recall)
		assertFinite(t, "f1", emptyRes.Detection.F1)
		assertFinite(t, "fpr", emptyRes.Detection.FPR)
		if emptyRes.Efficiency.EstimatedCostUSD != 0 {
			t.Fatalf("provider fake debe tener EstimatedCostUSD = 0, obtuve %f", emptyRes.Efficiency.EstimatedCostUSD)
		}

		// 2. Caso concreto con 1 positivo y 1 negativo difícil.
		cases := []EvalCase{
			{
				ID:                      "c1",
				Split:                   SplitDev,
				Category:                CategoryLexicalContradiction,
				ExpectedRelevantClauses: []ClauseRef{{DocKey: "csa", ClauseID: "a"}, {DocKey: "dpa", ClauseID: "b"}},
				ExpectedContradictions:  []ClauseRef{{DocKey: "csa", ClauseID: "a"}},
			},
			{
				ID:                      "c2",
				Split:                   SplitDev,
				Category:                CategoryHardNegative,
				ExpectedRelevantClauses: []ClauseRef{{DocKey: "csa", ClauseID: "a"}},
				ExpectedContradictions:  []ClauseRef{},
			},
		}
		results := []CaseResult{
			{
				CaseID: "c1",
				Retrieved: []ClauseRef{
					{DocKey: "sla", ClauseID: "x"},
					{DocKey: "csa", ClauseID: "a"}, // rank 2
					{DocKey: "sla", ClauseID: "y"},
					{DocKey: "sla", ClauseID: "z"},
					{DocKey: "sla", ClauseID: "w"},
					{DocKey: "dpa", ClauseID: "b"}, // rank 6 -> fuera de @5, dentro de @8
				},
				PredictedContradictions: []ClauseRef{{DocKey: "csa", ClauseID: "a"}},
				LLMCalls:                1,
				LLMInputTokens:          200,
				LLMOutputTokens:         50,
				TotalLatencyMs:          10,
			},
			{
				CaseID:                  "c2",
				Retrieved:               []ClauseRef{{DocKey: "csa", ClauseID: "a"}}, // rank 1
				PredictedContradictions: []ClauseRef{{DocKey: "csa", ClauseID: "a"}}, // FP en negativo
				LLMCalls:                1,
				LLMInputTokens:          100,
				LLMOutputTokens:         20,
				TotalLatencyMs:          40,
			},
		}

		rep := ComputeStrategyMetrics(StrategyRRF, cases, results, 8, 1, 500, 15*time.Millisecond, "gemini", pricing)
		if !rep.Retrieval.Applicable || rep.Retrieval.EvaluatedCases != 2 {
			t.Fatalf("retrieval inesperado: %+v", rep.Retrieval)
		}
		// c1: R@5=0.5, R@8=1.0, MRR=0.5; c2: R@5=1.0, R@8=1.0, MRR=1.0
		if math.Abs(rep.Retrieval.RecallAt5-0.75) > 1e-9 {
			t.Fatalf("Recall@5 inesperado: %f", rep.Retrieval.RecallAt5)
		}
		if math.Abs(rep.Retrieval.RecallAtK-1.0) > 1e-9 {
			t.Fatalf("Recall@K inesperado: %f", rep.Retrieval.RecallAtK)
		}
		if math.Abs(rep.Retrieval.MRR-0.75) > 1e-9 {
			t.Fatalf("MRR inesperado: %f", rep.Retrieval.MRR)
		}
		if rep.Detection.TP != 1 || rep.Detection.FP != 1 || rep.Detection.FN != 0 {
			t.Fatalf("conteos TP/FP/FN inesperados: %+v", rep.Detection)
		}
		if math.Abs(rep.Detection.FPR-1.0) > 1e-9 {
			t.Fatalf("FPR inesperado: %f", rep.Detection.FPR)
		}
		if rep.Efficiency.P50LatencyMs != 10 || rep.Efficiency.P95LatencyMs != 40 {
			t.Fatalf("percentiles nearest-rank inesperados: p50=%f p95=%f", rep.Efficiency.P50LatencyMs, rep.Efficiency.P95LatencyMs)
		}
		if rep.Efficiency.EstimatedCostUSD <= 0 {
			t.Fatalf("provider gemini debe calcular EstimatedCostUSD > 0: %f", rep.Efficiency.EstimatedCostUSD)
		}

		// CompareAgainstBaseline contra full_context con el doble de tokens.
		base := ComputeStrategyMetrics(StrategyFullContext, cases, []CaseResult{
			{CaseID: "c1", LLMInputTokens: 600, LLMOutputTokens: 100, TotalLatencyMs: 100},
			{CaseID: "c2", LLMInputTokens: 600, LLMOutputTokens: 100, TotalLatencyMs: 100},
		}, 8, 0, 0, 0, "gemini", pricing)
		cmp := CompareAgainstBaseline(base, rep)
		if math.Abs(cmp.LLMInputReductionPct-75.0) > 1e-9 {
			t.Fatalf("LLMInputReductionPct inesperado: %f", cmp.LLMInputReductionPct)
		}

		// 3. Propiedades rapid: invariantes matemáticas sobre entradas arbitrarias.
		rapid.Check(t, func(rt *rapid.T) {
			nCases := rapid.IntRange(0, 12).Draw(rt, "nCases")
			k := rapid.IntRange(5, 15).Draw(rt, "topK")
			pool := []ClauseRef{
				{DocKey: "d1", ClauseID: "c1"},
				{DocKey: "d1", ClauseID: "c2"},
				{DocKey: "d2", ClauseID: "c1"},
				{DocKey: "d2", ClauseID: "c2"},
				{DocKey: "d3", ClauseID: "c1"},
				{DocKey: "d3", ClauseID: "c2"},
			}
			rc := make([]EvalCase, nCases)
			rr := make([]CaseResult, nCases)
			for i := 0; i < nCases; i++ {
				id := "case-" + string(rune('a'+i))
				nExp := rapid.IntRange(0, 3).Draw(rt, "nExp")
				nPred := rapid.IntRange(0, 3).Draw(rt, "nPred")
				nRet := rapid.IntRange(0, 8).Draw(rt, "nRet")
				var exp, pred, retList []ClauseRef
				for j := 0; j < nExp; j++ {
					exp = append(exp, pool[rapid.IntRange(0, len(pool)-1).Draw(rt, "exp")])
				}
				for j := 0; j < nPred; j++ {
					pred = append(pred, pool[rapid.IntRange(0, len(pool)-1).Draw(rt, "pred")])
				}
				for j := 0; j < nRet; j++ {
					retList = append(retList, pool[rapid.IntRange(0, len(pool)-1).Draw(rt, "ret")])
				}
				rc[i] = EvalCase{
					ID:                      id,
					ExpectedRelevantClauses: exp,
					ExpectedContradictions:  exp,
				}
				rr[i] = CaseResult{
					CaseID:                  id,
					Retrieved:               retList,
					PredictedContradictions: pred,
					LLMInputTokens:          int64(rapid.IntRange(0, 5000).Draw(rt, "inTok")),
					LLMOutputTokens:         int64(rapid.IntRange(0, 500).Draw(rt, "outTok")),
					TotalLatencyMs:          float64(rapid.IntRange(0, 2000).Draw(rt, "lat")),
				}
			}

			got := ComputeStrategyMetrics(StrategyRRF, rc, rr, k, 1, 100, time.Millisecond, "fake", pricing)
			for name, val := range map[string]float64{
				"Recall@5":  got.Retrieval.RecallAt5,
				"Recall@K":  got.Retrieval.RecallAtK,
				"MRR":       got.Retrieval.MRR,
				"HitRate@K": got.Retrieval.HitRateAtK,
				"Precision": got.Detection.Precision,
				"Recall":    got.Detection.Recall,
				"F1":        got.Detection.F1,
				"FPR":       got.Detection.FPR,
			} {
				assertFinite(rt, name, val)
				if val < -1e-9 || val > 1.0+1e-9 {
					rt.Fatalf("métrica %s fuera de [0,1]: %f", name, val)
				}
			}
			if got.Retrieval.RecallAt5 > got.Retrieval.RecallAtK+1e-9 {
				rt.Fatalf("Recall@5 (%f) > Recall@K (%f) para K=%d", got.Retrieval.RecallAt5, got.Retrieval.RecallAtK, k)
			}
			if got.Efficiency.P50LatencyMs > got.Efficiency.P95LatencyMs+1e-9 {
				rt.Fatalf("P50 (%f) > P95 (%f)", got.Efficiency.P50LatencyMs, got.Efficiency.P95LatencyMs)
			}
		})

		// 4. Propiedad rapid: simetría de pares canónicos (A,B) == (B,A) en extracción de contraparte.
		rapid.Check(t, func(rt *rapid.T) {
			docA := rapid.SampledFrom([]string{"csa", "dpa", "sla", "nda"}).Draw(rt, "docA")
			idA := rapid.SampledFrom([]string{"c1", "c2", "c3"}).Draw(rt, "idA")
			docB := rapid.SampledFrom([]string{"csa", "dpa", "sla", "nda"}).Draw(rt, "docB")
			idB := rapid.SampledFrom([]string{"c1", "c2", "c3"}).Draw(rt, "idB")
			if docA == docB && idA == idB {
				return
			}
			bodyA := "El proveedor notificará el incidente en un plazo de 24 horas calendario."
			bodyB := "El proveedor notificará el incidente en un plazo de 72 horas calendario."
			src := ai.ClauseInput{DocKey: docA, ClauseID: idA, Heading: "Aviso A", Body: bodyA}
			docs := map[string]*clause.Document{
				docA: {
					Meta:    clause.Frontmatter{DocKey: docA},
					Clauses: []clause.Clause{{ID: idA, NormalizedHeading: "Aviso A", NormalizedBody: bodyA}},
					ByID:    map[string]int{idA: 0},
				},
			}
			if docB == docA {
				docs[docA].Clauses = append(docs[docA].Clauses, clause.Clause{ID: idB, NormalizedHeading: "Aviso B", NormalizedBody: bodyB})
				docs[docA].ByID[idB] = 1
			} else {
				docs[docB] = &clause.Document{
					Meta:    clause.Frontmatter{DocKey: docB},
					Clauses: []clause.Clause{{ID: idB, NormalizedHeading: "Aviso B", NormalizedBody: bodyB}},
					ByID:    map[string]int{idB: 0},
				}
			}
			valAB := rag.ValidateAndNormalizeFindings(docs, []ai.RawContradiction{{
				SourceDocKey: docA, SourceClauseID: idA, RelatedDocKey: docB, RelatedClauseID: idB,
				SourceExcerpt: bodyA, RelatedExcerpt: bodyB, Explanation: "plazos distintos", SeverityHint: "critical",
			}})
			valBA := rag.ValidateAndNormalizeFindings(docs, []ai.RawContradiction{{
				SourceDocKey: docB, SourceClauseID: idB, RelatedDocKey: docA, RelatedClauseID: idA,
				SourceExcerpt: bodyB, RelatedExcerpt: bodyA, Explanation: "plazos distintos", SeverityHint: "critical",
			}})
			pAB, uAB, cAB := extractCounterpartyPredictions(src, valAB)
			pBA, uBA, cBA := extractCounterpartyPredictions(src, valBA)
			if len(pAB) != 1 || len(pBA) != 1 || pAB[0] != pBA[0] || uAB != 0 || uBA != 0 || cAB != 0 || cBA != 0 {
				rt.Fatalf("asimetría en par canónico: AB=(%v,%d,%d) BA=(%v,%d,%d)", pAB, uAB, cAB, pBA, uBA, cBA)
			}
		})
	})
}
