package rag

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
)

// IndexingStats registra el resultado y la duración de la preparación de un snapshot.
type IndexingStats struct {
	IndexedNew  int
	TotalChunks int
	Latency     time.Duration
}

// PreparedSnapshot encapsula un snapshot contractual pre-indexado (o listo para FTS ad-hoc) bajo RLS.
type PreparedSnapshot struct {
	orgID          uuid.UUID
	repoID         uuid.UUID
	docs           map[string]*clause.Document
	snapData       snapshotIndexData
	byKey          map[string]clause.Clause
	cachedVecs     map[chunkKey][]float32
	indexedVectors bool
}

// SnapshotRetriever encapsula la preparación de snapshots y la recuperación FTS, vector e híbrida (RRF)
// compartida entre PRAnalyzer y la suite de evaluación comparativa (SPEC-15).
type SnapshotRetriever struct {
	pool     *pgxpool.Pool
	embedder ai.Embedder
	indexer  *Indexer
	rrfK     int
}

// NewSnapshotRetriever construye un SnapshotRetriever validando pool y embedder.
func NewSnapshotRetriever(pool *pgxpool.Pool, embedder ai.Embedder, cfg SearchConfig) (*SnapshotRetriever, error) {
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
	return &SnapshotRetriever{
		pool:     pool,
		embedder: embedder,
		indexer:  indexer,
		rrfK:     rrfK,
	}, nil
}

// PrepareSnapshot construye las estructuras de chunking del snapshot e indexa embeddings incrementalmente
// cuando indexVectors es true. Cuando indexVectors es false, realiza 0 llamadas a Embedder y 0 escrituras en BD.
func (r *SnapshotRetriever) PrepareSnapshot(ctx context.Context, orgID, repoID uuid.UUID, docs map[string]*clause.Document, indexVectors bool) (*PreparedSnapshot, IndexingStats, error) {
	if docs == nil {
		docs = map[string]*clause.Document{}
	}
	snapData := buildSnapshotIndexData(docs)
	byKey := make(map[string]clause.Clause)
	for docKey, doc := range docs {
		if doc == nil {
			continue
		}
		for _, c := range doc.Clauses {
			byKey[clauseCompositeKey(docKey, c.ID)] = c
		}
	}

	stats := IndexingStats{
		TotalChunks: len(snapData.chunks),
	}
	var cachedVecs map[chunkKey][]float32
	if indexVectors && len(snapData.chunks) > 0 {
		start := time.Now()
		indexedNew, vecs, err := r.indexer.ensureIndexedWithVectors(ctx, r.pool, orgID, repoID, snapData.chunks, true)
		if err != nil {
			return nil, stats, err
		}
		stats.IndexedNew = indexedNew
		stats.Latency = time.Since(start)
		cachedVecs = vecs
	}

	return &PreparedSnapshot{
		orgID:          orgID,
		repoID:         repoID,
		docs:           docs,
		snapData:       snapData,
		byKey:          byKey,
		cachedVecs:     cachedVecs,
		indexedVectors: indexVectors,
	}, stats, nil
}

// RetrieveForClause recupera hasta topK cláusulas relacionadas (excluyendo siempre la cláusula origen)
// mediante ModeFTS, ModeVector o ModeHybrid (RRF k=rrfK).
func (r *SnapshotRetriever) RetrieveForClause(ctx context.Context, snap *PreparedSnapshot, source ai.ClauseInput, mode string, topK int) ([]SearchHit, error) {
	if snap == nil {
		return nil, errors.New("rag: PreparedSnapshot nulo")
	}
	if topK <= 0 {
		return nil, fmt.Errorf("%w: topK debe ser > 0", ErrInvalidInput)
	}
	normMode := strings.TrimSpace(strings.ToLower(mode))
	switch normMode {
	case ModeFTS, ModeVector, ModeHybrid:
	default:
		return nil, fmt.Errorf("%w: modo de búsqueda inválido %q", ErrInvalidInput, mode)
	}
	if len(snap.snapData.chunks) == 0 {
		return []SearchHit{}, nil
	}

	srcKey := clauseCompositeKey(source.DocKey, source.ClauseID)
	queryText := snap.snapData.firstChunk[srcKey]
	if queryText == "" {
		srcClause := clause.Clause{
			ID:                source.ClauseID,
			NormalizedHeading: source.Heading,
			NormalizedBody:    source.Body,
		}
		srcHash := dag.HashClauseV1(srcClause.ID, srcClause.NormalizedHeading, srcClause.NormalizedBody)
		if chs := ChunkClause(source.DocKey, srcClause, srcHash); len(chs) > 0 {
			queryText = chs[0].ChunkText
		} else {
			queryText = strings.TrimSpace(source.Heading + "\n\n" + source.Body)
		}
	}

	ftsOrQuery := buildFTSOrQuery(queryText)
	poolK := candidatePoolK(topK + 1)

	// Modo FTS puro: 0 llamadas a Embedder y 0 escrituras en embeddings.
	if normMode == ModeFTS {
		if ftsOrQuery == "" {
			return []SearchHit{}, nil
		}
		seenChunks := make(map[chunkKey]bool, len(snap.snapData.chunks))
		hashes := make([]string, 0, len(snap.snapData.chunks))
		indices := make([]int32, 0, len(snap.snapData.chunks))
		texts := make([]string, 0, len(snap.snapData.chunks))
		for _, ch := range snap.snapData.chunks {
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
		if err := postgres.WithTenantTx(ctx, r.pool, snap.orgID, func(txCtx context.Context, q *db.Queries) error {
			var qErr error
			rows, qErr = q.SearchAdHocChunksFTS(txCtx, db.SearchAdHocChunksFTSParams{
				ClauseHashes: hashes,
				ChunkIndices: indices,
				ChunkTexts:   texts,
				QueryText:    ftsOrQuery,
				LimitCount:   poolK,
			})
			return qErr
		}); err != nil {
			return nil, err
		}
		return excludeSourceHits(singleSignalHits(expandAdHocRows(rows, snap.snapData.hashToRefs), true, topK+1), source, topK), nil
	}

	if !snap.indexedVectors {
		return nil, errors.New("rag: modo vector/hybrid requiere PrepareSnapshot con indexVectors=true")
	}

	dims, err := embedDims32(r.embedder.Dimensions())
	if err != nil {
		return nil, err
	}

	srcHash := dag.HashClauseV1(source.ClauseID, strings.TrimSpace(source.Heading), strings.TrimSpace(source.Body))
	normQ, ok := snap.cachedVecs[chunkKey{clauseHash: srcHash, chunkIndex: 0}]
	if !ok {
		qVecs, embErr := r.embedder.EmbedTexts(ctx, []string{queryText})
		if embErr != nil {
			return nil, embErr
		}
		if len(qVecs) != 1 {
			return nil, errors.New("rag: respuesta inválida de EmbedTexts para cláusula consultada")
		}
		normQ, err = ai.L2Normalize(qVecs[0], r.embedder.Dimensions())
		if err != nil {
			return nil, err
		}
	}
	qVecText := pgvector.NewVector(normQ).String()

	var (
		vecRows []db.SearchEmbeddingsVectorExactRow
		ftsRows []db.SearchEmbeddingsFTSRow
	)
	if err := postgres.WithTenantTx(ctx, r.pool, snap.orgID, func(txCtx context.Context, q *db.Queries) error {
		var qErr error
		vecRows, qErr = q.SearchEmbeddingsVectorExact(txCtx, db.SearchEmbeddingsVectorExactParams{
			QueryEmbedding: qVecText,
			OrganizationID: snap.orgID,
			RepoID:         snap.repoID,
			Model:          r.embedder.Model(),
			Dimensions:     dims,
			TaskType:       r.embedder.TaskType(),
			ClauseHashes:   snap.snapData.activeHashes,
			LimitCount:     poolK,
		})
		if qErr != nil {
			return qErr
		}
		if normMode == ModeHybrid && ftsOrQuery != "" {
			ftsRows, qErr = q.SearchEmbeddingsFTS(txCtx, db.SearchEmbeddingsFTSParams{
				QueryText:      ftsOrQuery,
				OrganizationID: snap.orgID,
				RepoID:         snap.repoID,
				Model:          r.embedder.Model(),
				Dimensions:     dims,
				TaskType:       r.embedder.TaskType(),
				ClauseHashes:   snap.snapData.activeHashes,
				LimitCount:     poolK,
			})
			if qErr != nil {
				return qErr
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	vecRanked := expandVectorRows(vecRows, snap.snapData.hashToRefs)
	if normMode == ModeVector {
		return excludeSourceHits(singleSignalHits(vecRanked, false, topK+1), source, topK), nil
	}

	ftsRanked := expandFTSRows(ftsRows, snap.snapData.hashToRefs)
	fused := FuseRRF(ftsRanked, vecRanked, r.rrfK, topK+1)
	return excludeSourceHits(fused, source, topK), nil
}

func (snap *PreparedSnapshot) clauseInputFor(docKey, clauseID string) (ai.ClauseInput, bool) {
	c, ok := snap.byKey[clauseCompositeKey(docKey, clauseID)]
	if !ok {
		return ai.ClauseInput{}, false
	}
	return ai.ClauseInput{
		DocKey:   docKey,
		ClauseID: c.ID,
		Heading:  c.NormalizedHeading,
		Body:     c.NormalizedBody,
	}, true
}

func excludeSourceHits(hits []SearchHit, source ai.ClauseInput, limit int) []SearchHit {
	out := make([]SearchHit, 0, len(hits))
	for _, h := range hits {
		if h.DocKey == source.DocKey && h.ClauseID == source.ClauseID {
			continue
		}
		out = append(out, h)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}
