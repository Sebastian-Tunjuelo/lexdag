package eval

import (
	"math"
	"sort"
	"time"
)

// PricingTable define tarifas en USD por 1M de tokens para estimación transparente de costos.
type PricingTable struct {
	Reference         string  `json:"reference"`
	EmbedUSDPer1M     float64 `json:"embed_usd_per_1m"`
	LLMInputUSDPer1M  float64 `json:"llm_input_usd_per_1m"`
	LLMOutputUSDPer1M float64 `json:"llm_output_usd_per_1m"`
}

// DefaultGeminiPricing devuelve las tarifas de referencia para gemini-embedding-001 y gemini-2.5-flash.
func DefaultGeminiPricing() PricingTable {
	return PricingTable{
		Reference:         "gemini-reference-2026-12",
		EmbedUSDPer1M:     0.15,
		LLMInputUSDPer1M:  0.30,
		LLMOutputUSDPer1M: 2.50,
	}
}

// RetrievalMetrics agrupa métricas de recuperación aplicables solo a estrategias con ranking (fts, vector, rrf).
type RetrievalMetrics struct {
	Applicable     bool    `json:"applicable"`
	EvaluatedCases int     `json:"evaluated_cases"`
	RecallAt5      float64 `json:"recall_at_5"`
	RecallAtK      float64 `json:"recall_at_k"`
	MRR            float64 `json:"mrr"`
	HitRateAtK     float64 `json:"hit_rate_at_k"`
}

// DetectionMetrics agrupa métricas end-to-end tras ValidateAndNormalizeFindings.
type DetectionMetrics struct {
	TotalCases              int     `json:"total_cases"`
	PositiveCases           int     `json:"positive_cases"`
	NegativeCases           int     `json:"negative_cases"`
	TP                      int     `json:"tp"`
	FP                      int     `json:"fp"`
	FN                      int     `json:"fn"`
	Precision               float64 `json:"precision"`
	Recall                  float64 `json:"recall"`
	F1                      float64 `json:"f1"`
	FPR                     float64 `json:"fpr"`
	DiscardedHallucinations int     `json:"discarded_hallucinations"`
	CriticalViolations      int     `json:"critical_violations"`
}

// EfficiencyMetrics resume consumo de tokens, costo estimado/proyectado y latencias.
type EfficiencyMetrics struct {
	EmbedCalls             int64   `json:"embed_calls"`
	IndexEmbedTokens       int64   `json:"index_embed_tokens"`
	QueryEmbedTokens       int64   `json:"query_embed_tokens"`
	EmbedTokens            int64   `json:"embed_tokens"`
	LLMCalls               int64   `json:"llm_calls"`
	LLMInputTokens         int64   `json:"llm_input_tokens"`
	LLMOutputTokens        int64   `json:"llm_output_tokens"`
	TotalTokens            int64   `json:"total_tokens"`
	AvgTokensPerCase       float64 `json:"avg_tokens_per_case"`
	EstimatedCostUSD       float64 `json:"estimated_cost_usd"`
	ProjectedGeminiCostUSD float64 `json:"projected_gemini_cost_usd"`
	IndexingLatencyMs      float64 `json:"indexing_latency_ms"`
	MeanLatencyMs          float64 `json:"mean_latency_ms"`
	P50LatencyMs           float64 `json:"p50_latency_ms"`
	P95LatencyMs           float64 `json:"p95_latency_ms"`
	TotalLatencyMs         float64 `json:"total_latency_ms"`
}

// BaselineComparison describe el ahorro relativo frente a full_context.
type BaselineComparison struct {
	BaselineStrategy       string  `json:"baseline_strategy"`
	TokenReductionPct      float64 `json:"token_reduction_pct"`
	LLMInputReductionPct   float64 `json:"llm_input_reduction_pct"`
	ProjectedCostSavingPct float64 `json:"projected_cost_saving_pct"`
	LatencyReductionPct    float64 `json:"latency_reduction_pct"`
}

// CaseResult almacena el resultado individual de un caso usando únicamente identificadores (sin texto ni PII).
type CaseResult struct {
	CaseID                  string      `json:"case_id"`
	Category                string      `json:"category"`
	Retrieved               []ClauseRef `json:"retrieved,omitempty"`
	PredictedContradictions []ClauseRef `json:"predicted_contradictions"`
	UnrelatedFP             int         `json:"unrelated_fp,omitempty"`
	TP                      int         `json:"tp"`
	FP                      int         `json:"fp"`
	FN                      int         `json:"fn"`
	DiscardedHallucinations int         `json:"discarded_hallucinations"`
	CriticalViolations      int         `json:"critical_violations"`
	QueryEmbedCalls         int64       `json:"query_embed_calls"`
	QueryEmbedTokens        int64       `json:"query_embed_tokens"`
	LLMCalls                int64       `json:"llm_calls"`
	LLMInputTokens          int64       `json:"llm_input_tokens"`
	LLMOutputTokens         int64       `json:"llm_output_tokens"`
	RetrievalLatencyMs      float64     `json:"retrieval_latency_ms"`
	DetectionLatencyMs      float64     `json:"detection_latency_ms"`
	TotalLatencyMs          float64     `json:"total_latency_ms"`
}

// StrategyReport consolida los resultados y métricas de una estrategia en un split.
type StrategyReport struct {
	Strategy   string              `json:"strategy"`
	Retrieval  RetrievalMetrics    `json:"retrieval"`
	Detection  DetectionMetrics    `json:"detection"`
	Efficiency EfficiencyMetrics   `json:"efficiency"`
	Comparison *BaselineComparison `json:"vs_baseline,omitempty"`
	Cases      []CaseResult        `json:"cases"`
}

// SplitReport agrupa los reportes de todas las estrategias ejecutadas sobre un split.
type SplitReport struct {
	Split      string           `json:"split"`
	DocCount   int              `json:"doc_count"`
	CaseCount  int              `json:"case_count"`
	Strategies []StrategyReport `json:"strategies"`
}

// EvalReport es el artefacto JSON/Markdown raíz de una corrida evaluativa.
type EvalReport struct {
	SchemaVersion       int           `json:"schema_version"`
	GeneratedAt         time.Time     `json:"generated_at"`
	Provider            string        `json:"provider"`
	EmbedModel          string        `json:"embed_model"`
	GenModel            string        `json:"gen_model"`
	TokenAccountingMode string        `json:"token_accounting_mode"` // "mixed" | "estimated"
	TopK                int           `json:"top_k"`
	RRFK                int           `json:"rrf_k"`
	StressDocs          int           `json:"stress_docs"`
	StressSeed          int64         `json:"stress_seed"`
	Pricing             PricingTable  `json:"pricing"`
	Splits              []SplitReport `json:"splits"`
}

// ComputeStrategyMetrics calcula de forma pura las métricas separadas de recuperación, detección y eficiencia.
func ComputeStrategyMetrics(
	strategy string,
	cases []EvalCase,
	results []CaseResult,
	topK int,
	indexEmbedCalls int64,
	indexEmbedTokens int64,
	indexingLatency time.Duration,
	provider string,
	pricing PricingTable,
) StrategyReport {
	caseByID := make(map[string]EvalCase, len(cases))
	for _, c := range cases {
		caseByID[c.ID] = c
	}

	ret := RetrievalMetrics{
		Applicable: strategy != StrategyFullContext,
	}
	var sumR5, sumRK, sumMRR, sumHit float64

	det := DetectionMetrics{
		TotalCases: len(cases),
	}
	negativesWithFP := 0

	eff := EfficiencyMetrics{
		EmbedCalls:        indexEmbedCalls,
		IndexEmbedTokens:  indexEmbedTokens,
		IndexingLatencyMs: durationMs(indexingLatency),
	}
	latencies := make([]float64, 0, len(results))

	for i := range results {
		res := &results[i]
		ec, hasCase := caseByID[res.CaseID]
		if hasCase {
			// Recalcular TP/FP/FN de manera canónica sobre el resultado del caso.
			expectedSet := refSet(ec.ExpectedContradictions)
			predSet := refSet(res.PredictedContradictions)
			tp, fp, fn := 0, 0, 0
			for p := range predSet {
				if expectedSet[p] {
					tp++
				} else {
					fp++
				}
			}
			for e := range expectedSet {
				if !predSet[e] {
					fn++
				}
			}
			// Hallazgos válidos entre dos terceros ajenos a source nunca pueden contar como TP.
			fp += res.UnrelatedFP
			res.TP, res.FP, res.FN = tp, fp, fn

			if len(ec.ExpectedContradictions) > 0 {
				det.PositiveCases++
			} else {
				det.NegativeCases++
				if fp > 0 {
					negativesWithFP++
				}
			}

			if ret.Applicable && len(ec.ExpectedRelevantClauses) > 0 {
				ret.EvaluatedCases++
				r5, rk, mrr, hit := scoreCaseRetrieval(ec.ExpectedRelevantClauses, res.Retrieved, topK)
				sumR5 += r5
				sumRK += rk
				sumMRR += mrr
				sumHit += hit
			}
		}

		det.TP += res.TP
		det.FP += res.FP
		det.FN += res.FN
		det.DiscardedHallucinations += res.DiscardedHallucinations
		det.CriticalViolations += res.CriticalViolations

		eff.EmbedCalls += res.QueryEmbedCalls
		eff.QueryEmbedTokens += res.QueryEmbedTokens
		eff.LLMCalls += res.LLMCalls
		eff.LLMInputTokens += res.LLMInputTokens
		eff.LLMOutputTokens += res.LLMOutputTokens
		eff.TotalLatencyMs += res.TotalLatencyMs
		latencies = append(latencies, res.TotalLatencyMs)
	}

	if ret.Applicable && ret.EvaluatedCases > 0 {
		denom := float64(ret.EvaluatedCases)
		ret.RecallAt5 = sanitizeFloat(sumR5 / denom)
		ret.RecallAtK = sanitizeFloat(sumRK / denom)
		ret.MRR = sanitizeFloat(sumMRR / denom)
		ret.HitRateAtK = sanitizeFloat(sumHit / denom)
	}

	if det.TP+det.FP == 0 {
		if det.FN == 0 {
			det.Precision = 1.0
		} else {
			det.Precision = 0.0
		}
	} else {
		det.Precision = sanitizeFloat(float64(det.TP) / float64(det.TP+det.FP))
	}

	if det.TP+det.FN == 0 {
		det.Recall = 1.0
	} else {
		det.Recall = sanitizeFloat(float64(det.TP) / float64(det.TP+det.FN))
	}

	if det.Precision+det.Recall == 0 {
		det.F1 = 0.0
	} else {
		det.F1 = sanitizeFloat(2 * det.Precision * det.Recall / (det.Precision + det.Recall))
	}

	if det.NegativeCases == 0 {
		det.FPR = 0.0
	} else {
		det.FPR = sanitizeFloat(float64(negativesWithFP) / float64(det.NegativeCases))
	}

	eff.EmbedTokens = eff.IndexEmbedTokens + eff.QueryEmbedTokens
	eff.TotalTokens = eff.EmbedTokens + eff.LLMInputTokens + eff.LLMOutputTokens
	if len(results) > 0 {
		eff.AvgTokensPerCase = sanitizeFloat(float64(eff.TotalTokens) / float64(len(results)))
		eff.MeanLatencyMs = sanitizeFloat(eff.TotalLatencyMs / float64(len(results)))
	}

	projected := (float64(eff.EmbedTokens)*pricing.EmbedUSDPer1M +
		float64(eff.LLMInputTokens)*pricing.LLMInputUSDPer1M +
		float64(eff.LLMOutputTokens)*pricing.LLMOutputUSDPer1M) / 1_000_000.0
	eff.ProjectedGeminiCostUSD = sanitizeFloat(projected)
	if provider == "fake" {
		eff.EstimatedCostUSD = 0.0
	} else {
		eff.EstimatedCostUSD = eff.ProjectedGeminiCostUSD
	}

	sort.Float64s(latencies)
	eff.P50LatencyMs = sanitizeFloat(nearestRankPercentile(latencies, 0.50))
	eff.P95LatencyMs = sanitizeFloat(nearestRankPercentile(latencies, 0.95))
	eff.IndexingLatencyMs = sanitizeFloat(eff.IndexingLatencyMs)
	eff.TotalLatencyMs = sanitizeFloat(eff.TotalLatencyMs)

	return StrategyReport{
		Strategy:   strategy,
		Retrieval:  ret,
		Detection:  det,
		Efficiency: eff,
		Cases:      results,
	}
}

// CompareAgainstBaseline calcula reducciones porcentuales respecto a la estrategia baseline (full_context).
func CompareAgainstBaseline(baseline, target StrategyReport) BaselineComparison {
	return BaselineComparison{
		BaselineStrategy:       baseline.Strategy,
		TokenReductionPct:      reductionPct(float64(baseline.Efficiency.TotalTokens), float64(target.Efficiency.TotalTokens)),
		LLMInputReductionPct:   reductionPct(float64(baseline.Efficiency.LLMInputTokens), float64(target.Efficiency.LLMInputTokens)),
		ProjectedCostSavingPct: reductionPct(baseline.Efficiency.ProjectedGeminiCostUSD, target.Efficiency.ProjectedGeminiCostUSD),
		LatencyReductionPct:    reductionPct(baseline.Efficiency.TotalLatencyMs, target.Efficiency.TotalLatencyMs),
	}
}

func reductionPct(baseVal, targetVal float64) float64 {
	if baseVal <= 0 || math.IsNaN(baseVal) || math.IsInf(baseVal, 0) {
		return 0.0
	}
	return sanitizeFloat((baseVal - targetVal) / baseVal * 100.0)
}

func scoreCaseRetrieval(expected, retrieved []ClauseRef, topK int) (r5, rk, mrr, hit float64) {
	expSet := refSet(expected)
	if len(expSet) == 0 {
		return 0, 0, 0, 0
	}
	limitK := topK
	if limitK <= 0 || limitK > len(retrieved) {
		limitK = len(retrieved)
	}
	limit5 := 5
	if limit5 > limitK {
		limit5 = limitK
	}

	seen := make(map[ClauseRef]bool, len(retrieved))
	found5 := 0
	foundK := 0
	rank := 0
	firstRR := 0.0
	for _, ref := range retrieved {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		rank++
		if rank > limitK {
			break
		}
		if expSet[ref] {
			foundK++
			if rank <= limit5 {
				found5++
			}
			if firstRR == 0.0 {
				firstRR = 1.0 / float64(rank)
			}
		}
	}
	denom := float64(len(expSet))
	r5 = float64(found5) / denom
	rk = float64(foundK) / denom
	mrr = firstRR
	if foundK > 0 {
		hit = 1.0
	}
	return r5, rk, mrr, hit
}

func refSet(refs []ClauseRef) map[ClauseRef]bool {
	s := make(map[ClauseRef]bool, len(refs))
	for _, r := range refs {
		s[r] = true
	}
	return s
}

func nearestRankPercentile(sorted []float64, p float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0.0
	}
	idx := int(math.Ceil(p*float64(n))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return sorted[idx]
}

func sanitizeFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0.0
	}
	return v
}

func durationMs(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000.0
}
