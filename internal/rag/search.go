package rag

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
)

const (
	ragInstrumentationName = "github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	ModeHybrid             = "hybrid"
	ModeFTS    = "fts"
	ModeVector = "vector"

	DefaultRRFK        = 60
	DefaultSearchLimit = 10
	MaxSearchLimit     = 20
	MaxQueryRunes      = 500
	defaultBranchName  = "main"
	snippetMaxRunes    = 280
)

// RankedChunk representa un candidato puntuado por una modalidad individual antes de fusión RRF.
type RankedChunk struct {
	DocKey     string
	ClauseID   string
	ClauseHash string
	Heading    string
	ChunkIndex int32
	ChunkText  string
	Score      float64
}

// SearchHit describe una cláusula coincidente devuelta al cliente o al analizador de PR.
type SearchHit struct {
	DocKey     string  `json:"doc_key"`
	ClauseID   string  `json:"clause_id"`
	ClauseHash string  `json:"clause_hash"`
	Heading    string  `json:"heading"`
	Snippet    string  `json:"snippet"`
	Score      float64 `json:"score"`
	FTSRank    *int    `json:"fts_rank,omitempty"`
	VectorRank *int    `json:"vector_rank,omitempty"`
}

// SearchInput parametriza una consulta sobre el HEAD de una rama.
type SearchInput struct {
	Branch string
	Query  string
	Mode   string
	Limit  int
}

// SearchOutput encapsula los resultados determinísticos de búsqueda sobre una rama.
type SearchOutput struct {
	RepoID     uuid.UUID   `json:"repo_id"`
	Branch     string      `json:"branch"`
	CommitHash string      `json:"commit_hash"`
	Mode       string      `json:"mode"`
	Model      string      `json:"model,omitempty"`
	IndexedNew int         `json:"indexed_new"`
	Total      int         `json:"total"`
	Results    []SearchHit `json:"results"`
}

// SearchConfig parametriza SearchService.
type SearchConfig struct {
	RRFK      int
	BatchSize int
}

// SearchService ejecuta búsquedas híbridas (FTS + pgvector exacto + RRF) usando el pool lexdag_app.
type SearchService struct {
	pool     *pgxpool.Pool
	embedder ai.Embedder
	indexer  *Indexer
	rrfK     int

	metricsMu      sync.RWMutex
	cachedMP       metric.MeterProvider
	searchDuration metric.Float64Histogram
}

func (s *SearchService) searchDurationHistogram() metric.Float64Histogram {
	mp := otel.GetMeterProvider()
	s.metricsMu.RLock()
	if s.cachedMP == mp {
		h := s.searchDuration
		s.metricsMu.RUnlock()
		return h
	}
	s.metricsMu.RUnlock()

	s.metricsMu.Lock()
	defer s.metricsMu.Unlock()
	if s.cachedMP == mp {
		return s.searchDuration
	}
	h, err := mp.Meter(ragInstrumentationName).Float64Histogram("lexdag_rag_search_duration_seconds")
	if err != nil {
		h = nil
	}
	s.cachedMP = mp
	s.searchDuration = h
	return h
}

// NewSearchService construye SearchService validando pool y embedder.
func NewSearchService(pool *pgxpool.Pool, embedder ai.Embedder, cfg SearchConfig) (*SearchService, error) {
	if pool == nil {
		return nil, errors.New("rag: pool PostgreSQL nulo")
	}
	if embedder == nil {
		return nil, errors.New("rag: Embedder nulo")
	}
	indexer, err := NewIndexer(embedder, cfg.BatchSize)
	if err != nil {
		return nil, err
	}
	rrfK := cfg.RRFK
	if rrfK <= 0 {
		rrfK = DefaultRRFK
	}
	return &SearchService{
		pool:     pool,
		embedder: embedder,
		indexer:  indexer,
		rrfK:     rrfK,
	}, nil
}

// FuseRRF combina listas de candidatos FTS y vectoriales mediante Reciprocal Rank Fusion (1/(k+rank)),
// deduplicando por (doc_key, clause_id) con desempate determinístico (score DESC, doc_key ASC, clause_id ASC).
func FuseRRF(ftsHits, vecHits []RankedChunk, k, limit int) []SearchHit {
	if k <= 0 {
		k = DefaultRRFK
	}
	type agg struct {
		hit     SearchHit
		bestIdx int
		hasFTS  bool
		ftsRank int
		vecRank int
	}
	merged := make(map[string]*agg)

	dedup := func(items []RankedChunk) []RankedChunk {
		seen := make(map[string]bool, len(items))
		out := make([]RankedChunk, 0, len(items))
		for _, it := range items {
			key := clauseCompositeKey(it.DocKey, it.ClauseID)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, it)
		}
		return out
	}

	for i, it := range dedup(ftsHits) {
		rank := i + 1
		key := clauseCompositeKey(it.DocKey, it.ClauseID)
		rCopy := rank
		merged[key] = &agg{
			hit: SearchHit{
				DocKey:     it.DocKey,
				ClauseID:   it.ClauseID,
				ClauseHash: it.ClauseHash,
				Heading:    it.Heading,
				Snippet:    extractSnippet(it.Heading, it.ChunkText),
				Score:      1.0 / float64(k+rank),
				FTSRank:    &rCopy,
			},
			bestIdx: rank,
			hasFTS:  true,
			ftsRank: rank,
		}
	}

	for i, it := range dedup(vecHits) {
		rank := i + 1
		key := clauseCompositeKey(it.DocKey, it.ClauseID)
		rCopy := rank
		if existing, ok := merged[key]; ok {
			existing.hit.Score += 1.0 / float64(k+rank)
			existing.hit.VectorRank = &rCopy
			existing.vecRank = rank
			// Mejor rango individual gana el snippet; en empate, FTS tiene prioridad.
			if rank < existing.bestIdx {
				existing.bestIdx = rank
				existing.hit.Snippet = extractSnippet(it.Heading, it.ChunkText)
			}
			continue
		}
		merged[key] = &agg{
			hit: SearchHit{
				DocKey:     it.DocKey,
				ClauseID:   it.ClauseID,
				ClauseHash: it.ClauseHash,
				Heading:    it.Heading,
				Snippet:    extractSnippet(it.Heading, it.ChunkText),
				Score:      1.0 / float64(k+rank),
				VectorRank: &rCopy,
			},
			bestIdx: rank,
			vecRank: rank,
		}
	}

	out := make([]SearchHit, 0, len(merged))
	for _, a := range merged {
		out = append(out, a.hit)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if out[i].DocKey != out[j].DocKey {
			return out[i].DocKey < out[j].DocKey
		}
		return out[i].ClauseID < out[j].ClauseID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func extractSnippet(heading, chunkText string) string {
	text := strings.TrimSpace(chunkText)
	if idx := strings.Index(text, "\n\n"); idx >= 0 {
		body := strings.TrimSpace(text[idx+2:])
		if body != "" {
			return truncateRunes(body, snippetMaxRunes)
		}
	}
	if text != "" {
		return truncateRunes(text, snippetMaxRunes)
	}
	return truncateRunes(strings.TrimSpace(heading), snippetMaxRunes)
}

func candidatePoolK(limit int) int32 {
	pool := limit * 3
	if pool < 24 {
		pool = 24
	}
	if pool > 50 {
		pool = 50
	}
	return int32(pool)
}

func expandFTSRows(rows []db.SearchEmbeddingsFTSRow, hashToRefs map[string][]clauseRef) []RankedChunk {
	out := make([]RankedChunk, 0, len(rows))
	for _, r := range rows {
		for _, ref := range hashToRefs[r.ClauseHash] {
			out = append(out, RankedChunk{
				DocKey:     ref.DocKey,
				ClauseID:   ref.ClauseID,
				ClauseHash: r.ClauseHash,
				Heading:    ref.Heading,
				ChunkIndex: r.ChunkIndex,
				ChunkText:  r.ChunkText,
				Score:      r.Rank,
			})
		}
	}
	return out
}

func expandAdHocRows(rows []db.SearchAdHocChunksFTSRow, hashToRefs map[string][]clauseRef) []RankedChunk {
	out := make([]RankedChunk, 0, len(rows))
	for _, r := range rows {
		for _, ref := range hashToRefs[r.ClauseHash] {
			out = append(out, RankedChunk{
				DocKey:     ref.DocKey,
				ClauseID:   ref.ClauseID,
				ClauseHash: r.ClauseHash,
				Heading:    ref.Heading,
				ChunkIndex: r.ChunkIndex,
				ChunkText:  r.ChunkText,
				Score:      r.Rank,
			})
		}
	}
	return out
}

func expandVectorRows(rows []db.SearchEmbeddingsVectorExactRow, hashToRefs map[string][]clauseRef) []RankedChunk {
	out := make([]RankedChunk, 0, len(rows))
	for _, r := range rows {
		for _, ref := range hashToRefs[r.ClauseHash] {
			out = append(out, RankedChunk{
				DocKey:     ref.DocKey,
				ClauseID:   ref.ClauseID,
				ClauseHash: r.ClauseHash,
				Heading:    ref.Heading,
				ChunkIndex: r.ChunkIndex,
				ChunkText:  r.ChunkText,
				Score:      r.CosineSimilarity,
			})
		}
	}
	return out
}

func singleSignalHits(items []RankedChunk, isFTS bool, limit int) []SearchHit {
	seen := make(map[string]bool, len(items))
	out := make([]SearchHit, 0, len(items))
	for _, it := range items {
		key := clauseCompositeKey(it.DocKey, it.ClauseID)
		if seen[key] {
			continue
		}
		seen[key] = true
		rank := len(out) + 1
		rCopy := rank
		h := SearchHit{
			DocKey:     it.DocKey,
			ClauseID:   it.ClauseID,
			ClauseHash: it.ClauseHash,
			Heading:    it.Heading,
			Snippet:    extractSnippet(it.Heading, it.ChunkText),
			Score:      it.Score,
		}
		if isFTS {
			h.FTSRank = &rCopy
		} else {
			h.VectorRank = &rCopy
		}
		out = append(out, h)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// Search ejecuta búsqueda híbrida, fts o vector sobre el snapshot HEAD de la rama indicada.
func (s *SearchService) Search(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, in SearchInput) (searchOut SearchOutput, retErr error) {
	query := strings.TrimSpace(in.Query)
	if query == "" || utf8.RuneCountInString(query) > MaxQueryRunes {
		return SearchOutput{}, fmt.Errorf("%w: query debe tener entre 1 y %d caracteres", ErrInvalidInput, MaxQueryRunes)
	}

	branch := strings.TrimSpace(in.Branch)
	if branch == "" {
		branch = defaultBranchName
	}

	mode := strings.TrimSpace(strings.ToLower(in.Mode))
	if mode == "" {
		mode = ModeHybrid
	}
	switch mode {
	case ModeHybrid, ModeFTS, ModeVector:
	default:
		return SearchOutput{}, fmt.Errorf("%w: modo de búsqueda inválido %q", ErrInvalidInput, mode)
	}

	limit := in.Limit
	if limit == 0 {
		limit = DefaultSearchLimit
	}
	if limit < 1 || limit > MaxSearchLimit {
		return SearchOutput{}, fmt.Errorf("%w: limit debe estar entre 1 y %d", ErrInvalidInput, MaxSearchLimit)
	}

	startTime := time.Now()
	ctx, span := otel.GetTracerProvider().Tracer(ragInstrumentationName).Start(ctx, "rag.search")
	span.SetAttributes(
		attribute.String("lexdag.rag.mode", mode),
		attribute.String("lexdag.org_id", orgCtx.OrganizationID.String()),
	)
	defer func() {
		if retErr != nil {
			span.RecordError(retErr)
			span.SetStatus(codes.Error, "rag.search falló")
		}
		span.End()
		if h := s.searchDurationHistogram(); h != nil {
			h.Record(ctx, time.Since(startTime).Seconds(), metric.WithAttributes(attribute.String("mode", mode)))
		}
	}()

	var (
		commitHash string
		rawDocs    []db.CommitDocument
	)
	if err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(txCtx context.Context, q *db.Queries) error {
		if _, err := q.GetRepositoryByOrgAndID(txCtx, db.GetRepositoryByOrgAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
		}); err != nil {
			if errors.Is(postgres.MapError(err), postgres.ErrNotFound) {
				return ErrRepoNotFound
			}
			return err
		}
		br, err := q.GetBranch(txCtx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           branch,
		})
		if err != nil {
			if errors.Is(postgres.MapError(err), postgres.ErrNotFound) {
				return ErrBranchNotFound
			}
			return err
		}
		commitHash = br.HeadCommitHash
		rawDocs, err = q.ListCommitDocumentsFull(txCtx, db.ListCommitDocumentsFullParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     commitHash,
		})
		return err
	}); err != nil {
		return SearchOutput{}, err
	}

	parsedDocs := make(map[string]*clause.Document, len(rawDocs))
	for _, d := range rawDocs {
		doc, err := clause.ParseDocument([]byte(d.RawMarkdown))
		if err != nil {
			return SearchOutput{}, fmt.Errorf("rag: error al parsear documento %q: %w", d.DocKey, err)
		}
		parsedDocs[d.DocKey] = doc
	}

	snap := buildSnapshotIndexData(parsedDocs)
	out := SearchOutput{
		RepoID:     repoID,
		Branch:     branch,
		CommitHash: commitHash,
		Mode:       mode,
		Results:    []SearchHit{},
	}
	if len(snap.chunks) == 0 {
		return out, nil
	}

	poolK := candidatePoolK(limit)

	// Modo FTS puro: 0 llamadas a Embedder y 0 escrituras en embeddings.
	if mode == ModeFTS {
		seenChunks := make(map[chunkKey]bool, len(snap.chunks))
		hashes := make([]string, 0, len(snap.chunks))
		indices := make([]int32, 0, len(snap.chunks))
		texts := make([]string, 0, len(snap.chunks))
		for _, ch := range snap.chunks {
			ck := chunkKey{clauseHash: ch.ClauseHash, chunkIndex: ch.ChunkIndex}
			if seenChunks[ck] {
				continue
			}
			seenChunks[ck] = true
			hashes = append(hashes, ch.ClauseHash)
			indices = append(indices, ch.ChunkIndex)
			texts = append(texts, ch.ChunkText)
		}
		var rows []db.SearchAdHocChunksFTSRow
		if err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(txCtx context.Context, q *db.Queries) error {
			var qErr error
			rows, qErr = q.SearchAdHocChunksFTS(txCtx, db.SearchAdHocChunksFTSParams{
				ClauseHashes: hashes,
				ChunkIndices: indices,
				ChunkTexts:   texts,
				QueryText:    query,
				LimitCount:   poolK,
			})
			return qErr
		}); err != nil {
			return SearchOutput{}, err
		}
		hits := singleSignalHits(expandAdHocRows(rows, snap.hashToRefs), true, limit)
		out.Results = hits
		out.Total = len(hits)
		return out, nil
	}

	// Modos vector e hybrid: indexación incremental + embedding de consulta FUERA de TX.
	out.Model = s.embedder.Model()
	indexedNew, err := s.indexer.EnsureIndexed(ctx, s.pool, orgCtx.OrganizationID, repoID, snap.chunks)
	if err != nil {
		if errors.Is(err, ai.ErrTransient) {
			return SearchOutput{}, fmt.Errorf("%w: %w", ErrProviderUnavailable, err)
		}
		return SearchOutput{}, err
	}
	out.IndexedNew = indexedNew

	qVecs, err := s.embedder.EmbedTexts(ctx, []string{query})
	if err != nil {
		if errors.Is(err, ai.ErrTransient) {
			return SearchOutput{}, fmt.Errorf("%w: %w", ErrProviderUnavailable, err)
		}
		return SearchOutput{}, err
	}
	if len(qVecs) != 1 {
		return SearchOutput{}, fmt.Errorf("%w: respuesta de embedding inválida para consulta", ErrProviderUnavailable)
	}
	normQ, err := ai.L2Normalize(qVecs[0], s.embedder.Dimensions())
	if err != nil {
		return SearchOutput{}, fmt.Errorf("%w: %w", ErrProviderUnavailable, err)
	}
	dims, err := embedDims32(s.embedder.Dimensions())
	if err != nil {
		return SearchOutput{}, err
	}
	qVecText := pgvector.NewVector(normQ).String()

	var (
		vecRows []db.SearchEmbeddingsVectorExactRow
		ftsRows []db.SearchEmbeddingsFTSRow
	)
	if err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(txCtx context.Context, q *db.Queries) error {
		var qErr error
		vecRows, qErr = q.SearchEmbeddingsVectorExact(txCtx, db.SearchEmbeddingsVectorExactParams{
			QueryEmbedding: qVecText,
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Model:          s.embedder.Model(),
			Dimensions:     dims,
			TaskType:       s.embedder.TaskType(),
			ClauseHashes:   snap.activeHashes,
			LimitCount:     poolK,
		})
		if qErr != nil {
			return qErr
		}
		if mode == ModeHybrid {
			ftsRows, qErr = q.SearchEmbeddingsFTS(txCtx, db.SearchEmbeddingsFTSParams{
				QueryText:      query,
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				Model:          s.embedder.Model(),
				Dimensions:     dims,
				TaskType:       s.embedder.TaskType(),
				ClauseHashes:   snap.activeHashes,
				LimitCount:     poolK,
			})
			if qErr != nil {
				return qErr
			}
		}
		return nil
	}); err != nil {
		return SearchOutput{}, err
	}

	vecRanked := expandVectorRows(vecRows, snap.hashToRefs)
	if mode == ModeVector {
		hits := singleSignalHits(vecRanked, false, limit)
		out.Results = hits
		out.Total = len(hits)
		return out, nil
	}

	ftsRanked := expandFTSRows(ftsRows, snap.hashToRefs)
	hits := FuseRRF(ftsRanked, vecRanked, s.rrfK, limit)
	out.Results = hits
	out.Total = len(hits)
	return out, nil
}
