package eval

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRF6_ReportsAndThresholds(t *testing.T) {
	t.Run("RF-6: WriteJSONReport, FormatMarkdownReport en español (sin texto contractual ni PII, advertencia modo fake) y EvaluateThresholds detectando violaciones de D-13, FTS embed, ahorro de tokens y calidad", func(t *testing.T) {
		cmpRRF := BaselineComparison{
			BaselineStrategy:     StrategyFullContext,
			LLMInputReductionPct: 35.0, // inferior al mínimo 50%
			TokenReductionPct:    30.4,
		}
		rep := &EvalReport{
			SchemaVersion:       SchemaVersion,
			GeneratedAt:         time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC),
			Provider:            "fake",
			EmbedModel:          "fake-hash-768",
			GenModel:            "fake-detector-v1",
			TokenAccountingMode: "estimated",
			TopK:                8,
			RRFK:                60,
			StressDocs:          30,
			StressSeed:          42,
			Pricing:             DefaultGeminiPricing(),
			Splits: []SplitReport{
				{
					Split:     SplitStress,
					DocCount:  30,
					CaseCount: 22,
					Strategies: []StrategyReport{
						{
							Strategy:   StrategyFullContext,
							Retrieval:  RetrievalMetrics{Applicable: false},
							Detection:  DetectionMetrics{Precision: 1, Recall: 1, F1: 1, FPR: 0, CriticalViolations: 0},
							Efficiency: EfficiencyMetrics{LLMInputTokens: 10000, TotalTokens: 10200, ProjectedGeminiCostUSD: 0.0035},
						},
						{
							Strategy:   StrategyFTS,
							Retrieval:  RetrievalMetrics{Applicable: true, RecallAt5: 0.8, RecallAtK: 0.85, MRR: 0.82, HitRateAtK: 0.9},
							Detection:  DetectionMetrics{Precision: 0.9, Recall: 0.8, F1: 0.85, FPR: 0.05, CriticalViolations: 1}, // viola D-13
							Efficiency: EfficiencyMetrics{EmbedCalls: 2, LLMInputTokens: 2000, TotalTokens: 2100},                  // viola FTS 0 embed
						},
						{
							Strategy:   StrategyRRF,
							Retrieval:  RetrievalMetrics{Applicable: true, RecallAt5: 0.85, RecallAtK: 0.90, MRR: 0.88, HitRateAtK: 0.95},
							Detection:  DetectionMetrics{Precision: 0.9, Recall: 0.9, F1: 0.9, FPR: 0.35, CriticalViolations: 0}, // viola MaxRRFFPR
							Efficiency: EfficiencyMetrics{EmbedCalls: 10, EmbedTokens: 500, LLMInputTokens: 6500, TotalTokens: 7100},
							Comparison: &cmpRRF,
						},
					},
				},
			},
		}

		// 1. WriteJSONReport produce JSON válido con schema_version: 1.
		var buf bytes.Buffer
		if err := WriteJSONReport(&buf, rep); err != nil {
			t.Fatalf("WriteJSONReport falló: %v", err)
		}
		var parsed map[string]any
		if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
			t.Fatalf("JSON inválido: %v", err)
		}
		if int(parsed["schema_version"].(float64)) != SchemaVersion {
			t.Fatalf("schema_version inesperada en JSON: %v", parsed["schema_version"])
		}

		// 2. FormatMarkdownReport contiene secciones en español, N/A para full_context y nota fake.
		md := FormatMarkdownReport(rep)
		for _, want := range []string{
			"### Recuperación",
			"### Detección End-to-End",
			"### Eficiencia",
			"Ahorro LLM In / Total vs. Full-Context",
			"35.0% / 30.4%",
			"N/A",
			"provider=fake",
		} {
			if !strings.Contains(md, want) {
				t.Fatalf("reporte Markdown carece de %q:\n%s", want, md)
			}
		}

		// Nota metodológica para modo mixed (provider=gemini).
		gemRep := *rep
		gemRep.Provider = "gemini"
		gemRep.TokenAccountingMode = "mixed"
		gemMD := FormatMarkdownReport(&gemRep)
		if !strings.Contains(gemMD, "UsageMetadata") || !strings.Contains(gemMD, "ceil(runes/4)") {
			t.Fatalf("reporte mixed carece de nota metodológica esperada:\n%s", gemMD)
		}

		// 3. EvaluateThresholds detecta las 4 violaciones sembradas.
		viols := EvaluateThresholds(rep, DefaultThresholds())
		rules := map[string]bool{}
		for _, v := range viols {
			rules[v.Rule] = true
		}
		for _, wantRule := range []string{
			"d13_zero_critical",
			"fts_zero_embed_calls",
			"rrf_max_fpr",
			"stress_token_savings",
		} {
			if !rules[wantRule] {
				t.Fatalf("EvaluateThresholds no detectó %s; obtuve %+v", wantRule, viols)
			}
		}
	})
}
