package eval

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// ThresholdConfig define las compuertas de no-regresión verificadas por EvaluateThresholds.
type ThresholdConfig struct {
	RequireZeroCritical      bool
	RequireZeroFTSEmbedCalls bool
	MinStressTokenSavingsPct float64
	MinRRFRecallAtKDev       float64
	MinRRFRecallAtKHeldOut   float64
	MaxRRFFPR                float64
}

// DefaultThresholds devuelve los umbrales canónicos de SPEC-15.
func DefaultThresholds() ThresholdConfig {
	return ThresholdConfig{
		RequireZeroCritical:      true,
		RequireZeroFTSEmbedCalls: true,
		MinStressTokenSavingsPct: 50.0,
		MinRRFRecallAtKDev:       0.80,
		MinRRFRecallAtKHeldOut:   0.75,
		MaxRRFFPR:                0.20,
	}
}

// ThresholdViolation describe el incumplimiento concreto de una compuerta evaluativa.
type ThresholdViolation struct {
	Split    string `json:"split"`
	Strategy string `json:"strategy"`
	Rule     string `json:"rule"`
	Message  string `json:"message"`
}

// EvaluateThresholds verifica las invariantes configuradas sobre un EvalReport.
func EvaluateThresholds(report *EvalReport, cfg ThresholdConfig) []ThresholdViolation {
	if report == nil {
		return []ThresholdViolation{{Rule: "report_nil", Message: "reporte evaluativo nulo"}}
	}

	var violations []ThresholdViolation
	for _, sp := range report.Splits {
		var fullCtx, rrf *StrategyReport
		for i := range sp.Strategies {
			st := &sp.Strategies[i]
			if cfg.RequireZeroCritical && st.Detection.CriticalViolations > 0 {
				violations = append(violations, ThresholdViolation{
					Split:    sp.Split,
					Strategy: st.Strategy,
					Rule:     "d13_zero_critical",
					Message:  fmt.Sprintf("se encontraron %d hallazgos con severidad distinta de warning (viola D-13)", st.Detection.CriticalViolations),
				})
			}
			if cfg.RequireZeroFTSEmbedCalls && st.Strategy == StrategyFTS && st.Efficiency.EmbedCalls > 0 {
				violations = append(violations, ThresholdViolation{
					Split:    sp.Split,
					Strategy: st.Strategy,
					Rule:     "fts_zero_embed_calls",
					Message:  fmt.Sprintf("fts realizó %d llamadas a Embedder (se esperaban 0)", st.Efficiency.EmbedCalls),
				})
			}
			if st.Strategy == StrategyFullContext {
				fullCtx = st
			}
			if st.Strategy == StrategyRRF {
				rrf = st
			}
		}

		if rrf == nil {
			continue
		}
		if sp.Split == SplitDev && rrf.Retrieval.Applicable && rrf.Retrieval.RecallAtK < cfg.MinRRFRecallAtKDev {
			violations = append(violations, ThresholdViolation{
				Split:    sp.Split,
				Strategy: StrategyRRF,
				Rule:     "rrf_recall_dev",
				Message:  fmt.Sprintf("Recall@%d de rrf en dev (%.3f) inferior al mínimo (%.3f)", report.TopK, rrf.Retrieval.RecallAtK, cfg.MinRRFRecallAtKDev),
			})
		}
		if sp.Split == SplitHeldOut && rrf.Retrieval.Applicable && rrf.Retrieval.RecallAtK < cfg.MinRRFRecallAtKHeldOut {
			violations = append(violations, ThresholdViolation{
				Split:    sp.Split,
				Strategy: StrategyRRF,
				Rule:     "rrf_recall_held_out",
				Message:  fmt.Sprintf("Recall@%d de rrf en held_out (%.3f) inferior al mínimo (%.3f)", report.TopK, rrf.Retrieval.RecallAtK, cfg.MinRRFRecallAtKHeldOut),
			})
		}
		if rrf.Detection.FPR > cfg.MaxRRFFPR {
			violations = append(violations, ThresholdViolation{
				Split:    sp.Split,
				Strategy: StrategyRRF,
				Rule:     "rrf_max_fpr",
				Message:  fmt.Sprintf("FPR de rrf en %s (%.3f) superior al máximo permitido (%.3f)", sp.Split, rrf.Detection.FPR, cfg.MaxRRFFPR),
			})
		}
		if sp.Split == SplitStress && fullCtx != nil && rrf.Comparison != nil && rrf.Comparison.LLMInputReductionPct < cfg.MinStressTokenSavingsPct {
			violations = append(violations, ThresholdViolation{
				Split:    sp.Split,
				Strategy: StrategyRRF,
				Rule:     "stress_token_savings",
				Message:  fmt.Sprintf("ahorro de LLMInputTokens de rrf frente a full_context en stress (%.1f%%) inferior al mínimo (%.1f%%)", rrf.Comparison.LLMInputReductionPct, cfg.MinStressTokenSavingsPct),
			})
		}
	}

	return violations
}

// WriteJSONReport serializa report en JSON determinístico e indentado (schema_version: 1).
func WriteJSONReport(w io.Writer, report *EvalReport) error {
	if report == nil {
		return fmt.Errorf("eval: reporte nulo")
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

// FormatMarkdownReport genera un reporte Markdown legible en español con tablas separadas
// para Recuperación, Detección End-to-End y Eficiencia por cada split.
func FormatMarkdownReport(report *EvalReport) string {
	if report == nil {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("# Reporte de Evaluación Comparativa RAG (`lexdag`)\n\n")
	fmt.Fprintf(&sb, "- **Proveedor:** `%s`\n", report.Provider)
	fmt.Fprintf(&sb, "- **Modelo embeddings:** `%s`\n", report.EmbedModel)
	fmt.Fprintf(&sb, "- **Modelo detector:** `%s`\n", report.GenModel)
	fmt.Fprintf(&sb, "- **Conteo de tokens:** `%s`\n", report.TokenAccountingMode)
	fmt.Fprintf(&sb, "- **Parámetros:** `top_k=%d`, `rrf_k=%d`, `stress_docs=%d`, `stress_seed=%d`\n", report.TopK, report.RRFK, report.StressDocs, report.StressSeed)
	fmt.Fprintf(&sb, "- **Tarifas de referencia (`%s`):** embed `$%.2f/1M`, LLM in `$%.2f/1M`, LLM out `$%.2f/1M`\n\n",
		report.Pricing.Reference, report.Pricing.EmbedUSDPer1M, report.Pricing.LLMInputUSDPer1M, report.Pricing.LLMOutputUSDPer1M)

	if report.Provider == "fake" {
		sb.WriteString("> **Nota metodológica:** Ejecución realizada con `provider=fake` (offline/CI). Las métricas de calidad LLM reflejan el detector determinístico de plazos numéricos y el conteo de tokens es estimado (`ceil(runes/4)`). El costo real facturado es `$0.000000`; la columna de costo proyectado usa tarifas de referencia Gemini para comparar eficiencia relativa.\n\n")
	} else if report.TokenAccountingMode == "mixed" {
		sb.WriteString("> **Nota metodológica:** Los tokens LLM (`Tokens LLM In/Out`) provienen de `UsageMetadata` exacto del proveedor; los tokens de embeddings (`Tokens Embed`) se estiman determinísticamente (`ceil(runes/4)`) porque el endpoint de embeddings no expone conteo de tokens.\n\n")
	}

	for _, sp := range report.Splits {
		fmt.Fprintf(&sb, "## Split: `%s` (%d documentos, %d casos)\n\n", sp.Split, sp.DocCount, sp.CaseCount)

		// Tabla 1: Recuperación
		sb.WriteString("### Recuperación\n\n")
		fmt.Fprintf(&sb, "| Estrategia | Recall@5 | Recall@%d | MRR | HitRate@%d |\n", report.TopK, report.TopK)
		sb.WriteString("| --- | ---: | ---: | ---: | ---: |\n")
		for _, st := range sp.Strategies {
			if !st.Retrieval.Applicable {
				fmt.Fprintf(&sb, "| `%s` | N/A | N/A | N/A | N/A |\n", st.Strategy)
				continue
			}
			fmt.Fprintf(&sb, "| `%s` | %.3f | %.3f | %.3f | %.3f |\n",
				st.Strategy, st.Retrieval.RecallAt5, st.Retrieval.RecallAtK, st.Retrieval.MRR, st.Retrieval.HitRateAtK)
		}
		sb.WriteString("\n")

		// Tabla 2: Detección End-to-End
		sb.WriteString("### Detección End-to-End\n\n")
		sb.WriteString("| Estrategia | Precision | Recall | F1 | FPR | Alucinaciones descartadas | Críticos D-13 |\n")
		sb.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
		for _, st := range sp.Strategies {
			fmt.Fprintf(&sb, "| `%s` | %.3f | %.3f | %.3f | %.3f | %d | %d |\n",
				st.Strategy, st.Detection.Precision, st.Detection.Recall, st.Detection.F1, st.Detection.FPR,
				st.Detection.DiscardedHallucinations, st.Detection.CriticalViolations)
		}
		sb.WriteString("\n")

		// Tabla 3: Eficiencia
		sb.WriteString("### Eficiencia (tokens, costo y latencia)\n\n")
		sb.WriteString("| Estrategia | Llamadas Embed | Tokens Embed | Tokens LLM (In/Out) | Tokens Totales | Ahorro LLM In / Total vs. Full-Context | Costo USD / Proyectado Gemini | Indexación ms | Latencia p50 / p95 / media ms |\n")
		sb.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
		for _, st := range sp.Strategies {
			savings := "—"
			if st.Comparison != nil {
				savings = fmt.Sprintf("%.1f%% / %.1f%%", st.Comparison.LLMInputReductionPct, st.Comparison.TokenReductionPct)
			}
			fmt.Fprintf(&sb, "| `%s` | %d | %d | %d / %d | %d | %s | $%.6f / $%.6f | %.2f | %.2f / %.2f / %.2f |\n",
				st.Strategy,
				st.Efficiency.EmbedCalls,
				st.Efficiency.EmbedTokens,
				st.Efficiency.LLMInputTokens,
				st.Efficiency.LLMOutputTokens,
				st.Efficiency.TotalTokens,
				savings,
				st.Efficiency.EstimatedCostUSD,
				st.Efficiency.ProjectedGeminiCostUSD,
				st.Efficiency.IndexingLatencyMs,
				st.Efficiency.P50LatencyMs,
				st.Efficiency.P95LatencyMs,
				st.Efficiency.MeanLatencyMs,
			)
		}
		sb.WriteString("\n")
	}

	return sb.String()
}
