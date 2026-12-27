package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag/eval"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
)

const (
	defaultEvalDatasetDir = "datasets/eval-rag"
)

// RunEvalRAGCommand ejecuta `lexdagd eval-rag` protegido por LEXDAG_ALLOW_EVAL=true (fail-closed).
func RunEvalRAGCommand(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	if getenv == nil {
		return errors.New("lexdagd: función getenv nula")
	}
	if stdout == nil {
		stdout = io.Discard
	}

	fs := flag.NewFlagSet("eval-rag", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	datasetDir := fs.String("dataset-dir", defaultEvalDatasetDir, "Ruta al directorio del dataset evaluativo CC BY 4.0")
	rawSplits := fs.String("splits", "dev,held_out,stress", "Splits separados por coma (dev,held_out,stress)")
	rawStrategies := fs.String("strategies", "full_context,fts,vector,rrf", "Estrategias separadas por coma (full_context,fts,vector,rrf)")
	topK := fs.Int("top-k", eval.DefaultTopK, "Número de candidatas recuperadas (1..20)")
	stressDocs := fs.Int("stress-docs", eval.DefaultStressDocs, "Número de documentos en split stress (20..50)")
	stressSeed := fs.Int64("stress-seed", eval.DefaultStressSeed, "Semilla determinística del corpus de estrés")
	providerFlag := fs.String("provider", "", "Proveedor IA (fake|gemini); por defecto LEXDAG_AI_PROVIDER o fake")
	outJSON := fs.String("out-json", "", "Ruta opcional para guardar el reporte JSON completo")
	outMD := fs.String("out-md", "", "Ruta opcional para guardar el reporte Markdown en español")
	checkThresholds := fs.Bool("check-thresholds", false, "Falla con código 1 si alguna compuerta de no-regresión no se cumple")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("argumentos inválidos en eval-rag: %w", err)
	}
	if fs.NArg() > 0 {
		return errors.New("lexdagd eval-rag no admite argumentos posicionales")
	}

	// Guardia obligatoria fail-closed antes de abrir BD o proveedor IA.
	if !strings.EqualFold(strings.TrimSpace(getenv("LEXDAG_ALLOW_EVAL")), "true") {
		return errors.New("lexdagd eval-rag deshabilitado: defina LEXDAG_ALLOW_EVAL=true únicamente en entornos locales/CI")
	}

	splits, err := parseCSVList(*rawSplits, "splits", map[string]bool{
		eval.SplitDev:     true,
		eval.SplitHeldOut: true,
		eval.SplitStress:  true,
	})
	if err != nil {
		return err
	}
	strategies, err := parseCSVList(*rawStrategies, "strategies", map[string]bool{
		eval.StrategyFullContext: true,
		eval.StrategyFTS:         true,
		eval.StrategyVector:      true,
		eval.StrategyRRF:         true,
	})
	if err != nil {
		return err
	}

	if *topK < 1 || *topK > rag.MaxSearchLimit {
		return fmt.Errorf("lexdagd: --top-k (%d) debe estar entre 1 y %d", *topK, rag.MaxSearchLimit)
	}
	if *stressDocs < eval.MinStressDocs || *stressDocs > eval.MaxStressDocs {
		return fmt.Errorf("lexdagd: --stress-docs (%d) debe estar entre %d y %d", *stressDocs, eval.MinStressDocs, eval.MaxStressDocs)
	}

	provider := strings.ToLower(strings.TrimSpace(*providerFlag))
	if provider == "" {
		provider = strings.ToLower(strings.TrimSpace(getenv("LEXDAG_AI_PROVIDER")))
	}
	if provider == "" {
		provider = ai.ProviderFake
	}
	if provider != ai.ProviderFake && provider != ai.ProviderGemini {
		return fmt.Errorf("lexdagd: proveedor IA inválido %q (use %q o %q)", provider, ai.ProviderFake, ai.ProviderGemini)
	}

	geminiAPIKey := strings.TrimSpace(getenv("LEXDAG_GEMINI_API_KEY"))
	if provider == ai.ProviderGemini && geminiAPIKey == "" {
		return errors.New("lexdagd: LEXDAG_GEMINI_API_KEY es obligatoria cuando --provider=gemini")
	}

	appDSN := strings.TrimSpace(getenv("LEXDAG_APP_DSN"))
	if appDSN == "" {
		return errors.New("lexdagd: LEXDAG_APP_DSN es obligatoria")
	}
	simpleProtocol, err := parseBoolDefault(getenv("LEXDAG_DB_SIMPLE_PROTOCOL"), false, "LEXDAG_DB_SIMPLE_PROTOCOL")
	if err != nil {
		return err
	}

	aiTimeout := ai.DefaultRequestTimeout
	if rawTimeout := strings.TrimSpace(getenv("LEXDAG_AI_TIMEOUT")); rawTimeout != "" {
		d, parseErr := time.ParseDuration(rawTimeout)
		if parseErr != nil || d < minAITimeout || d > maxAITimeout {
			return fmt.Errorf("lexdagd: LEXDAG_AI_TIMEOUT (%q) debe ser una duración entre %s y %s", rawTimeout, minAITimeout, maxAITimeout)
		}
		aiTimeout = d
	}

	ds, err := eval.LoadDataset(*datasetDir)
	if err != nil {
		return err
	}

	pool, err := postgres.NewPool(ctx, postgres.PoolConfig{
		DSN:            appDSN,
		SimpleProtocol: simpleProtocol,
	})
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := postgres.VerifyRoleSafety(ctx, pool); err != nil {
		return err
	}

	var (
		embedder ai.Embedder
		detector ai.ContradictionDetector
	)
	if provider == ai.ProviderGemini {
		embedModel := strings.TrimSpace(getenv("LEXDAG_GEMINI_EMBED_MODEL"))
		genModel := strings.TrimSpace(getenv("LEXDAG_GEMINI_GEN_MODEL"))
		gc, gcErr := ai.NewGeminiClient(ctx, ai.GeminiConfig{
			APIKey:     geminiAPIKey,
			EmbedModel: embedModel,
			GenModel:   genModel,
			Timeout:    aiTimeout,
		})
		if gcErr != nil {
			return gcErr
		}
		embedder = gc
		detector = ai.NewGeminiDetectorAdapter(gc)
	} else {
		embedder = ai.NewFakeEmbedder()
		detector = ai.NewFakeContradictionDetector()
	}

	runner, err := eval.NewRunner(pool, embedder, detector)
	if err != nil {
		return err
	}
	report, err := runner.Run(ctx, ds, eval.RunConfig{
		Splits:     splits,
		Strategies: strategies,
		TopK:       *topK,
		RRFK:       rag.DefaultRRFK,
		StressDocs: *stressDocs,
		StressSeed: *stressSeed,
		Provider:   provider,
		Pricing:    eval.DefaultGeminiPricing(),
	})
	if err != nil {
		return err
	}

	if path := strings.TrimSpace(*outJSON); path != "" {
		f, fErr := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) // #nosec G304 -- ruta indicada explícitamente por CLI
		if fErr != nil {
			return fmt.Errorf("lexdagd: no se pudo escribir --out-json %q: %w", path, fErr)
		}
		writeErr := eval.WriteJSONReport(f, report)
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
	}

	md := eval.FormatMarkdownReport(report)
	if path := strings.TrimSpace(*outMD); path != "" {
		if err := os.WriteFile(path, []byte(md), 0o600); err != nil { // #nosec G304 -- ruta indicada explícitamente por CLI
			return fmt.Errorf("lexdagd: no se pudo escribir --out-md %q: %w", path, err)
		}
	}
	_, _ = io.WriteString(stdout, md)

	if *checkThresholds {
		violations := eval.EvaluateThresholds(report, eval.DefaultThresholds())
		if len(violations) > 0 {
			_, _ = fmt.Fprintf(stdout, "## Compuertas de no-regresión: FAIL (%d violaciones)\n\n", len(violations))
			for _, v := range violations {
				_, _ = fmt.Fprintf(stdout, "- [%s/%s] `%s`: %s\n", v.Split, v.Strategy, v.Rule, v.Message)
			}
			return fmt.Errorf("lexdagd eval-rag: fallaron %d compuertas de no-regresión", len(violations))
		}
		_, _ = io.WriteString(stdout, "## Compuertas de no-regresión: PASS\n")
	}

	return nil
}

func parseCSVList(raw, flagName string, allowed map[string]bool) ([]string, error) {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, p := range parts {
		v := strings.ToLower(strings.TrimSpace(p))
		if v == "" {
			continue
		}
		if !allowed[v] {
			return nil, fmt.Errorf("lexdagd: valor inválido %q en --%s", v, flagName)
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("lexdagd: --%s debe incluir al menos un valor válido", flagName)
	}
	return out, nil
}
