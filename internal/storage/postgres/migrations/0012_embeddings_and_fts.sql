-- +goose Up
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector') THEN
        RAISE EXCEPTION 'extensión obligatoria pgvector (vector) no está instalada';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'unaccent') THEN
        RAISE EXCEPTION 'extensión obligatoria unaccent no está instalada';
    END IF;
END
$$;
-- +goose StatementEnd

CREATE TEXT SEARCH CONFIGURATION public.spanish_unaccent (COPY = pg_catalog.spanish);

ALTER TEXT SEARCH CONFIGURATION public.spanish_unaccent
    ALTER MAPPING FOR hword, hword_part, word
    WITH public.unaccent, spanish_stem;

CREATE TABLE embeddings (
    id uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    repo_id uuid NOT NULL,
    clause_hash text NOT NULL CHECK (clause_hash ~ '^[0-9a-f]{64}$'),
    chunk_index integer NOT NULL CHECK (chunk_index >= 0),
    model text NOT NULL CHECK (btrim(model) <> '' AND char_length(model) <= 100),
    dimensions integer NOT NULL CHECK (dimensions = 768),
    task_type text NOT NULL CHECK (btrim(task_type) <> '' AND char_length(task_type) <= 64),
    chunk_text text NOT NULL CHECK (btrim(chunk_text) <> ''),
    fts_vector tsvector GENERATED ALWAYS AS (to_tsvector('public.spanish_unaccent'::regconfig, chunk_text)) STORED NOT NULL,
    embedding vector(768) NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT fk_embeddings_repo FOREIGN KEY (organization_id, repo_id)
        REFERENCES repositories(organization_id, id) ON DELETE RESTRICT,
    CONSTRAINT uq_embeddings_content UNIQUE (organization_id, repo_id, clause_hash, chunk_index, model, dimensions, task_type)
);

CREATE INDEX idx_embeddings_scope_lookup
    ON embeddings (organization_id, repo_id, model, dimensions, task_type, clause_hash);

CREATE INDEX idx_embeddings_fts_gin
    ON embeddings USING gin (fts_vector);

-- +goose Down

DROP TABLE IF EXISTS embeddings;
DROP TEXT SEARCH CONFIGURATION IF EXISTS public.spanish_unaccent;
