package eval

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RunConfig parametriza una ejecución comparativa de la suite RAG.
type RunConfig struct {
	Splits              []string
	Strategies          []string
	TopK                int
	RRFK                int
	StressDocs          int
	StressSeed          int64
	MaxFullContextRunes int
	Provider            string
	Pricing             PricingTable
}

// Runner orquesta la evaluación comparativa entre full_context, fts, vector y rrf.
type Runner struct {
	pool     *pgxpool.Pool
	embedder ai.Embedder
	detector ai.ContradictionDetector
}

// NewRunner construye un Runner. pool puede ser nil únicamente si la corrida solo ejecuta full_context.
func NewRunner(pool *pgxpool.Pool, embedder ai.Embedder, detector ai.ContradictionDetector) (*Runner, error) {
	if embedder == nil {
		return nil, errors.New("eval: Embedder nulo")
	}
	if detector == nil {
		return nil, errors.New("eval: ContradictionDetector nulo")
	}
	return &Runner{
		pool:     pool,
		embedder: &retryingEmbedder{base: embedder},
		detector: detector,
	}, nil
}

// DefaultSplits devuelve el orden canónico de splits evaluativos.
func DefaultSplits() []string {
	return []string{SplitDev, SplitHeldOut, SplitStress}
}

// DefaultStrategies devuelve el orden canónico de estrategias comparadas.
func DefaultStrategies() []string {
	return []string{StrategyFullContext, StrategyFTS, StrategyVector, StrategyRRF}
}

func normalizeRunConfig(cfg RunConfig) (RunConfig, error) {
	if len(cfg.Splits) == 0 {
		cfg.Splits = DefaultSplits()
	}
	hasStress := false
	seenSplits := make(map[string]bool, len(cfg.Splits))
	cleanSplits := make([]string, 0, len(cfg.Splits))
	for _, s := range cfg.Splits {
		v := strings.ToLower(strings.TrimSpace(s))
		switch v {
		case SplitDev, SplitHeldOut, SplitStress:
			if v == SplitStress {
				hasStress = true
			}
			if !seenSplits[v] {
				seenSplits[v] = true
				cleanSplits = append(cleanSplits, v)
			}
		default:
			return cfg, fmt.Errorf("eval: split inválido %q", s)
		}
	}
	cfg.Splits = cleanSplits

	if len(cfg.Strategies) == 0 {
		cfg.Strategies = DefaultStrategies()
	}
	seenStrat := make(map[string]bool, len(cfg.Strategies))
	cleanStrat := make([]string, 0, len(cfg.Strategies))
	for _, s := range cfg.Strategies {
		v := strings.ToLower(strings.TrimSpace(s))
		switch v {
		case StrategyFullContext, StrategyFTS, StrategyVector, StrategyRRF:
			if !seenStrat[v] {
				seenStrat[v] = true
				cleanStrat = append(cleanStrat, v)
			}
		default:
			return cfg, fmt.Errorf("eval: estrategia inválida %q", s)
		}
	}
	cfg.Strategies = cleanStrat

	if cfg.TopK == 0 {
		cfg.TopK = DefaultTopK
	}
	if cfg.TopK < 1 || cfg.TopK > rag.MaxSearchLimit {
		return cfg, fmt.Errorf("eval: top_k (%d) debe estar entre 1 y %d", cfg.TopK, rag.MaxSearchLimit)
	}
	if cfg.RRFK <= 0 {
		cfg.RRFK = rag.DefaultRRFK
	}
	if cfg.StressDocs == 0 {
		cfg.StressDocs = DefaultStressDocs
	}
	if hasStress && (cfg.StressDocs < MinStressDocs || cfg.StressDocs > MaxStressDocs) {
		return cfg, fmt.Errorf("eval: stress_docs (%d) debe estar entre %d y %d", cfg.StressDocs, MinStressDocs, MaxStressDocs)
	}
	if cfg.StressSeed == 0 {
		cfg.StressSeed = DefaultStressSeed
	}
	if cfg.MaxFullContextRunes <= 0 {
		cfg.MaxFullContextRunes = DefaultMaxFullContextRunes
	}
	if strings.TrimSpace(cfg.Provider) == "" {
		cfg.Provider = ai.ProviderFake
	}
	if cfg.Pricing.Reference == "" {
		cfg.Pricing = DefaultGeminiPricing()
	}
	return cfg, nil
}

// Run ejecuta todos los splits y estrategias solicitados y devuelve un EvalReport reproducible sin PII.
func (r *Runner) Run(ctx context.Context, ds *Dataset, cfg RunConfig) (*EvalReport, error) {
	if ds == nil {
		return nil, errors.New("eval: dataset nulo")
	}
	cfg, err := normalizeRunConfig(cfg)
	if err != nil {
		return nil, err
	}

	needsDB := false
	for _, st := range cfg.Strategies {
		if st != StrategyFullContext {
			needsDB = true
			break
		}
	}

	var (
		orgID  uuid.UUID
		userID uuid.UUID
	)
	if needsDB {
		if r.pool == nil {
			return nil, errors.New("eval: pool PostgreSQL requerido para estrategias fts/vector/rrf")
		}
		orgID, userID, err = createEphemeralEvalOrg(ctx, r.pool)
		if err != nil {
			return nil, err
		}
	}

	tokenMode := "estimated"
	if cfg.Provider == ai.ProviderGemini {
		// Gemini devuelve UsageMetadata exacto para LLM, pero EmbedContent no devuelve conteo de tokens;
		// IndexEmbedTokens y QueryEmbedTokens siguen estimándose con ceil(runes/4).
		tokenMode = "mixed"
	}

	report := &EvalReport{
		SchemaVersion:       SchemaVersion,
		GeneratedAt:         time.Now().UTC(),
		Provider:            cfg.Provider,
		EmbedModel:          r.embedder.Model(),
		GenModel:            r.detector.Model(),
		TokenAccountingMode: tokenMode,
		TopK:                cfg.TopK,
		RRFK:                cfg.RRFK,
		StressDocs:          cfg.StressDocs,
		StressSeed:          cfg.StressSeed,
		Pricing:             cfg.Pricing,
		Splits:              make([]SplitReport, 0, len(cfg.Splits)),
	}

	for _, splitName := range cfg.Splits {
		var splitDocs map[string]*clause.Document
		if splitName == SplitStress {
			splitDocs, err = BuildStressCorpus(ds.CorpusDocs, cfg.StressDocs, cfg.StressSeed)
			if err != nil {
				return nil, err
			}
		} else {
			splitDocs = ds.CorpusDocs
		}
		cases := ds.CasesForSplit(splitName)

		splitRep := SplitReport{
			Split:      splitName,
			DocCount:   len(splitDocs),
			CaseCount:  len(cases),
			Strategies: make([]StrategyReport, 0, len(cfg.Strategies)),
		}

		var baseline *StrategyReport
		for _, strategy := range cfg.Strategies {
			var stratRep StrategyReport
			if strategy == StrategyFullContext {
				stratRep, err = r.runFullContext(ctx, splitDocs, cases, cfg)
			} else {
				stratRep, err = r.runDBStrategy(ctx, orgID, userID, splitName, strategy, splitDocs, cases, cfg)
			}
			if err != nil {
				return nil, fmt.Errorf("eval: fallo en split=%s strategy=%s: %w", splitName, strategy, err)
			}
			if strategy == StrategyFullContext {
				bCopy := stratRep
				baseline = &bCopy
			}
			splitRep.Strategies = append(splitRep.Strategies, stratRep)
		}

		if baseline != nil {
			for i := range splitRep.Strategies {
				if splitRep.Strategies[i].Strategy == StrategyFullContext {
					continue
				}
				cmp := CompareAgainstBaseline(*baseline, splitRep.Strategies[i])
				splitRep.Strategies[i].Comparison = &cmp
			}
		}

		report.Splits = append(report.Splits, splitRep)
	}

	return report, nil
}

func (r *Runner) runFullContext(ctx context.Context, baseDocs map[string]*clause.Document, cases []EvalCase, cfg RunConfig) (StrategyReport, error) {
	results := make([]CaseResult, 0, len(cases))

	for _, ec := range cases {
		if err := ctx.Err(); err != nil {
			return StrategyReport{}, err
		}
		caseDocs := cloneDocsWithSource(baseDocs, ec.Source)
		candidates := orderedOtherClauses(caseDocs, ec.Source)
		batches := batchClausesByRunes(candidates, cfg.MaxFullContextRunes)
		if len(batches) == 0 {
			batches = [][]ai.ClauseInput{nil}
		}

		var (
			allRaw    []ai.RawContradiction
			llmCalls  int64
			inTokens  int64
			outTokens int64
			detDur    time.Duration
		)
		for _, batch := range batches {
			if len(batch) == 0 {
				continue
			}
			detStart := time.Now()
			resp, err := r.detectWithTransientRetry(ctx, ai.ContradictionRequest{
				Source:     ec.Source,
				Candidates: batch,
			})
			elapsed := time.Since(detStart)
			if err != nil {
				return StrategyReport{}, err
			}
			if resp.Usage.Latency > 0 {
				detDur += resp.Usage.Latency
			} else {
				detDur += elapsed
			}
			llmCalls++
			inTokens += int64(resp.Usage.InputTokens)
			outTokens += int64(resp.Usage.OutputTokens)
			allRaw = append(allRaw, resp.Findings...)
		}

		valReport := rag.ValidateAndNormalizeFindings(caseDocs, allRaw)
		preds, unrelatedFP, critCount := extractCounterpartyPredictions(ec.Source, valReport)
		results = append(results, CaseResult{
			CaseID:                  ec.ID,
			Category:                ec.Category,
			PredictedContradictions: preds,
			UnrelatedFP:             unrelatedFP,
			DiscardedHallucinations: valReport.DiscardedHallucinated,
			CriticalViolations:      critCount,
			LLMCalls:                llmCalls,
			LLMInputTokens:          inTokens,
			LLMOutputTokens:         outTokens,
			DetectionLatencyMs:      durationMs(detDur),
			TotalLatencyMs:          durationMs(detDur),
		})
	}

	return ComputeStrategyMetrics(
		StrategyFullContext,
		cases,
		results,
		cfg.TopK,
		0,
		0,
		0,
		cfg.Provider,
		cfg.Pricing,
	), nil
}

func (r *Runner) runDBStrategy(
	ctx context.Context,
	orgID, userID uuid.UUID,
	splitName, strategy string,
	baseDocs map[string]*clause.Document,
	cases []EvalCase,
	cfg RunConfig,
) (StrategyReport, error) {
	// Cada par (split, strategy) obtiene un repo_id aislado para eliminar sesgo de caché.
	repoID, err := createEphemeralEvalRepo(ctx, r.pool, orgID, userID, splitName, strategy)
	if err != nil {
		return StrategyReport{}, err
	}

	counter := NewCountingEmbedder(r.embedder)
	retriever, err := rag.NewSnapshotRetriever(r.pool, counter, rag.SearchConfig{
		RRFK: cfg.RRFK,
	})
	if err != nil {
		return StrategyReport{}, err
	}

	indexVectors := strategy != StrategyFTS
	snap, idxStats, err := retriever.PrepareSnapshot(ctx, orgID, repoID, baseDocs, indexVectors)
	if err != nil {
		return StrategyReport{}, err
	}
	indexEmbedStats := counter.Stats()

	mode := strategyToRAGMode(strategy)
	results := make([]CaseResult, 0, len(cases))

	for _, ec := range cases {
		if err := ctx.Err(); err != nil {
			return StrategyReport{}, err
		}
		caseDocs := cloneDocsWithSource(baseDocs, ec.Source)
		beforeEmb := counter.Stats()

		retStart := time.Now()
		hits, err := retriever.RetrieveForClause(ctx, snap, ec.Source, mode, cfg.TopK)
		retDur := time.Since(retStart)
		if err != nil {
			return StrategyReport{}, err
		}

		afterEmb := counter.Stats()
		qEmbCalls := afterEmb.Calls - beforeEmb.Calls
		qEmbTokens := afterEmb.EstimatedTokens - beforeEmb.EstimatedTokens

		retrievedRefs := make([]ClauseRef, 0, len(hits))
		candidates := make([]ai.ClauseInput, 0, len(hits))
		for _, h := range hits {
			retrievedRefs = append(retrievedRefs, ClauseRef{
				DocKey:   h.DocKey,
				ClauseID: h.ClauseID,
			})
			if cInput, ok := lookupClauseInput(baseDocs, h.DocKey, h.ClauseID); ok {
				candidates = append(candidates, cInput)
			}
		}

		var (
			rawFindings []ai.RawContradiction
			llmCalls    int64
			inTokens    int64
			outTokens   int64
			detDur      time.Duration
		)
		if len(candidates) > 0 {
			detStart := time.Now()
			resp, detErr := r.detectWithTransientRetry(ctx, ai.ContradictionRequest{
				Source:     ec.Source,
				Candidates: candidates,
			})
			elapsed := time.Since(detStart)
			if detErr != nil {
				return StrategyReport{}, detErr
			}
			if resp.Usage.Latency > 0 {
				detDur = resp.Usage.Latency
			} else {
				detDur = elapsed
			}
			llmCalls = 1
			inTokens = int64(resp.Usage.InputTokens)
			outTokens = int64(resp.Usage.OutputTokens)
			rawFindings = resp.Findings
		}

		valReport := rag.ValidateAndNormalizeFindings(caseDocs, rawFindings)
		preds, unrelatedFP, critCount := extractCounterpartyPredictions(ec.Source, valReport)
		results = append(results, CaseResult{
			CaseID:                  ec.ID,
			Category:                ec.Category,
			Retrieved:               retrievedRefs,
			PredictedContradictions: preds,
			UnrelatedFP:             unrelatedFP,
			DiscardedHallucinations: valReport.DiscardedHallucinated,
			CriticalViolations:      critCount,
			QueryEmbedCalls:         qEmbCalls,
			QueryEmbedTokens:        qEmbTokens,
			LLMCalls:                llmCalls,
			LLMInputTokens:          inTokens,
			LLMOutputTokens:         outTokens,
			RetrievalLatencyMs:      durationMs(retDur),
			DetectionLatencyMs:      durationMs(detDur),
			TotalLatencyMs:          durationMs(retDur + detDur),
		})
	}

	return ComputeStrategyMetrics(
		strategy,
		cases,
		results,
		cfg.TopK,
		indexEmbedStats.Calls,
		indexEmbedStats.EstimatedTokens,
		idxStats.Latency,
		cfg.Provider,
		cfg.Pricing,
	), nil
}

func strategyToRAGMode(strategy string) string {
	switch strategy {
	case StrategyFTS:
		return rag.ModeFTS
	case StrategyVector:
		return rag.ModeVector
	default:
		return rag.ModeHybrid
	}
}

func createEphemeralEvalOrg(ctx context.Context, pool *pgxpool.Pool) (orgID, userID uuid.UUID, err error) {
	store := postgres.NewPreTenantStore(pool)
	suffix := uuid.NewString()[:8]
	org, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
		ID:   uuid.New(),
		Slug: "eval-rag-" + suffix,
		Name: "Eval RAG Ephemeral " + suffix,
	})
	if err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("eval: no se pudo crear organización efímera: %w", err)
	}
	email := "eval-" + suffix + "@ejemplo.test"
	user, err := store.CreateUser(ctx, db.CreateUserParams{
		ID:          uuid.New(),
		Email:       &email,
		DisplayName: "Eval RAG Runner",
		IsActive:    true,
	})
	if err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("eval: no se pudo crear usuario efímero: %w", err)
	}
	return org.ID, user.ID, nil
}

func createEphemeralEvalRepo(ctx context.Context, pool *pgxpool.Pool, orgID, userID uuid.UUID, splitName, strategy string) (uuid.UUID, error) {
	repoID := uuid.New()
	now := time.Now().UTC().Truncate(time.Microsecond)
	slug := fmt.Sprintf("eval-%s-%s-%s", strings.ReplaceAll(splitName, "_", "-"), strings.ReplaceAll(strategy, "_", "-"), uuid.NewString()[:8])
	err := postgres.WithTenantTx(ctx, pool, orgID, func(txCtx context.Context, q *db.Queries) error {
		_, qErr := q.CreateRepository(txCtx, db.CreateRepositoryParams{
			ID:             repoID,
			OrganizationID: orgID,
			Slug:           slug,
			Name:           "Eval " + splitName + " " + strategy,
			CreatedBy:      userID,
			CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		})
		return qErr
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("eval: no se pudo crear repositorio aislado (%s/%s): %w", splitName, strategy, err)
	}
	return repoID, nil
}

// cloneDocsWithSource devuelve una copia superficial del mapa incorporando o reemplazando la cláusula source
// sin mutar el *clause.Document compartido original.
func cloneDocsWithSource(baseDocs map[string]*clause.Document, source ai.ClauseInput) map[string]*clause.Document {
	cloned := make(map[string]*clause.Document, len(baseDocs)+1)
	for k, doc := range baseDocs {
		cloned[k] = doc
	}
	srcClause := clause.Clause{
		ID:                source.ClauseID,
		NormalizedHeading: strings.TrimSpace(source.Heading),
		NormalizedBody:    strings.TrimSpace(source.Body),
	}

	existing, ok := cloned[source.DocKey]
	if !ok || existing == nil {
		cloned[source.DocKey] = &clause.Document{
			Meta:    clause.Frontmatter{DocKey: source.DocKey},
			Clauses: []clause.Clause{srcClause},
			ByID:    map[string]int{srcClause.ID: 0},
		}
		return cloned
	}

	docCopy := *existing
	docCopy.Clauses = make([]clause.Clause, len(existing.Clauses))
	copy(docCopy.Clauses, existing.Clauses)
	docCopy.ByID = make(map[string]int, len(existing.ByID)+1)
	for id, idx := range existing.ByID {
		docCopy.ByID[id] = idx
	}
	if idx, exists := docCopy.ByID[srcClause.ID]; exists && idx >= 0 && idx < len(docCopy.Clauses) {
		docCopy.Clauses[idx] = srcClause
	} else {
		docCopy.ByID[srcClause.ID] = len(docCopy.Clauses)
		docCopy.Clauses = append(docCopy.Clauses, srcClause)
	}
	cloned[source.DocKey] = &docCopy
	return cloned
}

func orderedOtherClauses(docs map[string]*clause.Document, source ai.ClauseInput) []ai.ClauseInput {
	keys := make([]string, 0, len(docs))
	for k := range docs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]ai.ClauseInput, 0)
	for _, docKey := range keys {
		doc := docs[docKey]
		if doc == nil {
			continue
		}
		clausesCopy := make([]clause.Clause, len(doc.Clauses))
		copy(clausesCopy, doc.Clauses)
		sort.Slice(clausesCopy, func(i, j int) bool {
			return clausesCopy[i].ID < clausesCopy[j].ID
		})
		for _, c := range clausesCopy {
			if docKey == source.DocKey && c.ID == source.ClauseID {
				continue
			}
			out = append(out, ai.ClauseInput{
				DocKey:   docKey,
				ClauseID: c.ID,
				Heading:  c.NormalizedHeading,
				Body:     c.NormalizedBody,
			})
		}
	}
	return out
}

func batchClausesByRunes(clauses []ai.ClauseInput, maxRunes int) [][]ai.ClauseInput {
	if len(clauses) == 0 {
		return nil
	}
	if maxRunes <= 0 {
		maxRunes = DefaultMaxFullContextRunes
	}
	var (
		batches [][]ai.ClauseInput
		current []ai.ClauseInput
		curSize int
	)
	for _, c := range clauses {
		sz := utf8.RuneCountInString(c.DocKey) + utf8.RuneCountInString(c.ClauseID) +
			utf8.RuneCountInString(c.Heading) + utf8.RuneCountInString(c.Body) + 64
		if len(current) > 0 && curSize+sz > maxRunes {
			batches = append(batches, current)
			current = nil
			curSize = 0
		}
		current = append(current, c)
		curSize += sz
	}
	if len(current) > 0 {
		batches = append(batches, current)
	}
	return batches
}

func lookupClauseInput(docs map[string]*clause.Document, docKey, clauseID string) (ai.ClauseInput, bool) {
	doc, ok := docs[docKey]
	if !ok || doc == nil {
		return ai.ClauseInput{}, false
	}
	idx, ok := doc.ByID[clauseID]
	if !ok || idx < 0 || idx >= len(doc.Clauses) {
		return ai.ClauseInput{}, false
	}
	c := doc.Clauses[idx]
	return ai.ClauseInput{
		DocKey:   docKey,
		ClauseID: c.ID,
		Heading:  c.NormalizedHeading,
		Body:     c.NormalizedBody,
	}, true
}

func extractCounterpartyPredictions(source ai.ClauseInput, valReport rag.ValidationReport) ([]ClauseRef, int, int) {
	seen := make(map[ClauseRef]bool)
	preds := make([]ClauseRef, 0, len(valReport.Validated))
	unrelatedFP := 0
	criticalViolations := 0

	for _, f := range valReport.Validated {
		if f.Severity != "warning" {
			criticalViolations++
		}
		var cp ClauseRef
		switch {
		case f.DocKey == source.DocKey && f.ClauseID == source.ClauseID:
			cp = ClauseRef{DocKey: f.RelatedDocKey, ClauseID: f.RelatedClauseID}
		case f.RelatedDocKey == source.DocKey && f.RelatedClauseID == source.ClauseID:
			cp = ClauseRef{DocKey: f.DocKey, ClauseID: f.ClauseID}
		default:
			// Hallazgo entre dos terceros que no involucra a source: contabilizar como FP explícito
			// para impedir que coincida accidentalmente con expected_contradictions y cuente como TP.
			unrelatedFP++
			continue
		}
		if !seen[cp] {
			seen[cp] = true
			preds = append(preds, cp)
		}
	}

	sort.Slice(preds, func(i, j int) bool {
		if preds[i].DocKey != preds[j].DocKey {
			return preds[i].DocKey < preds[j].DocKey
		}
		return preds[i].ClauseID < preds[j].ClauseID
	})
	return preds, unrelatedFP, criticalViolations
}

func (r *Runner) detectWithTransientRetry(ctx context.Context, req ai.ContradictionRequest) (ai.DetectionResponse, error) {
	backoffs := []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second}
	for attempt := 0; ; attempt++ {
		resp, err := r.detector.DetectContradictions(ctx, req)
		if err == nil || !errors.Is(err, ai.ErrTransient) || attempt >= len(backoffs) {
			return resp, err
		}
		timer := time.NewTimer(backoffs[attempt])
		select {
		case <-ctx.Done():
			timer.Stop()
			return ai.DetectionResponse{}, ctx.Err()
		case <-timer.C:
		}
	}
}

type retryingEmbedder struct {
	base ai.Embedder
}

func (e *retryingEmbedder) Model() string    { return e.base.Model() }
func (e *retryingEmbedder) Dimensions() int  { return e.base.Dimensions() }
func (e *retryingEmbedder) TaskType() string { return e.base.TaskType() }

func (e *retryingEmbedder) EmbedTexts(ctx context.Context, texts []string) ([][]float32, error) {
	backoffs := []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second}
	for attempt := 0; ; attempt++ {
		vecs, err := e.base.EmbedTexts(ctx, texts)
		if err == nil || !errors.Is(err, ai.ErrTransient) || attempt >= len(backoffs) {
			return vecs, err
		}
		timer := time.NewTimer(backoffs[attempt])
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
