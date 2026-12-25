package seed

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// DemoOrgSlug es el slug fijo de la organización demostrativa.
	DemoOrgSlug = "acme-legal-demo"
	// DemoOrgName es el nombre visible de la organización demostrativa.
	DemoOrgName = "Acme SaaS Legal (Demo)"
	// DemoRepoSlug es el slug del repositorio contractual demostrativo.
	DemoRepoSlug = "contratos-saas"
	// DemoRepoName es el nombre del repositorio contractual demostrativo.
	DemoRepoName = "Contratos SaaS (Demo CC BY 4.0)"
	// DemoDraftBranch es la rama de trabajo lista para PR en SPEC-10.
	DemoDraftBranch = "propuesta-sla-2026"

	// DemoOwnerEmail correo de la cuenta demo con rol owner.
	DemoOwnerEmail = "owner@demo.lexdag.local"
	// DemoApproverEmail correo de la cuenta demo con rol approver.
	DemoApproverEmail = "approver@demo.lexdag.local"
	// DemoEditorEmail correo de la cuenta demo con rol editor.
	DemoEditorEmail = "editor@demo.lexdag.local"

	// MinSeedPasswordLen longitud mínima exigida para LEXDAG_SEED_PASSWORD.
	MinSeedPasswordLen = 12

	demoEditorKeySeedLabel = "lexdag-demo-editor-key-v1"
	demoEditorKeyLabel     = "Clave demo editor (Ed25519)"
	demoClauseRefTitle     = "Referencia cláusula de servicio CSA (baseline C1)"
	demoAttachmentTitle    = "Resumen sintético de auditoría técnica SOC 2 (demo)"
	demoAttachmentRelPath  = "evidencias/resumen-auditoria-soc2-demo.txt"
	demoDraftSLARelPath    = "branches/propuesta-sla-2026/sla-cloud.md"
	demoRulesRelPath       = ".lexdag/rules.yaml"
)

var demoBaseDocs = []string{
	"csa-cloud.md",
	"sla-cloud.md",
	"dpa-cloud.md",
	"nda-mutuo.md",
}

// Config parametriza la ejecución idempotente del sembrado demostrativo.
type Config struct {
	DatasetDir   string
	SeedPassword string
	Clock        func() time.Time
}

// Deps agrupa las dependencias necesarias para sembrar PostgreSQL y MinIO/S3.
type Deps struct {
	Pool        *pgxpool.Pool
	BlobStore   blobs.BlobStore
	Hasher      *auth.PasswordHasher
	RepoSvc     *repo.Service
	EvidenceSvc *evidence.Service
	ServerKey   ed25519.PrivateKey
}

// Result resume los identificadores públicos sembrados (nunca secretos ni claves privadas).
type Result struct {
	OrganizationID   uuid.UUID `json:"organization_id"`
	OrganizationSlug string    `json:"organization_slug"`
	OwnerEmail       string    `json:"owner_email"`
	ApproverEmail    string    `json:"approver_email"`
	EditorEmail      string    `json:"editor_email"`
	EditorKeyID      string    `json:"editor_key_id"`
	RepoID           uuid.UUID `json:"repo_id"`
	RepoSlug         string    `json:"repo_slug"`
	GenesisCommit    string    `json:"genesis_commit_hash"`
	BaselineCommit   string    `json:"baseline_commit_hash"`
	DraftBranch      string    `json:"draft_branch"`
	DraftCommit      string    `json:"draft_commit_hash"`
	ClauseRefID      uuid.UUID `json:"clause_ref_evidence_id"`
	AttachmentID     uuid.UUID `json:"attachment_evidence_id"`
}

// DemoEditorKeyPair deriva de forma determinística la clave Ed25519 usada únicamente para el seed demo.
func DemoEditorKeyPair() dag.KeyPair {
	sum := sha256.Sum256([]byte(demoEditorKeySeedLabel))
	priv := ed25519.NewKeyFromSeed(sum[:])
	pub, _ := priv.Public().(ed25519.PublicKey)
	keyID, _ := dag.KeyID(pub)
	return dag.KeyPair{
		PrivateKey: priv,
		PublicKey:  pub,
		KeyID:      keyID,
	}
}

func newUUIDv7() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.New()
	}
	return id
}

func validateDatasetFile(datasetDir, relPath string) ([]byte, error) {
	full := filepath.Join(datasetDir, filepath.FromSlash(relPath))
	raw, err := os.ReadFile(full) // #nosec G304 -- ruta controlada bajo datasetDir local
	if err != nil {
		return nil, fmt.Errorf("seed: no se pudo leer %s: %w", relPath, err)
	}
	return raw, nil
}

// ValidateDataset verifica los documentos canónicos, FormatIDs idempotente, referencias cruzadas y reglas.
func ValidateDataset(datasetDir string) ([]*clause.Document, dag.RuleSet, string, error) {
	if strings.TrimSpace(datasetDir) == "" {
		return nil, dag.RuleSet{}, "", errors.New("seed: datasetDir vacío")
	}

	docs := make([]*clause.Document, 0, len(demoBaseDocs))
	seenKeys := make(map[string]struct{}, len(demoBaseDocs))
	for _, rel := range demoBaseDocs {
		raw, err := validateDatasetFile(datasetDir, rel)
		if err != nil {
			return nil, dag.RuleSet{}, "", err
		}
		norm := clause.Normalize(raw)
		doc, err := clause.ParseDocument(norm)
		if err != nil {
			return nil, dag.RuleSet{}, "", fmt.Errorf("seed: ParseDocument(%s) falló: %w", rel, err)
		}
		if _, dup := seenKeys[doc.Meta.DocKey]; dup {
			return nil, dag.RuleSet{}, "", fmt.Errorf("seed: doc_key duplicado %q", doc.Meta.DocKey)
		}
		seenKeys[doc.Meta.DocKey] = struct{}{}

		formatted, err := clause.FormatIDs(norm)
		if err != nil {
			return nil, dag.RuleSet{}, "", fmt.Errorf("seed: FormatIDs(%s) falló: %w", rel, err)
		}
		if string(formatted) != string(norm) {
			return nil, dag.RuleSet{}, "", fmt.Errorf("seed: %s no es idempotente respecto a FormatIDs", rel)
		}
		if refs := clause.CheckDanglingRefs(doc); len(refs) > 0 {
			return nil, dag.RuleSet{}, "", fmt.Errorf("seed: %s tiene referencias colgantes: %+v", rel, refs)
		}
		docs = append(docs, doc)
	}

	rawRules, err := validateDatasetFile(datasetDir, demoRulesRelPath)
	if err != nil {
		return nil, dag.RuleSet{}, "", err
	}
	normRules := string(clause.Normalize(rawRules))
	rs, err := dag.ParseRules([]byte(normRules))
	if err != nil {
		return nil, dag.RuleSet{}, "", fmt.Errorf("seed: ParseRules falló: %w", err)
	}

	docsMap := make(map[string]*clause.Document, len(docs))
	for _, doc := range docs {
		docsMap[doc.Meta.DocKey] = doc
	}
	if findings := dag.EvaluateRules(rs, docsMap); len(findings) > 0 {
		return nil, dag.RuleSet{}, "", fmt.Errorf("seed: reglas violadas en línea base: %+v", findings)
	}

	// Validar también la variante borrador de rama.
	draftRaw, err := validateDatasetFile(datasetDir, demoDraftSLARelPath)
	if err != nil {
		return nil, dag.RuleSet{}, "", err
	}
	draftNorm := clause.Normalize(draftRaw)
	draftDoc, err := clause.ParseDocument(draftNorm)
	if err != nil {
		return nil, dag.RuleSet{}, "", fmt.Errorf("seed: ParseDocument(%s) falló: %w", demoDraftSLARelPath, err)
	}
	draftFmt, err := clause.FormatIDs(draftNorm)
	if err != nil {
		return nil, dag.RuleSet{}, "", fmt.Errorf("seed: FormatIDs(%s) falló: %w", demoDraftSLARelPath, err)
	}
	if string(draftFmt) != string(draftNorm) {
		return nil, dag.RuleSet{}, "", fmt.Errorf("seed: %s no es idempotente respecto a FormatIDs", demoDraftSLARelPath)
	}
	if refs := clause.CheckDanglingRefs(draftDoc); len(refs) > 0 {
		return nil, dag.RuleSet{}, "", fmt.Errorf("seed: %s tiene referencias colgantes: %+v", demoDraftSLARelPath, refs)
	}

	return docs, rs, normRules, nil
}

// Run ejecuta el sembrado completo de forma estrictamente idempotente en PostgreSQL y BlobStore.
func Run(ctx context.Context, deps Deps, cfg Config) (Result, error) {
	if deps.Pool == nil || deps.BlobStore == nil || deps.Hasher == nil || deps.RepoSvc == nil || deps.EvidenceSvc == nil {
		return Result{}, errors.New("seed: dependencias obligatorias nulas")
	}
	if len(deps.ServerKey) != ed25519.PrivateKeySize {
		return Result{}, errors.New("seed: clave privada Ed25519 del servidor inválida")
	}
	if len(cfg.SeedPassword) < MinSeedPasswordLen {
		return Result{}, fmt.Errorf("seed: LEXDAG_SEED_PASSWORD debe tener al menos %d caracteres", MinSeedPasswordLen)
	}

	clock := cfg.Clock
	if clock == nil {
		clock = time.Now
	}
	now := func() time.Time { return clock().UTC().Truncate(time.Microsecond) }

	// 1. Validar íntegramente el dataset antes de tocar BD o S3.
	if _, _, _, err := ValidateDataset(cfg.DatasetDir); err != nil {
		return Result{}, err
	}

	// 2. Asegurar bucket S3/MinIO.
	if err := deps.BlobStore.EnsureBucket(ctx); err != nil {
		return Result{}, fmt.Errorf("seed: error al asegurar bucket S3: %w", err)
	}

	store := postgres.NewPreTenantStore(deps.Pool)

	// 3. Buscar o crear organización demo.
	org, err := store.GetOrganizationBySlug(ctx, DemoOrgSlug)
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			return Result{}, fmt.Errorf("seed: error al consultar organización demo: %w", err)
		}
		org, err = store.CreateOrganization(ctx, db.CreateOrganizationParams{
			ID:   newUUIDv7(),
			Slug: DemoOrgSlug,
			Name: DemoOrgName,
		})
		if err != nil {
			return Result{}, fmt.Errorf("seed: error al crear organización demo: %w", err)
		}
	}

	// 4. Buscar o crear usuarios demo y asegurar membresías.
	ensureUser := func(email, displayName string, role governance.Role) (db.User, error) {
		u, uErr := store.GetUserByEmail(ctx, email)
		if uErr != nil {
			if !errors.Is(uErr, postgres.ErrNotFound) {
				return db.User{}, fmt.Errorf("seed: error al consultar usuario %s: %w", email, uErr)
			}
			pwHash, hashErr := deps.Hasher.Hash(ctx, cfg.SeedPassword)
			if hashErr != nil {
				return db.User{}, fmt.Errorf("seed: error al hashear contraseña demo: %w", hashErr)
			}
			u, uErr = store.CreateUser(ctx, db.CreateUserParams{
				ID:           newUUIDv7(),
				Email:        &email,
				DisplayName:  displayName,
				PasswordHash: &pwHash,
				IsActive:     true,
			})
			if uErr != nil {
				return db.User{}, fmt.Errorf("seed: error al crear usuario %s: %w", email, uErr)
			}
		}
		if _, mErr := store.UpsertMembership(ctx, db.UpsertMembershipParams{
			OrganizationID: org.ID,
			UserID:         u.ID,
			Role:           string(role),
		}); mErr != nil {
			return db.User{}, fmt.Errorf("seed: error al asignar rol %s a %s: %w", role, email, mErr)
		}
		return u, nil
	}

	ownerUser, err := ensureUser(DemoOwnerEmail, "Propietaria Demo Legal", governance.RoleOwner)
	if err != nil {
		return Result{}, err
	}
	if _, err := ensureUser(DemoApproverEmail, "Aprobador Demo Legal", governance.RoleApprover); err != nil {
		return Result{}, err
	}
	editorUser, err := ensureUser(DemoEditorEmail, "Editor Demo Legal", governance.RoleEditor)
	if err != nil {
		return Result{}, err
	}

	makeOrgCtx := func(u db.User, role governance.Role) auth.OrgContext {
		return auth.OrgContext{
			Principal: auth.Principal{
				UserID:      u.ID,
				DisplayName: u.DisplayName,
				Method:      governance.AuthMethodSession,
			},
			OrganizationID:  org.ID,
			LiveRole:        role,
			EffectiveScopes: governance.EffectiveScopes(role, governance.AuthMethodSession, nil),
		}
	}
	ownerCtx := makeOrgCtx(ownerUser, governance.RoleOwner)
	editorCtx := makeOrgCtx(editorUser, governance.RoleEditor)

	// 5. Asegurar clave Ed25519 activa del editor demo.
	editorKP := DemoEditorKeyPair()
	if err := postgres.WithTenantTx(ctx, deps.Pool, org.ID, func(ctx context.Context, q *db.Queries) error {
		_, kErr := q.GetUserKeyByOrgAndKeyID(ctx, db.GetUserKeyByOrgAndKeyIDParams{
			OrganizationID: org.ID,
			KeyID:          editorKP.KeyID,
		})
		if kErr == nil {
			return nil
		}
		if !errors.Is(postgres.MapError(kErr), postgres.ErrNotFound) {
			return kErr
		}
		_, insErr := q.RegisterUserKey(ctx, db.RegisterUserKeyParams{
			ID:             newUUIDv7(),
			OrganizationID: org.ID,
			UserID:         editorUser.ID,
			KeyID:          editorKP.KeyID,
			PublicKey:      editorKP.PublicKey,
			Label:          demoEditorKeyLabel,
			CreatedAt:      pgtype.Timestamptz{Time: now(), Valid: true},
		})
		if insErr != nil {
			return insErr
		}
		uid := editorUser.ID
		_, auditErr := postgres.AppendAuditLog(ctx, q, org.ID, deps.ServerKey, now(), postgres.AuditInput{
			ActorType:    "user",
			ActorID:      &uid,
			Action:       "user_key.registered",
			ResourceType: "user_key",
			ResourceID:   editorKP.KeyID,
			Metadata: map[string]any{
				"key_id": editorKP.KeyID,
			},
		})
		return auditErr
	}); err != nil {
		return Result{}, fmt.Errorf("seed: error al asegurar clave de editor: %w", err)
	}

	// 6. Buscar o crear repositorio contratos-saas (con C0 y rama main protegida).
	var repoRow db.Repository
	err = postgres.WithTenantTx(ctx, deps.Pool, org.ID, func(ctx context.Context, q *db.Queries) error {
		var rErr error
		repoRow, rErr = q.GetRepositoryByOrgAndSlug(ctx, db.GetRepositoryByOrgAndSlugParams{
			OrganizationID: org.ID,
			Slug:           DemoRepoSlug,
		})
		return postgres.MapError(rErr)
	})
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			return Result{}, fmt.Errorf("seed: error al consultar repositorio demo: %w", err)
		}
		created, cErr := deps.RepoSvc.CreateRepository(ctx, ownerCtx, repo.CreateRepoInput{
			Slug:        DemoRepoSlug,
			Name:        DemoRepoName,
			Description: "Repositorio demostrativo con contratos SaaS adaptados bajo CC BY 4.0.",
		})
		if cErr != nil {
			return Result{}, fmt.Errorf("seed: error al crear repositorio demo: %w", cErr)
		}
		repoRow = db.Repository{
			ID:             created.ID,
			OrganizationID: created.OrganizationID,
			Slug:           created.Slug,
			Name:           created.Name,
			DefaultBranch:  created.DefaultBranch,
		}
	}

	// 7. Bootstrap seguro de C1 sobre main únicamente si main aún apunta a C0 (len(parent_hashes) == 0).
	mainBr, err := deps.RepoSvc.GetBranch(ctx, ownerCtx, repoRow.ID, "main")
	if err != nil {
		return Result{}, fmt.Errorf("seed: error al leer rama main: %w", err)
	}

	var genesisHash, baselineHash string
	var mainCommit db.Commit
	if err := postgres.WithTenantTx(ctx, deps.Pool, org.ID, func(ctx context.Context, q *db.Queries) error {
		var cErr error
		mainCommit, cErr = q.GetCommit(ctx, db.GetCommitParams{
			OrganizationID: org.ID,
			RepoID:         repoRow.ID,
			CommitHash:     mainBr.HeadCommitHash,
		})
		return postgres.MapError(cErr)
	}); err != nil {
		return Result{}, fmt.Errorf("seed: error al leer commit HEAD de main: %w", err)
	}

	if len(mainCommit.ParentHashes) == 0 {
		genesisHash = mainCommit.CommitHash
		c1Hash, bErr := bootstrapBaselineCommit(ctx, deps, org.ID, repoRow.ID, ownerUser.ID, genesisHash, cfg.DatasetDir, now())
		if bErr != nil {
			return Result{}, bErr
		}
		baselineHash = c1Hash
	} else {
		baselineHash = mainCommit.CommitHash
		genesisHash = mainCommit.ParentHashes[0]
	}

	// 8. Crear rama de trabajo propuesta-sla-2026 y commit C2 firmado por editor si aún apunta a C1.
	draftBr, err := deps.RepoSvc.GetBranch(ctx, editorCtx, repoRow.ID, DemoDraftBranch)
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			var repoErr *repo.Error
			if !errors.As(err, &repoErr) || repoErr.Status != 404 {
				return Result{}, fmt.Errorf("seed: error al consultar rama %s: %w", DemoDraftBranch, err)
			}
		}
		draftBr, err = deps.RepoSvc.CreateBranch(ctx, editorCtx, repoRow.ID, repo.CreateBranchInput{
			Name:       DemoDraftBranch,
			FromBranch: "main",
		})
		if err != nil {
			return Result{}, fmt.Errorf("seed: error al crear rama %s: %w", DemoDraftBranch, err)
		}
	}

	draftCommitHash := draftBr.HeadCommitHash
	if draftBr.HeadCommitHash == baselineHash {
		c2Hash, dErr := createSignedDraftCommit(ctx, deps, editorCtx, repoRow.ID, editorKP, cfg.DatasetDir, now())
		if dErr != nil {
			return Result{}, dErr
		}
		draftCommitHash = c2Hash
	}

	// 9. Asegurar 2 evidencias trazables (clause_ref sobre C1 + attachment en MinIO).
	existingEv, err := deps.EvidenceSvc.List(ctx, editorCtx, repoRow.ID, evidence.ListFilter{Limit: 100})
	if err != nil {
		return Result{}, fmt.Errorf("seed: error al listar evidencias existentes: %w", err)
	}

	var clauseRefID, attachmentID uuid.UUID
	for _, ev := range existingEv {
		if ev.Kind == evidence.KindClauseRef && ev.Title == demoClauseRefTitle {
			clauseRefID = ev.ID
		}
		if ev.Kind == evidence.KindAttachment && ev.Title == demoAttachmentTitle {
			attachmentID = ev.ID
		}
	}

	if clauseRefID == uuid.Nil {
		createdRef, rErr := deps.EvidenceSvc.CreateClauseRef(ctx, editorCtx, repoRow.ID, evidence.CreateClauseRefInput{
			Title:         demoClauseRefTitle,
			Description:   "Cláusula base de prestación del Servicio en la Nube citada en el entorno demostrativo.",
			RefCommitHash: baselineHash,
			RefDocKey:     "csa-cloud",
			RefClauseID:   "servicio",
		})
		if rErr != nil {
			return Result{}, fmt.Errorf("seed: error al crear evidencia clause_ref: %w", rErr)
		}
		clauseRefID = createdRef.ID
	}

	if attachmentID == uuid.Nil {
		attPath := filepath.Join(cfg.DatasetDir, filepath.FromSlash(demoAttachmentRelPath))
		f, openErr := os.Open(attPath) // #nosec G304 -- ruta controlada bajo cfg.DatasetDir
		if openErr != nil {
			return Result{}, fmt.Errorf("seed: no se pudo abrir adjunto demo: %w", openErr)
		}
		createdAtt, aErr := deps.EvidenceSvc.CreateFileEvidence(ctx, editorCtx, repoRow.ID, evidence.CreateFileEvidenceInput{
			Kind:                evidence.KindAttachment,
			Title:               demoAttachmentTitle,
			Description:         "Evidencia técnica sintética en texto plano sin PII para demostración local.",
			Filename:            filepath.Base(demoAttachmentRelPath),
			DeclaredContentType: "text/plain",
			Body:                f,
		})
		_ = f.Close()
		if aErr != nil {
			return Result{}, fmt.Errorf("seed: error al crear evidencia attachment: %w", aErr)
		}
		attachmentID = createdAtt.ID
	}

	return Result{
		OrganizationID:   org.ID,
		OrganizationSlug: org.Slug,
		OwnerEmail:       DemoOwnerEmail,
		ApproverEmail:    DemoApproverEmail,
		EditorEmail:      DemoEditorEmail,
		EditorKeyID:      editorKP.KeyID,
		RepoID:           repoRow.ID,
		RepoSlug:         repoRow.Slug,
		GenesisCommit:    genesisHash,
		BaselineCommit:   baselineHash,
		DraftBranch:      DemoDraftBranch,
		DraftCommit:      draftCommitHash,
		ClauseRefID:      clauseRefID,
		AttachmentID:     attachmentID,
	}, nil
}

type preparedDoc struct {
	docKey       string
	title        string
	docType      string
	docTreeHash  string
	preambleHash string
	rawMarkdown  string
	termsJSON    string
	clausesJSON  string
}

func bootstrapBaselineCommit(
	ctx context.Context,
	deps Deps,
	orgID, repoID, ownerID uuid.UUID,
	genesisHash, datasetDir string,
	ts time.Time,
) (string, error) {
	docs := make([]preparedDoc, 0, len(demoBaseDocs))
	entries := make([]dag.TreeEntry, 0, len(demoBaseDocs))

	for _, rel := range demoBaseDocs {
		raw, err := validateDatasetFile(datasetDir, rel)
		if err != nil {
			return "", err
		}
		norm := clause.Normalize(raw)
		parsed, err := clause.ParseDocument(norm)
		if err != nil {
			return "", err
		}
		res, err := dag.HashDocV1(parsed)
		if err != nil {
			return "", err
		}

		termsMap := make(map[string]repo.TermSnapshot, len(res.Terms))
		for k, t := range res.Terms {
			termsMap[k] = repo.TermSnapshot{
				Dimension:      string(t.Dimension),
				Currency:       t.Currency,
				CanonicalUnit:  t.CanonicalUnit,
				CanonicalValue: t.CanonicalValue,
			}
		}
		clauses := make([]repo.ClauseSnapshot, 0, len(parsed.Clauses))
		for _, c := range parsed.Clauses {
			links := c.Links
			if links == nil {
				links = []string{}
			}
			clauses = append(clauses, repo.ClauseSnapshot{
				ID:                c.ID,
				Level:             c.Level,
				ParentID:          c.ParentID,
				Position:          c.Position,
				RawHeading:        c.RawHeading,
				NormalizedHeading: c.NormalizedHeading,
				NormalizedBody:    c.NormalizedBody,
				ClauseHash:        res.ClauseHashes[c.ID],
				Links:             links,
			})
		}
		tb, err := json.Marshal(termsMap)
		if err != nil {
			return "", err
		}
		cb, err := json.Marshal(clauses)
		if err != nil {
			return "", err
		}

		docs = append(docs, preparedDoc{
			docKey:       parsed.Meta.DocKey,
			title:        parsed.Meta.Title,
			docType:      parsed.Meta.DocType,
			docTreeHash:  res.DocTreeHash,
			preambleHash: res.PreambleHash,
			rawMarkdown:  string(norm),
			termsJSON:    string(tb),
			clausesJSON:  string(cb),
		})
		entries = append(entries, dag.TreeEntry{
			DocKey:      parsed.Meta.DocKey,
			DocTreeHash: res.DocTreeHash,
		})
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].docKey < docs[j].docKey })

	rawRules, err := validateDatasetFile(datasetDir, demoRulesRelPath)
	if err != nil {
		return "", err
	}
	normRules := string(clause.Normalize(rawRules))
	rs, err := dag.ParseRules([]byte(normRules))
	if err != nil {
		return "", err
	}
	rulesHash := dag.HashRulesV1(rs)

	repoTreeHash, err := dag.HashTreeV1(entries, rulesHash)
	if err != nil {
		return "", err
	}

	authoredAt := ts.Format(time.RFC3339Nano)
	signed, err := dag.SignCommit(dag.CommitPayload{
		Version:             dag.HashVersionV1,
		RepoTreeHash:        repoTreeHash,
		ParentHashes:        []string{genesisHash},
		AuthorID:            ownerID.String(),
		TimestampRFC3339UTC: authoredAt,
		Message:             "Línea base contractual demostrativa (CC BY 4.0)",
	}, deps.ServerKey)
	if err != nil {
		return "", err
	}

	serverKeyID := signed.KeyID
	err = postgres.WithTenantTx(ctx, deps.Pool, orgID, func(ctx context.Context, q *db.Queries) error {
		if _, cErr := q.InsertCommit(ctx, db.InsertCommitParams{
			OrganizationID:      orgID,
			RepoID:              repoID,
			CommitHash:          signed.CommitHash,
			Version:             dag.HashVersionV1,
			RepoTreeHash:        repoTreeHash,
			ParentHashes:        []string{genesisHash},
			AuthorID:            ownerID,
			AuthoredAtRfc3339:   authoredAt,
			ServerReceivedAt:    pgtype.Timestamptz{Time: ts, Valid: true},
			Message:             "Línea base contractual demostrativa (CC BY 4.0)",
			GateAttestationHash: "",
			RulesYaml:           &normRules,
			RulesHash:           rulesHash,
			SignerType:          "server",
			UserKeyID:           nil,
			ServerKeyID:         &serverKeyID,
			SignatureHex:        signed.SignatureHex,
		}); cErr != nil {
			return cErr
		}
		for _, d := range docs {
			if _, dErr := q.InsertCommitDocument(ctx, db.InsertCommitDocumentParams{
				OrganizationID: orgID,
				RepoID:         repoID,
				CommitHash:     signed.CommitHash,
				DocKey:         d.docKey,
				Title:          d.title,
				DocType:        d.docType,
				DocTreeHash:    d.docTreeHash,
				PreambleHash:   d.preambleHash,
				RawMarkdown:    d.rawMarkdown,
				TermsJson:      d.termsJSON,
				ClausesJson:    d.clausesJSON,
			}); dErr != nil {
				return dErr
			}
		}
		if _, casErr := q.BootstrapProtectedMainHeadCAS(ctx, db.BootstrapProtectedMainHeadCASParams{
			NewHeadCommitHash:   signed.CommitHash,
			UpdatedAt:           pgtype.Timestamptz{Time: ts, Valid: true},
			OrganizationID:      orgID,
			RepoID:              repoID,
			ExpectedGenesisHash: genesisHash,
		}); casErr != nil {
			return casErr
		}
		actorID := ownerID
		_, auditErr := postgres.AppendAuditLog(ctx, q, orgID, deps.ServerKey, ts, postgres.AuditInput{
			ActorType:    "user",
			ActorID:      &actorID,
			Action:       "commit.created",
			ResourceType: "commit",
			ResourceID:   signed.CommitHash,
			Metadata: map[string]any{
				"repo_id":     repoID.String(),
				"branch":      "main",
				"commit_hash": signed.CommitHash,
				"signer_type": "server",
			},
		})
		return auditErr
	})
	if err != nil {
		return "", fmt.Errorf("seed: error al crear commit línea base C1: %w", err)
	}
	return signed.CommitHash, nil
}

func createSignedDraftCommit(
	ctx context.Context,
	deps Deps,
	editorCtx auth.OrgContext,
	repoID uuid.UUID,
	editorKP dag.KeyPair,
	datasetDir string,
	ts time.Time,
) (string, error) {
	manifest, err := deps.RepoSvc.GetBranchTree(ctx, editorCtx, repoID, DemoDraftBranch)
	if err != nil {
		return "", fmt.Errorf("seed: error al obtener tree manifest de %s: %w", DemoDraftBranch, err)
	}
	draftRaw, err := validateDatasetFile(datasetDir, demoDraftSLARelPath)
	if err != nil {
		return "", err
	}
	draftNorm := clause.Normalize(draftRaw)
	draftDoc, err := clause.ParseDocument(draftNorm)
	if err != nil {
		return "", err
	}
	draftHashRes, err := dag.HashDocV1(draftDoc)
	if err != nil {
		return "", err
	}

	entries := make([]dag.TreeEntry, 0, len(manifest.Documents))
	replaced := false
	for _, d := range manifest.Documents {
		if d.DocKey == draftDoc.Meta.DocKey {
			entries = append(entries, dag.TreeEntry{DocKey: d.DocKey, DocTreeHash: draftHashRes.DocTreeHash})
			replaced = true
		} else {
			entries = append(entries, dag.TreeEntry{DocKey: d.DocKey, DocTreeHash: d.DocTreeHash})
		}
	}
	if !replaced {
		entries = append(entries, dag.TreeEntry{DocKey: draftDoc.Meta.DocKey, DocTreeHash: draftHashRes.DocTreeHash})
	}
	newTreeHash, err := dag.HashTreeV1(entries, manifest.RulesHash)
	if err != nil {
		return "", err
	}

	const msg = "Propuesta SLA 2026: ampliar ventana de créditos y porcentajes Nivel 1-2"
	authoredAt := ts.Format(time.RFC3339Nano)
	signed, err := dag.SignCommit(dag.CommitPayload{
		Version:             dag.HashVersionV1,
		RepoTreeHash:        newTreeHash,
		ParentHashes:        []string{manifest.HeadCommitHash},
		AuthorID:            editorCtx.Principal.UserID.String(),
		TimestampRFC3339UTC: authoredAt,
		Message:             msg,
	}, editorKP.PrivateKey)
	if err != nil {
		return "", err
	}

	detail, err := deps.RepoSvc.CreateCommit(ctx, editorCtx, repoID, DemoDraftBranch, repo.CreateCommitInput{
		ExpectedParentHash: manifest.HeadCommitHash,
		Message:            msg,
		Documents:          []repo.CommitDocumentInput{{Markdown: string(draftNorm)}},
		Signature: &repo.CommitSignatureInput{
			Version:             signed.Payload.Version,
			RepoTreeHash:        signed.Payload.RepoTreeHash,
			CommitHash:          signed.CommitHash,
			TimestampRFC3339UTC: signed.Payload.TimestampRFC3339UTC,
			KeyID:               signed.KeyID,
			SignatureHex:        signed.SignatureHex,
		},
	})
	if err != nil {
		return "", fmt.Errorf("seed: error al crear commit borrador C2: %w", err)
	}
	return detail.CommitHash, nil
}
