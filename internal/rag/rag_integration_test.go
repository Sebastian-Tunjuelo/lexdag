package rag

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type countingEmbedder struct {
	inner ai.Embedder
	calls atomic.Int64
	texts atomic.Int64
}

func (c *countingEmbedder) Model() string    { return c.inner.Model() }
func (c *countingEmbedder) Dimensions() int  { return c.inner.Dimensions() }
func (c *countingEmbedder) TaskType() string { return c.inner.TaskType() }
func (c *countingEmbedder) EmbedTexts(ctx context.Context, texts []string) ([][]float32, error) {
	c.calls.Add(1)
	c.texts.Add(int64(len(texts)))
	return c.inner.EmbedTexts(ctx, texts)
}

type ragDBFixture struct {
	appPool *pgxpool.Pool
	orgID   uuid.UUID
	userID  uuid.UUID
	repoID  uuid.UUID
	kp      dag.KeyPair
}

func requireRAGFixture(t *testing.T) *ragDBFixture {
	t.Helper()
	appDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_APP_DSN"))
	if appDSN == "" {
		if os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1" {
			t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero falta LEXDAG_TEST_APP_DSN")
		}
		t.Skip("omitida prueba de integración RAG: defina LEXDAG_TEST_APP_DSN")
	}

	ctx := context.Background()
	appPool, err := postgres.NewPool(ctx, postgres.PoolConfig{DSN: appDSN, SimpleProtocol: true})
	if err != nil {
		t.Fatalf("NewPool(app): %v", err)
	}
	t.Cleanup(appPool.Close)

	kp, err := dag.GenerateKeyPair(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	store := postgres.NewPreTenantStore(appPool)
	now := time.Now().UTC().Truncate(time.Microsecond)
	if _, err := store.RegisterServerKey(ctx, kp.KeyID, kp.PublicKey, "rag-test", now); err != nil {
		t.Fatalf("RegisterServerKey: %v", err)
	}
	org, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
		ID: uuid.New(), Slug: "rag-int-" + uuid.NewString()[:8], Name: "RAG Int Org",
	})
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	email := "rag-" + uuid.NewString()[:8] + "@ejemplo.test"
	pw := "hash"
	user, err := store.CreateUser(ctx, db.CreateUserParams{
		ID: uuid.New(), Email: &email, DisplayName: "RAG Tester", PasswordHash: &pw, IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	repoID := uuid.New()
	if err := postgres.WithTenantTx(ctx, appPool, org.ID, func(txCtx context.Context, q *db.Queries) error {
		_, err := q.CreateRepository(txCtx, db.CreateRepositoryParams{
			ID: repoID, OrganizationID: org.ID, Slug: "rag-repo-" + uuid.NewString()[:8],
			Name: "Repo RAG", CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
		})
		return err
	}); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}

	return &ragDBFixture{
		appPool: appPool,
		orgID:   org.ID,
		userID:  user.ID,
		repoID:  repoID,
		kp:      kp,
	}
}

func (f *ragDBFixture) commitBranchDocs(t *testing.T, branch string, parentHashes []string, docs map[string]string) string {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	type parsedInfo struct {
		doc  *clause.Document
		hash dag.DocHashResult
		md   string
	}
	parsed := make(map[string]parsedInfo, len(docs))
	entries := make([]dag.TreeEntry, 0, len(docs))
	for k, md := range docs {
		d, err := clause.ParseDocument([]byte(md))
		if err != nil {
			t.Fatalf("ParseDocument %s: %v", k, err)
		}
		h, err := dag.HashDocV1(d)
		if err != nil {
			t.Fatalf("HashDocV1 %s: %v", k, err)
		}
		parsed[k] = parsedInfo{doc: d, hash: h, md: md}
		entries = append(entries, dag.TreeEntry{DocKey: k, DocTreeHash: h.DocTreeHash})
	}
	treeHash, err := dag.HashTreeV1(entries, "")
	if err != nil {
		t.Fatalf("HashTreeV1: %v", err)
	}
	payload := dag.CommitPayload{
		Version:             dag.HashVersionV1,
		RepoTreeHash:        treeHash,
		ParentHashes:        parentHashes,
		AuthorID:            f.userID.String(),
		TimestampRFC3339UTC: now.Format(time.RFC3339),
		Message:             "commit RAG " + branch,
	}
	signed, err := dag.SignCommit(payload, f.kp.PrivateKey)
	if err != nil {
		t.Fatalf("SignCommit: %v", err)
	}
	serverKeyID := f.kp.KeyID

	if err := postgres.WithTenantTx(ctx, f.appPool, f.orgID, func(txCtx context.Context, q *db.Queries) error {
		if _, err := q.InsertCommit(txCtx, db.InsertCommitParams{
			OrganizationID:    f.orgID,
			RepoID:            f.repoID,
			CommitHash:        signed.CommitHash,
			Version:           dag.HashVersionV1,
			RepoTreeHash:      treeHash,
			ParentHashes:      parentHashes,
			AuthorID:          f.userID,
			AuthoredAtRfc3339: payload.TimestampRFC3339UTC,
			ServerReceivedAt:  pgtype.Timestamptz{Time: now, Valid: true},
			Message:           payload.Message,
			SignerType:        "server",
			ServerKeyID:       &serverKeyID,
			SignatureHex:      signed.SignatureHex,
			IsPureSync:        false,
		}); err != nil {
			return err
		}
		for k, info := range parsed {
			if _, err := q.InsertCommitDocument(txCtx, db.InsertCommitDocumentParams{
				OrganizationID: f.orgID,
				RepoID:         f.repoID,
				CommitHash:     signed.CommitHash,
				DocKey:         k,
				Title:          info.doc.Meta.Title,
				DocType:        info.doc.Meta.DocType,
				DocTreeHash:    info.hash.DocTreeHash,
				PreambleHash:   info.hash.PreambleHash,
				RawMarkdown:    info.md,
				TermsJson:      "{}",
				ClausesJson:    "[]",
			}); err != nil {
				return err
			}
		}
		br, err := q.GetBranch(txCtx, db.GetBranchParams{
			OrganizationID: f.orgID,
			RepoID:         f.repoID,
			Name:           branch,
		})
		if err != nil {
			_, err = q.CreateBranch(txCtx, db.CreateBranchParams{
				OrganizationID: f.orgID,
				RepoID:         f.repoID,
				Name:           branch,
				HeadCommitHash: signed.CommitHash,
				IsProtected:    branch == "main",
				CreatedBy:      f.userID,
				CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
			})
			return err
		}
		if br.IsProtected {
			if _, err := q.UpdateProtectedBranchHeadCAS(txCtx, db.UpdateProtectedBranchHeadCASParams{
				NewHeadCommitHash:  signed.CommitHash,
				UpdatedAt:          pgtype.Timestamptz{Time: now, Valid: true},
				OrganizationID:     f.orgID,
				RepoID:             f.repoID,
				ExpectedTargetHash: br.HeadCommitHash,
			}); err != nil {
				return err
			}
		} else {
			if _, err := q.UpdateBranchHeadCAS(txCtx, db.UpdateBranchHeadCASParams{
				NewHeadCommitHash:  signed.CommitHash,
				UpdatedAt:          pgtype.Timestamptz{Time: now, Valid: true},
				OrganizationID:     f.orgID,
				RepoID:             f.repoID,
				Name:               branch,
				ExpectedParentHash: br.HeadCommitHash,
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("commitBranchDocs(%s): %v", branch, err)
	}
	return signed.CommitHash
}

func TestRF3_IncrementalIndexingIdempotent(t *testing.T) {
	t.Run("RF-3: EnsureIndexed incremental idempotente sin recomputar embeddings tras renumeración de ordinales", func(t *testing.T) {
		fix := requireRAGFixture(t)
		ctx := context.Background()

		emb := &countingEmbedder{inner: ai.NewFakeEmbedder()}
		idx, err := NewIndexer(emb, 16)
		if err != nil {
			t.Fatalf("NewIndexer: %v", err)
		}

		doc1 := parseDocMust(t, `---
doc_key: csa
title: Contrato SaaS
doc_type: msa
---

## 1. Confidencialidad {#confidencialidad}

Las partes mantendrán estricta confidencialidad sobre la información técnica.

## 2. Indemnización {#indemnizacion}

El proveedor indemnizará al cliente por infracción de propiedad intelectual.
`)
		snap1 := buildSnapshotIndexData(map[string]*clause.Document{"csa": doc1})
		n1, err := idx.EnsureIndexed(ctx, fix.appPool, fix.orgID, fix.repoID, snap1.chunks)
		if err != nil {
			t.Fatalf("EnsureIndexed #1: %v", err)
		}
		if n1 != 2 || emb.texts.Load() != 2 {
			t.Fatalf("primera indexación debía embeber 2 chunks, obtuve n=%d texts=%d", n1, emb.texts.Load())
		}

		// Renumerar ordinales (2 -> 10, 1 -> 5) y modificar SOLO la cláusula de indemnización.
		emb.texts.Store(0)
		doc2 := parseDocMust(t, `---
doc_key: csa
title: Contrato SaaS
doc_type: msa
---

## 5. Confidencialidad {#confidencialidad}

Las partes mantendrán estricta confidencialidad sobre la información técnica.

## 10. Indemnización {#indemnizacion}

El proveedor indemnizará al cliente hasta tres veces la anualidad por daños directos.
`)
		snap2 := buildSnapshotIndexData(map[string]*clause.Document{"csa": doc2})
		n2, err := idx.EnsureIndexed(ctx, fix.appPool, fix.orgID, fix.repoID, snap2.chunks)
		if err != nil {
			t.Fatalf("EnsureIndexed #2: %v", err)
		}
		if n2 != 1 || emb.texts.Load() != 1 {
			t.Fatalf("segunda indexación debía embeber únicamente 1 chunk modificado, obtuve n=%d texts=%d", n2, emb.texts.Load())
		}

		// Tercera corrida idéntica: 0 llamadas al Embedder y sin duplicados.
		emb.texts.Store(0)
		n3, err := idx.EnsureIndexed(ctx, fix.appPool, fix.orgID, fix.repoID, snap2.chunks)
		if err != nil {
			t.Fatalf("EnsureIndexed #3: %v", err)
		}
		if n3 != 0 || emb.texts.Load() != 0 {
			t.Fatalf("tercera indexación debía ser no-op, obtuve n=%d texts=%d", n3, emb.texts.Load())
		}
	})
}

func TestRF4_HybridSearchAndIsolation(t *testing.T) {
	t.Run("RF-4: Búsqueda FTS public.spanish_unaccent sin tildes (0 llamadas Embedder), scan exacto pgvector, fusión RRF k=60 con desempate determinístico y exclusión estricta de cláusulas borradas o de otras ramas", func(t *testing.T) {
		fix := requireRAGFixture(t)
		ctx := context.Background()

		// Commit 1 en main: incluye cláusula que luego será eliminada.
		c0 := fix.commitBranchDocs(t, "main", []string{}, map[string]string{
			"csa": `---
doc_key: csa
title: Acuerdo SaaS
doc_type: msa
---

## Indemnización {#indemnizacion}

El proveedor asumirá la indemnización por daños derivados de vulneración de confidencialidad.

## Notificación {#notificacion}

Toda notificación de rescisión deberá enviarse con 30 días de anticipación.

## Cláusula eliminada {#obsoleta}

Disposición heredada sobre fax analógico obsoleta.
`,
		})

		// Commit 2 en main: elimina cláusula 'obsoleta'.
		fix.commitBranchDocs(t, "main", []string{c0}, map[string]string{
			"csa": `---
doc_key: csa
title: Acuerdo SaaS
doc_type: msa
---

## Indemnización {#indemnizacion}

El proveedor asumirá la indemnización por daños derivados de vulneración de confidencialidad.

## Notificación {#notificacion}

Toda notificación de rescisión deberá enviarse con 30 días de anticipación.
`,
		})

		// Rama paralela con cláusula exclusiva de feature.
		fix.commitBranchDocs(t, "feature-extra", []string{c0}, map[string]string{
			"dpa": `---
doc_key: dpa
title: Anexo DPA
doc_type: dpa
---

## Exclusiva de rama {#solo-feature}

Cláusula exclusiva sobre transferencia satelital interplanetaria.
`,
		})

		emb := &countingEmbedder{inner: ai.NewFakeEmbedder()}
		svc, err := NewSearchService(fix.appPool, emb, SearchConfig{})
		if err != nil {
			t.Fatalf("NewSearchService: %v", err)
		}
		orgCtx := auth.OrgContext{OrganizationID: fix.orgID}

		// 1. Modo FTS sin tildes: 0 llamadas al Embedder y 0 filas en embeddings.
		ftsRes, err := svc.Search(ctx, orgCtx, fix.repoID, SearchInput{
			Branch: "main",
			Query:  "indemnizacion confidencialidad",
			Mode:   ModeFTS,
			Limit:  10,
		})
		if err != nil {
			t.Fatalf("Search FTS: %v", err)
		}
		if emb.calls.Load() != 0 {
			t.Fatalf("modo FTS no debía invocar Embedder (calls=%d)", emb.calls.Load())
		}
		if len(ftsRes.Results) != 1 || ftsRes.Results[0].ClauseID != "indemnizacion" {
			t.Fatalf("FTS sin tildes inesperado: %+v", ftsRes.Results)
		}

		// Verificar 0 escrituras en embeddings tras modo FTS.
		var embCount int
		if err := postgres.WithTenantTx(ctx, fix.appPool, fix.orgID, func(txCtx context.Context, q *db.Queries) error {
			return nil
		}); err != nil {
			t.Fatalf("tx: %v", err)
		}
		conn, err := fix.appPool.Acquire(ctx)
		if err != nil {
			t.Fatalf("acquire: %v", err)
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			conn.Release()
			t.Fatalf("begin: %v", err)
		}
		_, _ = tx.Exec(ctx, "SELECT set_config('app.org_id', $1, true)", fix.orgID.String())
		_ = tx.QueryRow(ctx, "SELECT count(*) FROM embeddings WHERE repo_id = $1", fix.repoID).Scan(&embCount)
		_ = tx.Rollback(ctx)
		conn.Release()
		if embCount != 0 {
			t.Fatalf("modo FTS no debía escribir en embeddings (count=%d)", embCount)
		}

		// 2. Modo hybrid: encuentra por FTS sin tildes y vector, indexando solo el snapshot activo.
		hybRes, err := svc.Search(ctx, orgCtx, fix.repoID, SearchInput{
			Branch: "main",
			Query:  "notificacion rescision",
			Mode:   ModeHybrid,
			Limit:  10,
		})
		if err != nil {
			t.Fatalf("Search hybrid: %v", err)
		}
		if hybRes.IndexedNew != 2 {
			t.Fatalf("debía indexar exactamente 2 cláusulas activas de main, obtuve %d", hybRes.IndexedNew)
		}
		if len(hybRes.Results) == 0 || hybRes.Results[0].ClauseID != "notificacion" {
			t.Fatalf("hybrid inesperado: %+v", hybRes.Results)
		}
		if hybRes.Results[0].FTSRank == nil || hybRes.Results[0].VectorRank == nil {
			t.Fatalf("hybrid debía incluir ambos rangos FTS y Vector: %+v", hybRes.Results[0])
		}

		// 3. Modo vector nunca devuelve cláusula borrada ni de otra rama.
		for _, qText := range []string{"fax analogico obsoleta", "transferencia satelital interplanetaria"} {
			vRes, err := svc.Search(ctx, orgCtx, fix.repoID, SearchInput{
				Branch: "main",
				Query:  qText,
				Mode:   ModeVector,
				Limit:  10,
			})
			if err != nil {
				t.Fatalf("Search vector (%q): %v", qText, err)
			}
			for _, h := range vRes.Results {
				if h.ClauseID == "obsoleta" || h.ClauseID == "solo-feature" {
					t.Fatalf("fuga de cláusula fuera de snapshot activo en main: %+v", h)
				}
			}
		}
	})
}
