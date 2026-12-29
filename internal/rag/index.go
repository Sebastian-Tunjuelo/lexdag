package rag

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
)

// Indexer persiste de forma incremental e idempotente chunks en la tabla embeddings bajo FORCE RLS.
type Indexer struct {
	embedder  ai.Embedder
	batchSize int
}

// NewIndexer crea un Indexer usando el Embedder proporcionado.
func NewIndexer(embedder ai.Embedder, batchSize int) (*Indexer, error) {
	if embedder == nil {
		return nil, errors.New("rag: Embedder nulo")
	}
	if batchSize <= 0 {
		batchSize = ai.DefaultEmbedBatchSize
	}
	return &Indexer{
		embedder:  embedder,
		batchSize: batchSize,
	}, nil
}

type chunkKey struct {
	clauseHash string
	chunkIndex int32
}

const defaultBulkInsertBatchSize = 200

// EnsureIndexed calcula e inserta únicamente los chunks faltantes (por clave de contenido)
// sin mantener ninguna transacción PostgreSQL abierta durante las llamadas al proveedor IA.
func (idx *Indexer) EnsureIndexed(ctx context.Context, pool *pgxpool.Pool, orgID, repoID uuid.UUID, chunks []ClauseChunk) (int, error) {
	n, _, err := idx.ensureIndexedWithVectors(ctx, pool, orgID, repoID, chunks, false)
	return n, err
}

func (idx *Indexer) ensureIndexedWithVectors(ctx context.Context, pool *pgxpool.Pool, orgID, repoID uuid.UUID, chunks []ClauseChunk, loadExistingVectors bool) (int, map[chunkKey][]float32, error) {
	if pool == nil {
		return 0, nil, errors.New("rag: pool PostgreSQL nulo")
	}
	if len(chunks) == 0 {
		return 0, nil, nil
	}

	// Deduplicar por (clause_hash, chunk_index) con orden determinístico.
	uniqueMap := make(map[chunkKey]ClauseChunk, len(chunks))
	hashSet := make(map[string]bool)
	for _, ch := range chunks {
		k := chunkKey{clauseHash: ch.ClauseHash, chunkIndex: ch.ChunkIndex}
		if _, exists := uniqueMap[k]; !exists {
			uniqueMap[k] = ch
			hashSet[ch.ClauseHash] = true
		}
	}
	hashes := make([]string, 0, len(hashSet))
	for h := range hashSet {
		hashes = append(hashes, h)
	}
	sort.Strings(hashes)

	keys := make([]chunkKey, 0, len(uniqueMap))
	for k := range uniqueMap {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].clauseHash != keys[j].clauseHash {
			return keys[i].clauseHash < keys[j].clauseHash
		}
		return keys[i].chunkIndex < keys[j].chunkIndex
	})

	model := idx.embedder.Model()
	dims, err := embedDims32(idx.embedder.Dimensions())
	if err != nil {
		return 0, nil, err
	}
	taskType := idx.embedder.TaskType()

	// TX corta 1: consultar qué chunks ya existen (y opcionalmente reutilizar chunk_index=0).
	existing := make(map[chunkKey]bool)
	cached := make(map[chunkKey][]float32)
	var existingFirstRows []db.ListExistingEmbeddingsWithFirstChunkRow
	if err := postgres.WithTenantTx(ctx, pool, orgID, func(txCtx context.Context, q *db.Queries) error {
		if loadExistingVectors {
			rows, qErr := q.ListExistingEmbeddingsWithFirstChunk(txCtx, db.ListExistingEmbeddingsWithFirstChunkParams{
				OrganizationID: orgID,
				RepoID:         repoID,
				Model:          model,
				Dimensions:     dims,
				TaskType:       taskType,
				ClauseHashes:   hashes,
			})
			if qErr != nil {
				return qErr
			}
			existingFirstRows = rows
			return nil
		}
		rows, qErr := q.ListExistingEmbeddingKeys(txCtx, db.ListExistingEmbeddingKeysParams{
			OrganizationID: orgID,
			RepoID:         repoID,
			Model:          model,
			Dimensions:     dims,
			TaskType:       taskType,
			ClauseHashes:   hashes,
		})
		if qErr != nil {
			return qErr
		}
		for _, r := range rows {
			existing[chunkKey{clauseHash: r.ClauseHash, chunkIndex: r.ChunkIndex}] = true
		}
		return nil
	}); err != nil {
		return 0, nil, err
	}

	if loadExistingVectors {
		for _, r := range existingFirstRows {
			k := chunkKey{clauseHash: r.ClauseHash, chunkIndex: r.ChunkIndex}
			existing[k] = true
			if r.ChunkIndex == 0 && r.EmbeddingText != "" {
				var v pgvector.Vector
				if parseErr := v.Parse(r.EmbeddingText); parseErr == nil {
					vec := v.Slice()
					if len(vec) == int(dims) {
						cached[k] = vec
					}
				}
			}
		}
	}

	missing := make([]ClauseChunk, 0)
	for _, k := range keys {
		if !existing[k] {
			missing = append(missing, uniqueMap[k])
		}
	}
	if len(missing) == 0 {
		return 0, cached, nil
	}

	// Calcular embeddings FUERA de cualquier transacción SQL.
	vectors := make([][]float32, 0, len(missing))
	for start := 0; start < len(missing); start += idx.batchSize {
		end := start + idx.batchSize
		if end > len(missing) {
			end = len(missing)
		}
		texts := make([]string, end-start)
		for i, ch := range missing[start:end] {
			texts[i] = ch.ChunkText
		}
		batchVecs, err := idx.embedder.EmbedTexts(ctx, texts)
		if err != nil {
			return 0, nil, err
		}
		if len(batchVecs) != len(texts) {
			return 0, nil, fmt.Errorf("rag: EmbedTexts devolvió %d vectores para %d textos", len(batchVecs), len(texts))
		}
		vectors = append(vectors, batchVecs...)
	}

	// Preparar lotes de inserción masiva FUERA de la transacción SQL.
	ids := make([]string, len(missing))
	clauseHashes := make([]string, len(missing))
	chunkIndices := make([]int32, len(missing))
	chunkTexts := make([]string, len(missing))
	embeddingTexts := make([]string, len(missing))
	for i, ch := range missing {
		normVec, err := ai.L2Normalize(vectors[i], int(dims))
		if err != nil {
			return 0, nil, err
		}
		cached[chunkKey{clauseHash: ch.ClauseHash, chunkIndex: ch.ChunkIndex}] = normVec
		ids[i] = uuid.New().String()
		clauseHashes[i] = ch.ClauseHash
		chunkIndices[i] = ch.ChunkIndex
		chunkTexts[i] = ch.ChunkText
		embeddingTexts[i] = pgvector.NewVector(normVec).String()
	}

	// TX corta 2: insertar nuevos chunks en lotes con UNNEST + ON CONFLICT DO NOTHING.
	now := time.Now().UTC()
	if err := postgres.WithTenantTx(ctx, pool, orgID, func(txCtx context.Context, q *db.Queries) error {
		for start := 0; start < len(missing); start += defaultBulkInsertBatchSize {
			end := start + defaultBulkInsertBatchSize
			if end > len(missing) {
				end = len(missing)
			}
			if err := q.InsertEmbeddingChunksBulk(txCtx, db.InsertEmbeddingChunksBulkParams{
				OrganizationID: orgID,
				RepoID:         repoID,
				Model:          model,
				Dimensions:     dims,
				TaskType:       taskType,
				CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
				Ids:            ids[start:end],
				ClauseHashes:   clauseHashes[start:end],
				ChunkIndices:   chunkIndices[start:end],
				ChunkTexts:     chunkTexts[start:end],
				Embeddings:     embeddingTexts[start:end],
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return 0, nil, err
	}

	return len(missing), cached, nil
}

func embedDims32(dim int) (int32, error) {
	if dim <= 0 || dim > 1<<16 {
		return 0, fmt.Errorf("rag: dimensión de embedding fuera de rango: %d", dim)
	}
	return int32(dim), nil // #nosec G115 -- acotado explícitamente a 1..65536
}
