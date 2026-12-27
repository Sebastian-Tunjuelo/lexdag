package rag

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

const (
	DefaultMaxChangedClauses = 25
	DefaultPRTopK            = 8
	maxFTSQueryTokens        = 32
)

var (
	ftsWordSplit = regexp.MustCompile(`[^\p{L}\p{N}]+`)

	ftsStopwords = map[string]bool{
		"para": true, "como": true, "este": true, "esta": true, "estos": true,
		"estas": true, "todo": true, "toda": true, "todos": true, "todas": true,
		"entre": true, "sobre": true, "bajo": true, "desde": true, "hasta": true,
		"donde": true, "cuando": true, "cada": true, "otro": true, "otra": true,
		"otros": true, "otras": true, "mismo": true, "misma": true, "seran": true,
		"sera": true, "tener": true, "tiene": true, "debe": true, "deben": true,
		"debera": true, "podra": true, "cualquier": true, "mediante": true,
		"segun": true, "cual": true, "cuales": true, "dicho": true, "dicha": true,
		"parte": true, "partes": true, "contrato": true, "acuerdo": true,
	}
)

// AnalyzerConfig parametriza PRAnalyzer.
type AnalyzerConfig struct {
	MaxChangedClauses int
	TopK              int
	RRFK              int
	BatchSize         int
}

// PRAnalyzer implementa pr.RAGAnalyzer usando SnapshotRetriever bajo el pool lexdag_worker,
// indexación incremental, recuperación RRF y validación estricta de salidas del ContradictionDetector.
type PRAnalyzer struct {
	retriever         *SnapshotRetriever
	detector          ai.ContradictionDetector
	maxChangedClauses int
	topK              int
}

// NewPRAnalyzer construye un PRAnalyzer listo para conectarse a pr.NewPRCheckRAGHandler.
func NewPRAnalyzer(workerPool *pgxpool.Pool, embedder ai.Embedder, detector ai.ContradictionDetector, cfg AnalyzerConfig) (*PRAnalyzer, error) {
	if workerPool == nil {
		return nil, errors.New("rag: workerPool nulo")
	}
	if embedder == nil {
		return nil, errors.New("rag: Embedder nulo")
	}
	if detector == nil {
		return nil, errors.New("rag: ContradictionDetector nulo")
	}
	retriever, err := NewSnapshotRetriever(workerPool, embedder, SearchConfig{
		RRFK:      cfg.RRFK,
		BatchSize: cfg.BatchSize,
	})
	if err != nil {
		return nil, err
	}
	maxChanged := cfg.MaxChangedClauses
	if maxChanged <= 0 {
		maxChanged = DefaultMaxChangedClauses
	}
	topK := cfg.TopK
	if topK <= 0 {
		topK = DefaultPRTopK
	}
	return &PRAnalyzer{
		retriever:         retriever,
		detector:          detector,
		maxChangedClauses: maxChanged,
		topK:              topK,
	}, nil
}

type changedClauseRef struct {
	docKey string
	clause clause.Clause
}

// Analyze ejecuta la detección asistida de contradicciones sobre el árbol post-merge del PR.
func (a *PRAnalyzer) Analyze(ctx context.Context, in pr.RAGAnalysisInput) (res pr.RAGAnalysisResult, retErr error) {
	ctx, span := otel.GetTracerProvider().Tracer(ragInstrumentationName).Start(ctx, "rag.analyze_pr")
	span.SetAttributes(attribute.String("lexdag.org_id", in.OrganizationID.String()))
	defer func() {
		if retErr != nil {
			span.RecordError(retErr)
			span.SetStatus(codes.Error, "rag.analyze_pr falló")
		}
		span.End()
	}()

	targetDocs := in.TargetDocs
	if targetDocs == nil {
		targetDocs = map[string]*clause.Document{}
	}
	mergedDocs := in.MergedTree.Documents
	if mergedDocs == nil {
		mergedDocs = map[string]*clause.Document{}
	}

	diff, err := dag.DiffTrees(targetDocs, mergedDocs, nil, in.MergedTree.Rules)
	if err != nil {
		return pr.RAGAnalysisResult{}, fmt.Errorf("rag: error al calcular diff para análisis PR: %w", err)
	}

	changed := collectChangedClauses(mergedDocs, diff)
	totalChanged := len(changed)
	span.SetAttributes(attribute.Int("lexdag.rag.changed_clauses", totalChanged))
	if totalChanged == 0 {
		return pr.RAGAnalysisResult{
			Status:   pr.CheckStatusPassed,
			Findings: []pr.CheckFinding{},
			Summary:  "análisis RAG: 0 advertencias; 0 de 0 cláusulas cambiadas analizadas; 0 hallazgos descartados",
		}, nil
	}

	if len(changed) > a.maxChangedClauses {
		changed = changed[:a.maxChangedClauses]
	}

	snap, stats, err := a.retriever.PrepareSnapshot(ctx, in.OrganizationID, in.RepoID, mergedDocs, true)
	if err != nil {
		return pr.RAGAnalysisResult{}, err
	}
	if stats.TotalChunks == 0 {
		return pr.RAGAnalysisResult{
			Status:   pr.CheckStatusPassed,
			Findings: []pr.CheckFinding{},
			Summary:  fmt.Sprintf("análisis RAG: 0 advertencias; 0 de %d cláusulas cambiadas analizadas; 0 hallazgos descartados", totalChanged),
		}, nil
	}

	var allRaw []ai.RawContradiction
	for _, ch := range changed {
		srcInput := ai.ClauseInput{
			DocKey:   ch.docKey,
			ClauseID: ch.clause.ID,
			Heading:  ch.clause.NormalizedHeading,
			Body:     ch.clause.NormalizedBody,
		}
		hits, retErr := a.retriever.RetrieveForClause(ctx, snap, srcInput, ModeHybrid, a.topK)
		if retErr != nil {
			return pr.RAGAnalysisResult{}, retErr
		}

		candidates := make([]ai.ClauseInput, 0, len(hits))
		for _, h := range hits {
			cand, ok := snap.clauseInputFor(h.DocKey, h.ClauseID)
			if !ok {
				continue
			}
			candidates = append(candidates, cand)
		}
		if len(candidates) == 0 {
			continue
		}

		detResp, detErr := a.detector.DetectContradictions(ctx, ai.ContradictionRequest{
			Source:     srcInput,
			Candidates: candidates,
		})
		if detErr != nil {
			return pr.RAGAnalysisResult{}, detErr
		}
		allRaw = append(allRaw, detResp.Findings...)
	}

	report := ValidateAndNormalizeFindings(mergedDocs, allRaw)
	summary := fmt.Sprintf(
		"análisis RAG: %d advertencias; %d de %d cláusulas cambiadas analizadas; %d hallazgos descartados",
		len(report.Validated),
		len(changed),
		totalChanged,
		report.DiscardedHallucinated,
	)

	// D-13: todo hallazgo RAG es "warning"; el check concluye "passed" para revisión HITL.
	return pr.RAGAnalysisResult{
		Status:   pr.CheckStatusPassed,
		Findings: report.Validated,
		Summary:  summary,
	}, nil
}

func collectChangedClauses(mergedDocs map[string]*clause.Document, diff dag.RepoDiff) []changedClauseRef {
	var out []changedClauseRef
	for _, docKey := range diff.AddedDocs {
		doc := mergedDocs[docKey]
		if doc == nil {
			continue
		}
		for _, c := range doc.Clauses {
			out = append(out, changedClauseRef{docKey: docKey, clause: c})
		}
	}
	for docKey, docDiff := range diff.ModifiedDocs {
		doc := mergedDocs[docKey]
		if doc == nil {
			continue
		}
		for clauseID, ch := range docDiff.Clauses {
			if !ch.Added && !ch.Modified {
				continue
			}
			idx, ok := doc.ByID[clauseID]
			if !ok || idx < 0 || idx >= len(doc.Clauses) {
				continue
			}
			out = append(out, changedClauseRef{docKey: docKey, clause: doc.Clauses[idx]})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].docKey != out[j].docKey {
			return out[i].docKey < out[j].docKey
		}
		return out[i].clause.ID < out[j].clause.ID
	})
	return out
}

func buildFTSOrQuery(text string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	cleaned, _, err := transform.String(t, text)
	if err != nil {
		cleaned = text
	}
	cleaned = strings.ToLower(cleaned)
	parts := ftsWordSplit.Split(cleaned, -1)
	seen := make(map[string]bool)
	tokens := make([]string, 0, maxFTSQueryTokens)
	for _, p := range parts {
		if len([]rune(p)) < 4 || ftsStopwords[p] || seen[p] {
			continue
		}
		seen[p] = true
		tokens = append(tokens, p)
		if len(tokens) >= maxFTSQueryTokens {
			break
		}
	}
	if len(tokens) == 0 {
		return ""
	}
	return strings.Join(tokens, " or ")
}
