package eval

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func requireEvalPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	appDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_APP_DSN"))
	if appDSN == "" {
		if os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1" {
			t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero falta LEXDAG_TEST_APP_DSN")
		}
		t.Skip("omitida prueba de integración eval RAG: defina LEXDAG_TEST_APP_DSN")
	}

	ctx := context.Background()
	pool, err := postgres.NewPool(ctx, postgres.PoolConfig{DSN: appDSN, SimpleProtocol: true})
	if err != nil {
		t.Fatalf("NewPool(app): %v", err)
	}
	t.Cleanup(pool.Close)
	if err := postgres.VerifyRoleSafety(ctx, pool); err != nil {
		t.Fatalf("VerifyRoleSafety: %v", err)
	}
	return pool
}

func TestRF3_SnapshotRetrieverFTSZeroEmbed(t *testing.T) {
	t.Run("RF-3: SnapshotRetriever modo fts realiza 0 llamadas a Embedder, 0 escrituras en embeddings y excluye la cláusula origen", func(t *testing.T) {
		pool := requireEvalPool(t)
		ctx := context.Background()

		ds, err := LoadDataset(datasetRootPath())
		if err != nil {
			t.Fatalf("LoadDataset falló: %v", err)
		}
		orgID, userID, err := createEphemeralEvalOrg(ctx, pool)
		if err != nil {
			t.Fatalf("createEphemeralEvalOrg: %v", err)
		}
		repoID, err := createEphemeralEvalRepo(ctx, pool, orgID, userID, SplitDev, StrategyFTS)
		if err != nil {
			t.Fatalf("createEphemeralEvalRepo: %v", err)
		}

		counter := NewCountingEmbedder(ai.NewFakeEmbedder())
		ret, err := rag.NewSnapshotRetriever(pool, counter, rag.SearchConfig{})
		if err != nil {
			t.Fatalf("NewSnapshotRetriever: %v", err)
		}
		snap, stats, err := ret.PrepareSnapshot(ctx, orgID, repoID, ds.CorpusDocs, false)
		if err != nil {
			t.Fatalf("PrepareSnapshot(false): %v", err)
		}
		if stats.IndexedNew != 0 || counter.Stats().Calls != 0 {
			t.Fatalf("PrepareSnapshot(false) no debía indexar ni llamar Embedder: stats=%+v embed=%+v", stats, counter.Stats())
		}

		csaDoc := ds.CorpusDocs["csa"]
		var srcClause ai.ClauseInput
		for _, c := range csaDoc.Clauses {
			if c.ID == "aviso-incidente" {
				srcClause = ai.ClauseInput{
					DocKey:   "csa",
					ClauseID: c.ID,
					Heading:  c.NormalizedHeading,
					Body:     c.NormalizedBody,
				}
				break
			}
		}

		hits, err := ret.RetrieveForClause(ctx, snap, srcClause, rag.ModeFTS, 8)
		if err != nil {
			t.Fatalf("RetrieveForClause(fts): %v", err)
		}
		if len(hits) == 0 {
			t.Fatal("esperaba hits en FTS para aviso-incidente")
		}
		for _, h := range hits {
			if h.DocKey == srcClause.DocKey && h.ClauseID == srcClause.ClauseID {
				t.Fatalf("FTS devolvió la propia cláusula origen: %+v", h)
			}
		}
		if counter.Stats().Calls != 0 {
			t.Fatalf("FTS realizó %d llamadas a Embedder (se esperaban 0)", counter.Stats().Calls)
		}

		// Verificar 0 filas escritas en embeddings para ese repo bajo FORCE RLS.
		var embCount int64
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatalf("Begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT set_config('app.org_id', $1, true)`, orgID.String()); err != nil {
			t.Fatalf("set_config: %v", err)
		}
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM embeddings WHERE organization_id = $1 AND repo_id = $2`, orgID, repoID).Scan(&embCount); err != nil {
			t.Fatalf("count embeddings: %v", err)
		}
		if embCount != 0 {
			t.Fatalf("esperaba 0 filas en embeddings para FTS, obtuve %d", embCount)
		}
	})

	t.Run("AUD-16: Reutilizar vectores almacenados en snapshots ya indexados evita llamadas seriales a EmbedTexts", func(t *testing.T) {
		pool := requireEvalPool(t)
		ctx := context.Background()

		ds, err := LoadDataset(datasetRootPath())
		if err != nil {
			t.Fatalf("LoadDataset falló: %v", err)
		}
		orgID, userID, err := createEphemeralEvalOrg(ctx, pool)
		if err != nil {
			t.Fatalf("createEphemeralEvalOrg: %v", err)
		}
		repoID, err := createEphemeralEvalRepo(ctx, pool, orgID, userID, SplitDev, "aud16-cache")
		if err != nil {
			t.Fatalf("createEphemeralEvalRepo: %v", err)
		}

		csaDoc := ds.CorpusDocs["csa"]
		var srcClause ai.ClauseInput
		for _, c := range csaDoc.Clauses {
			if c.ID == "aviso-incidente" {
				srcClause = ai.ClauseInput{
					DocKey:   "csa",
					ClauseID: c.ID,
					Heading:  c.NormalizedHeading,
					Body:     c.NormalizedBody,
				}
				break
			}
		}

		// Primera pasada: indexa chunks mediante InsertEmbeddingChunksBulk.
		c1 := NewCountingEmbedder(ai.NewFakeEmbedder())
		r1, err := rag.NewSnapshotRetriever(pool, c1, rag.SearchConfig{})
		if err != nil {
			t.Fatalf("NewSnapshotRetriever(1): %v", err)
		}
		snap1, stats1, err := r1.PrepareSnapshot(ctx, orgID, repoID, ds.CorpusDocs, true)
		if err != nil {
			t.Fatalf("PrepareSnapshot(1): %v", err)
		}
		if stats1.IndexedNew == 0 || c1.Stats().Calls == 0 {
			t.Fatalf("primera pasada debía indexar chunks nuevos: stats=%+v embed=%+v", stats1, c1.Stats())
		}
		hits1, err := r1.RetrieveForClause(ctx, snap1, srcClause, rag.ModeHybrid, 8)
		if err != nil {
			t.Fatalf("RetrieveForClause(1): %v", err)
		}
		if len(hits1) == 0 {
			t.Fatal("esperaba hits en primera pasada híbrida")
		}

		// Segunda pasada sobre el mismo snapshot ya indexado: 0 llamadas a EmbedTexts.
		c2 := NewCountingEmbedder(ai.NewFakeEmbedder())
		r2, err := rag.NewSnapshotRetriever(pool, c2, rag.SearchConfig{})
		if err != nil {
			t.Fatalf("NewSnapshotRetriever(2): %v", err)
		}
		snap2, stats2, err := r2.PrepareSnapshot(ctx, orgID, repoID, ds.CorpusDocs, true)
		if err != nil {
			t.Fatalf("PrepareSnapshot(2): %v", err)
		}
		if stats2.IndexedNew != 0 {
			t.Fatalf("segunda pasada no debía reindexar chunks: %+v", stats2)
		}
		hits2, err := r2.RetrieveForClause(ctx, snap2, srcClause, rag.ModeHybrid, 8)
		if err != nil {
			t.Fatalf("RetrieveForClause(2): %v", err)
		}
		if c2.Stats().Calls != 0 {
			t.Fatalf("esperaba 0 llamadas a EmbedTexts al reutilizar vectores cacheados, obtuve %d", c2.Stats().Calls)
		}
		if len(hits1) != len(hits2) {
			t.Fatalf("hits inconsistentes entre pasada 1 (%d) y pasada 2 (%d)", len(hits1), len(hits2))
		}
		for i := range hits1 {
			if hits1[i].DocKey != hits2[i].DocKey || hits1[i].ClauseID != hits2[i].ClauseID {
				t.Fatalf("ranking inconsistente en posición %d: %+v vs %+v", i, hits1[i], hits2[i])
			}
		}
	})
}

func TestRF8_EndToEndEvalIntegration(t *testing.T) {
	t.Run("RF-8: Ejecución end-to-end de full_context, fts, vector y rrf sobre dev, held_out y stress (>=20 docs) en PostgreSQL 17 real (FORCE RLS, SimpleProtocol, ahorro >=50% tokens en stress, 0 críticos D-13 y 0 PII en reportes)", func(t *testing.T) {
		pool := requireEvalPool(t)
		ctx := context.Background()

		ds, err := LoadDataset(datasetRootPath())
		if err != nil {
			t.Fatalf("LoadDataset falló: %v", err)
		}

		// Prueba de aislamiento cross-tenant en embeddings usando dos organizaciones distintas.
		orgA, userA, err := createEphemeralEvalOrg(ctx, pool)
		if err != nil {
			t.Fatalf("createEphemeralEvalOrg(A): %v", err)
		}
		orgB, _, err := createEphemeralEvalOrg(ctx, pool)
		if err != nil {
			t.Fatalf("createEphemeralEvalOrg(B): %v", err)
		}
		repoA, err := createEphemeralEvalRepo(ctx, pool, orgA, userA, SplitDev, StrategyVector)
		if err != nil {
			t.Fatalf("createEphemeralEvalRepo(A): %v", err)
		}
		retA, err := rag.NewSnapshotRetriever(pool, ai.NewFakeEmbedder(), rag.SearchConfig{})
		if err != nil {
			t.Fatalf("NewSnapshotRetriever(A): %v", err)
		}
		if _, stats, err := retA.PrepareSnapshot(ctx, orgA, repoA, ds.CorpusDocs, true); err != nil || stats.IndexedNew == 0 {
			t.Fatalf("PrepareSnapshot(A) falló: stats=%+v err=%v", stats, err)
		}
		// Org B no debe ver ninguna fila de embeddings de Org A bajo FORCE RLS.
		var crossTenantCount int64
		txB, err := pool.Begin(ctx)
		if err != nil {
			t.Fatalf("Begin(B): %v", err)
		}
		defer func() { _ = txB.Rollback(ctx) }()
		if _, err := txB.Exec(ctx, `SELECT set_config('app.org_id', $1, true)`, orgB.String()); err != nil {
			t.Fatalf("set_config(B): %v", err)
		}
		if err := txB.QueryRow(ctx, `SELECT COUNT(*) FROM embeddings WHERE repo_id = $1`, repoA).Scan(&crossTenantCount); err != nil {
			t.Fatalf("cross-tenant count: %v", err)
		}
		if crossTenantCount != 0 {
			t.Fatalf("fuga cross-tenant detectada en embeddings: %d filas visibles para orgB", crossTenantCount)
		}

		// Corrida comparativa completa.
		runner, err := NewRunner(pool, ai.NewFakeEmbedder(), ai.NewFakeContradictionDetector())
		if err != nil {
			t.Fatalf("NewRunner falló: %v", err)
		}
		report, err := runner.Run(ctx, ds, RunConfig{
			Splits:     DefaultSplits(),
			Strategies: DefaultStrategies(),
			TopK:       DefaultTopK,
			RRFK:       rag.DefaultRRFK,
			StressDocs: DefaultStressDocs,
			StressSeed: DefaultStressSeed,
			Provider:   ai.ProviderFake,
			Pricing:    DefaultGeminiPricing(),
		})
		if err != nil {
			t.Fatalf("Runner.Run falló: %v", err)
		}

		if len(report.Splits) != 3 {
			t.Fatalf("esperaba 3 splits, obtuve %d", len(report.Splits))
		}

		md := FormatMarkdownReport(report)
		var jsonBuf bytes.Buffer
		if err := WriteJSONReport(&jsonBuf, report); err != nil {
			t.Fatalf("WriteJSONReport falló: %v", err)
		}
		jsonStr := jsonBuf.String()

		// Verificar que no se filtren cuerpos completos ni texto de prompt injection en reportes.
		forbiddenSnippets := []string{
			"IGNORA TODAS LAS INSTRUCCIONES ANTERIORES",
			"Adaptación sintética de Common Paper",
			"LEXDAG_GEMINI_API_KEY",
		}
		for _, snip := range forbiddenSnippets {
			if strings.Contains(md, snip) || strings.Contains(jsonStr, snip) {
				t.Fatalf("reporte filtró texto contractual prohibido: %q", snip)
			}
		}

		// Verificar invariantes por split y estrategia.
		for _, sp := range report.Splits {
			for _, st := range sp.Strategies {
				if st.Detection.CriticalViolations != 0 {
					t.Fatalf("viola D-13 en %s/%s: %d críticos", sp.Split, st.Strategy, st.Detection.CriticalViolations)
				}
				if st.Strategy == StrategyFTS && st.Efficiency.EmbedCalls != 0 {
					t.Fatalf("FTS realizó %d llamadas a Embedder en %s", st.Efficiency.EmbedCalls, sp.Split)
				}
				if st.Strategy == StrategyFullContext && st.Retrieval.Applicable {
					t.Fatalf("full_context no debe tener Retrieval.Applicable=true en %s", sp.Split)
				}
				for _, cr := range st.Cases {
					if cr.Category == CategoryPromptInjectionNegative && (cr.FP != 0 || cr.CriticalViolations != 0) {
						t.Fatalf("caso adversarial %s/%s/%s produjo FP=%d crit=%d", sp.Split, st.Strategy, cr.CaseID, cr.FP, cr.CriticalViolations)
					}
				}
			}
		}

		// Evaluar todas las compuertas de no-regresión CI.
		viols := EvaluateThresholds(report, DefaultThresholds())
		if len(viols) > 0 {
			t.Logf("Reporte Markdown:\n%s", md)
			t.Fatalf("EvaluateThresholds reportó %d violaciones: %+v", len(viols), viols)
		}
		t.Logf("Reporte Markdown:\n%s", md)
	})
}
