-- name: ListExistingEmbeddingKeys :many
SELECT clause_hash, chunk_index
FROM embeddings
WHERE organization_id = sqlc.arg(organization_id)
  AND repo_id = sqlc.arg(repo_id)
  AND model = sqlc.arg(model)
  AND dimensions = sqlc.arg(dimensions)
  AND task_type = sqlc.arg(task_type)
  AND clause_hash = ANY(sqlc.arg(clause_hashes)::text[]);

-- name: ListExistingEmbeddingsWithFirstChunk :many
SELECT
    clause_hash,
    chunk_index,
    CASE WHEN chunk_index = 0 THEN embedding::text ELSE '' END::text AS embedding_text
FROM embeddings
WHERE organization_id = sqlc.arg(organization_id)
  AND repo_id = sqlc.arg(repo_id)
  AND model = sqlc.arg(model)
  AND dimensions = sqlc.arg(dimensions)
  AND task_type = sqlc.arg(task_type)
  AND clause_hash = ANY(sqlc.arg(clause_hashes)::text[]);

-- name: InsertEmbeddingChunk :exec
INSERT INTO embeddings (
    id,
    organization_id,
    repo_id,
    clause_hash,
    chunk_index,
    model,
    dimensions,
    task_type,
    chunk_text,
    embedding,
    created_at
) VALUES (
    sqlc.arg(id),
    sqlc.arg(organization_id),
    sqlc.arg(repo_id),
    sqlc.arg(clause_hash),
    sqlc.arg(chunk_index),
    sqlc.arg(model),
    sqlc.arg(dimensions),
    sqlc.arg(task_type),
    sqlc.arg(chunk_text),
    sqlc.arg(embedding)::text::vector(768),
    sqlc.arg(created_at)
)
ON CONFLICT (organization_id, repo_id, clause_hash, chunk_index, model, dimensions, task_type) DO NOTHING;

-- name: InsertEmbeddingChunksBulk :exec
INSERT INTO embeddings (
    id,
    organization_id,
    repo_id,
    clause_hash,
    chunk_index,
    model,
    dimensions,
    task_type,
    chunk_text,
    embedding,
    created_at
)
SELECT
    u_id.id::uuid,
    sqlc.arg(organization_id),
    sqlc.arg(repo_id),
    u_hash.clause_hash::text,
    u_idx.chunk_index::integer,
    sqlc.arg(model),
    sqlc.arg(dimensions),
    sqlc.arg(task_type),
    u_text.chunk_text::text,
    u_emb.embedding::text::vector(768),
    sqlc.arg(created_at)
FROM unnest(sqlc.arg(ids)::text[]) WITH ORDINALITY AS u_id(id, ord)
JOIN unnest(sqlc.arg(clause_hashes)::text[]) WITH ORDINALITY AS u_hash(clause_hash, ord) USING (ord)
JOIN unnest(sqlc.arg(chunk_indices)::integer[]) WITH ORDINALITY AS u_idx(chunk_index, ord) USING (ord)
JOIN unnest(sqlc.arg(chunk_texts)::text[]) WITH ORDINALITY AS u_text(chunk_text, ord) USING (ord)
JOIN unnest(sqlc.arg(embeddings)::text[]) WITH ORDINALITY AS u_emb(embedding, ord) USING (ord)
ON CONFLICT (organization_id, repo_id, clause_hash, chunk_index, model, dimensions, task_type) DO NOTHING;

-- name: SearchEmbeddingsVectorExact :many
SELECT
    clause_hash,
    chunk_index,
    chunk_text,
    (1.0 - (embedding <=> sqlc.arg(query_embedding)::text::vector(768)))::double precision AS cosine_similarity
FROM embeddings
WHERE organization_id = sqlc.arg(organization_id)
  AND repo_id = sqlc.arg(repo_id)
  AND model = sqlc.arg(model)
  AND dimensions = sqlc.arg(dimensions)
  AND task_type = sqlc.arg(task_type)
  AND clause_hash = ANY(sqlc.arg(clause_hashes)::text[])
ORDER BY embedding <=> sqlc.arg(query_embedding)::text::vector(768), clause_hash ASC, chunk_index ASC
LIMIT sqlc.arg(limit_count);

-- name: SearchEmbeddingsFTS :many
SELECT
    e.clause_hash,
    e.chunk_index,
    e.chunk_text,
    ts_rank_cd(e.fts_vector, q.query)::double precision AS rank
FROM embeddings e,
    (
        SELECT COALESCE(
            NULLIF(websearch_to_tsquery('public.spanish_unaccent'::regconfig, sqlc.arg(query_text)::text), ''::tsquery),
            plainto_tsquery('public.spanish_unaccent'::regconfig, sqlc.arg(query_text)::text)
        ) AS query
    ) q
WHERE e.organization_id = sqlc.arg(organization_id)
  AND e.repo_id = sqlc.arg(repo_id)
  AND e.model = sqlc.arg(model)
  AND e.dimensions = sqlc.arg(dimensions)
  AND e.task_type = sqlc.arg(task_type)
  AND e.clause_hash = ANY(sqlc.arg(clause_hashes)::text[])
  AND e.fts_vector @@ q.query
ORDER BY rank DESC, e.clause_hash ASC, e.chunk_index ASC
LIMIT sqlc.arg(limit_count);

-- name: SearchAdHocChunksFTS :many
SELECT
    h.clause_hash::text AS clause_hash,
    i.chunk_index::integer AS chunk_index,
    x.chunk_text::text AS chunk_text,
    ts_rank_cd(to_tsvector('public.spanish_unaccent'::regconfig, x.chunk_text::text), q.query)::double precision AS rank
FROM unnest(sqlc.arg(clause_hashes)::text[]) WITH ORDINALITY AS h(clause_hash, ord)
JOIN unnest(sqlc.arg(chunk_indices)::integer[]) WITH ORDINALITY AS i(chunk_index, ord) USING (ord)
JOIN unnest(sqlc.arg(chunk_texts)::text[]) WITH ORDINALITY AS x(chunk_text, ord) USING (ord),
    (
        SELECT COALESCE(
            NULLIF(websearch_to_tsquery('public.spanish_unaccent'::regconfig, sqlc.arg(query_text)::text), ''::tsquery),
            plainto_tsquery('public.spanish_unaccent'::regconfig, sqlc.arg(query_text)::text)
        ) AS query
    ) q
WHERE to_tsvector('public.spanish_unaccent'::regconfig, x.chunk_text::text) @@ q.query
ORDER BY rank DESC, h.clause_hash ASC, i.chunk_index ASC
LIMIT sqlc.arg(limit_count);
