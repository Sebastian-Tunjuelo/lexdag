package repo

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	maxDocumentsPerCommit    = 50
	maxCommitMessageLength   = 500
	defaultCommitListLimit   = 50
	maxCommitListLimit       = 100
	auditActionCommitCreated = "commit.created"
)

// TreeDocumentMeta representa una entrada ligera de documento en el tree manifest.
type TreeDocumentMeta struct {
	DocKey       string `json:"doc_key"`
	Title        string `json:"title"`
	DocType      string `json:"doc_type"`
	DocTreeHash  string `json:"doc_tree_hash"`
	PreambleHash string `json:"preamble_hash"`
}

// TreeManifest contiene el estado mínimo del árbol en HEAD para firmar commits remotos sin copia local.
type TreeManifest struct {
	RepoID         uuid.UUID          `json:"repo_id"`
	Branch         string             `json:"branch"`
	IsProtected    bool               `json:"is_protected"`
	HeadCommitHash string             `json:"head_commit_hash"`
	RepoTreeHash   string             `json:"repo_tree_hash"`
	RulesHash      string             `json:"rules_hash"`
	HasRules       bool               `json:"has_rules"`
	Documents      []TreeDocumentMeta `json:"documents"`
}

// TermSnapshot representa un término canónico normalizado en respuestas JSON.
type TermSnapshot struct {
	Dimension      string `json:"dimension"`
	Currency       string `json:"currency,omitempty"`
	CanonicalUnit  string `json:"canonical_unit"`
	CanonicalValue string `json:"canonical_value"`
}

// ClauseSnapshot representa una cláusula normalizada y su hash dentro de un documento.
type ClauseSnapshot struct {
	ID                string   `json:"id"`
	Level             int      `json:"level"`
	ParentID          string   `json:"parent_id,omitempty"`
	Position          int      `json:"position"`
	RawHeading        string   `json:"raw_heading"`
	NormalizedHeading string   `json:"normalized_heading"`
	NormalizedBody    string   `json:"normalized_body"`
	ClauseHash        string   `json:"clause_hash"`
	Links             []string `json:"links"`
}

// DocumentSnapshot representa un documento completo en una confirmación o rama.
type DocumentSnapshot struct {
	CommitHash   string                  `json:"commit_hash"`
	DocKey       string                  `json:"doc_key"`
	Title        string                  `json:"title"`
	DocType      string                  `json:"doc_type"`
	DocTreeHash  string                  `json:"doc_tree_hash"`
	PreambleHash string                  `json:"preamble_hash"`
	RawMarkdown  string                  `json:"raw_markdown"`
	Terms        map[string]TermSnapshot `json:"terms"`
	Clauses      []ClauseSnapshot        `json:"clauses"`
}

// RuleRefSnapshot representa una referencia a término en una regla interdocumento.
type RuleRefSnapshot struct {
	DocKey string `json:"doc_key"`
	Term   string `json:"term"`
}

// RuleSnapshot representa una regla interdocumento validada.
type RuleSnapshot struct {
	ID      string          `json:"id"`
	Left    RuleRefSnapshot `json:"left"`
	Op      string          `json:"op"`
	Right   RuleRefSnapshot `json:"right"`
	Message string          `json:"message"`
}

// RulesSnapshot expone el archivo .lexdag/rules.yaml vigente en HEAD.
type RulesSnapshot struct {
	CommitHash string         `json:"commit_hash"`
	RulesYAML  string         `json:"rules_yaml"`
	RulesHash  string         `json:"rules_hash"`
	Rules      []RuleSnapshot `json:"rules"`
}

// CommitDocumentInput contiene un documento Markdown canónico enviado en POST .../commits.
type CommitDocumentInput struct {
	Markdown string `json:"markdown"`
}

// CommitSignatureInput transporta la firma Ed25519 calculada por el cliente sobre el tree manifest.
type CommitSignatureInput struct {
	Version             string `json:"version"`
	RepoTreeHash        string `json:"repo_tree_hash"`
	CommitHash          string `json:"commit_hash"`
	TimestampRFC3339UTC string `json:"timestamp_rfc3339_utc"`
	KeyID               string `json:"key_id"`
	SignatureHex        string `json:"signature_hex"`
}

// CreateCommitInput agrupa la carga útil para confirmar cambios sobre una rama no protegida.
type CreateCommitInput struct {
	ExpectedParentHash string
	Message            string
	Documents          []CommitDocumentInput
	DeletedDocKeys     []string
	RulesYAML          *string
	DeleteRules        bool
	Signature          *CommitSignatureInput
}

// CommitSummary resume los metadatos de una confirmación en listados de historial.
type CommitSummary struct {
	CommitHash          string    `json:"commit_hash"`
	Version             string    `json:"version"`
	RepoTreeHash        string    `json:"repo_tree_hash"`
	ParentHashes        []string  `json:"parent_hashes"`
	AuthorID            uuid.UUID `json:"author_id"`
	AuthoredAtRFC3339   string    `json:"authored_at_rfc3339"`
	ServerReceivedAt    time.Time `json:"server_received_at"`
	Message             string    `json:"message"`
	GateAttestationHash string    `json:"gate_attestation_hash,omitempty"`
	RulesHash           string    `json:"rules_hash,omitempty"`
	SignerType          string    `json:"signer_type"`
	SignerKeyID         string    `json:"signer_key_id"`
	SignatureHex        string    `json:"signature_hex"`
}

// CommitDetail añade el manifiesto de documentos a CommitSummary.
type CommitDetail struct {
	CommitSummary
	Documents []TreeDocumentMeta `json:"documents"`
}

// ListCommitsFilter controla el filtrado de historial de confirmaciones.
type ListCommitsFilter struct {
	Branch string
	Limit  int
}

// CommitVerifyReport contiene el resultado de verificación criptográfica histórica de un commit.
type CommitVerifyReport struct {
	Valid             bool      `json:"valid"`
	CommitHash        string    `json:"commit_hash"`
	RepoTreeHash      string    `json:"repo_tree_hash"`
	SignerType        string    `json:"signer_type"`
	SignerKeyID       string    `json:"signer_key_id"`
	KeyRevoked        bool      `json:"key_revoked"`
	ServerReceivedAt  time.Time `json:"server_received_at"`
	DocumentsVerified int       `json:"documents_verified"`
	FailureCode       string    `json:"failure_code,omitempty"`
	FailureDetail     string    `json:"failure_detail,omitempty"`
}

type preparedDocument struct {
	docKey       string
	title        string
	docType      string
	docTreeHash  string
	preambleHash string
	rawMarkdown  string
	termsJSON    string
	clausesJSON  string
}

func signerKeyIDFromCommit(c db.Commit) string {
	if c.SignerType == "user" && c.UserKeyID != nil {
		return *c.UserKeyID
	}
	if c.ServerKeyID != nil {
		return *c.ServerKeyID
	}
	return ""
}

func mapCommitSummary(c db.Commit) CommitSummary {
	parents := c.ParentHashes
	if parents == nil {
		parents = []string{}
	}
	return CommitSummary{
		CommitHash:          c.CommitHash,
		Version:             c.Version,
		RepoTreeHash:        c.RepoTreeHash,
		ParentHashes:        parents,
		AuthorID:            c.AuthorID,
		AuthoredAtRFC3339:   c.AuthoredAtRfc3339,
		ServerReceivedAt:    c.ServerReceivedAt.Time.UTC(),
		Message:             c.Message,
		GateAttestationHash: c.GateAttestationHash,
		RulesHash:           c.RulesHash,
		SignerType:          c.SignerType,
		SignerKeyID:         signerKeyIDFromCommit(c),
		SignatureHex:        c.SignatureHex,
	}
}

func mapDocMetaSlice(rows []db.ListCommitDocumentsMetaRow) []TreeDocumentMeta {
	items := make([]TreeDocumentMeta, 0, len(rows))
	for _, r := range rows {
		items = append(items, TreeDocumentMeta{
			DocKey:       r.DocKey,
			Title:        r.Title,
			DocType:      r.DocType,
			DocTreeHash:  r.DocTreeHash,
			PreambleHash: r.PreambleHash,
		})
	}
	return items
}

func serializeDocumentSnapshots(doc *clause.Document, res dag.DocHashResult) (termsJSON, clausesJSON string, err error) {
	termsMap := make(map[string]TermSnapshot, len(res.Terms))
	for k, t := range res.Terms {
		termsMap[k] = TermSnapshot{
			Dimension:      string(t.Dimension),
			Currency:       t.Currency,
			CanonicalUnit:  t.CanonicalUnit,
			CanonicalValue: t.CanonicalValue,
		}
	}
	clauses := make([]ClauseSnapshot, 0, len(doc.Clauses))
	for _, c := range doc.Clauses {
		links := c.Links
		if links == nil {
			links = []string{}
		}
		clauses = append(clauses, ClauseSnapshot{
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
		return "", "", fmt.Errorf("repo: error al serializar terms_json: %w", err)
	}
	cb, err := json.Marshal(clauses)
	if err != nil {
		return "", "", fmt.Errorf("repo: error al serializar clauses_json: %w", err)
	}
	return string(tb), string(cb), nil
}

func parseAndPrepareDocument(raw string) (preparedDocument, error) {
	rawBytes := []byte(raw)
	normBytes := clause.Normalize(rawBytes)
	doc, err := clause.ParseDocument(normBytes)
	if err != nil {
		return preparedDocument{}, mapParseError(err)
	}
	res, err := dag.HashDocV1(doc)
	if err != nil {
		return preparedDocument{}, mapParseError(err)
	}
	termsJSON, clausesJSON, err := serializeDocumentSnapshots(doc, res)
	if err != nil {
		return preparedDocument{}, err
	}
	return preparedDocument{
		docKey:       doc.Meta.DocKey,
		title:        doc.Meta.Title,
		docType:      doc.Meta.DocType,
		docTreeHash:  res.DocTreeHash,
		preambleHash: res.PreambleHash,
		rawMarkdown:  string(normBytes),
		termsJSON:    termsJSON,
		clausesJSON:  clausesJSON,
	}, nil
}

// GetBranchTree devuelve el tree manifest liviano del HEAD vigente de una rama.
func (s *Service) GetBranchTree(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, branch string) (TreeManifest, error) {
	var manifest TreeManifest
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		br, brErr := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           branch,
		})
		if brErr != nil {
			return postgres.MapError(brErr)
		}
		commit, cErr := q.GetCommit(ctx, db.GetCommitParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     br.HeadCommitHash,
		})
		if cErr != nil {
			return postgres.MapError(cErr)
		}
		docs, dErr := q.ListCommitDocumentsMeta(ctx, db.ListCommitDocumentsMetaParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     br.HeadCommitHash,
		})
		if dErr != nil {
			return dErr
		}
		manifest = TreeManifest{
			RepoID:         repoID,
			Branch:         br.Name,
			IsProtected:    br.IsProtected,
			HeadCommitHash: br.HeadCommitHash,
			RepoTreeHash:   commit.RepoTreeHash,
			RulesHash:      commit.RulesHash,
			HasRules:       commit.RulesYaml != nil,
			Documents:      mapDocMetaSlice(docs),
		}
		return nil
	})
	if err != nil {
		return TreeManifest{}, err
	}
	return manifest, nil
}

// GetBranchDocument obtiene un documento completo desde el HEAD de una rama.
func (s *Service) GetBranchDocument(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, branch, docKey string) (DocumentSnapshot, error) {
	var snap DocumentSnapshot
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		br, brErr := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           branch,
		})
		if brErr != nil {
			return postgres.MapError(brErr)
		}
		docRow, dErr := q.GetCommitDocument(ctx, db.GetCommitDocumentParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     br.HeadCommitHash,
			DocKey:         docKey,
		})
		if dErr != nil {
			return postgres.MapError(dErr)
		}

		terms := make(map[string]TermSnapshot)
		if err := json.Unmarshal(docRow.TermsJson, &terms); err != nil {
			return fmt.Errorf("repo: error al decodificar terms_json: %w", err)
		}
		clauses := []ClauseSnapshot{}
		if err := json.Unmarshal(docRow.ClausesJson, &clauses); err != nil {
			return fmt.Errorf("repo: error al decodificar clauses_json: %w", err)
		}
		snap = DocumentSnapshot{
			CommitHash:   docRow.CommitHash,
			DocKey:       docRow.DocKey,
			Title:        docRow.Title,
			DocType:      docRow.DocType,
			DocTreeHash:  docRow.DocTreeHash,
			PreambleHash: docRow.PreambleHash,
			RawMarkdown:  docRow.RawMarkdown,
			Terms:        terms,
			Clauses:      clauses,
		}
		return nil
	})
	if err != nil {
		return DocumentSnapshot{}, err
	}
	return snap, nil
}

// GetBranchRules obtiene el archivo .lexdag/rules.yaml vigente en el HEAD de una rama.
func (s *Service) GetBranchRules(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, branch string) (RulesSnapshot, error) {
	var snap RulesSnapshot
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		br, brErr := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           branch,
		})
		if brErr != nil {
			return postgres.MapError(brErr)
		}
		commit, cErr := q.GetCommit(ctx, db.GetCommitParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     br.HeadCommitHash,
		})
		if cErr != nil {
			return postgres.MapError(cErr)
		}
		if commit.RulesYaml == nil {
			return errNotFound("el repositorio no tiene .lexdag/rules.yaml en esta rama")
		}
		rs, parseErr := dag.ParseRules([]byte(*commit.RulesYaml))
		if parseErr != nil {
			return mapParseError(parseErr)
		}
		rules := make([]RuleSnapshot, 0, len(rs.Rules))
		for _, r := range rs.Rules {
			rules = append(rules, RuleSnapshot{
				ID:      r.ID,
				Left:    RuleRefSnapshot{DocKey: r.Left.DocKey, Term: r.Left.Term},
				Op:      r.Op,
				Right:   RuleRefSnapshot{DocKey: r.Right.DocKey, Term: r.Right.Term},
				Message: r.Message,
			})
		}
		snap = RulesSnapshot{
			CommitHash: commit.CommitHash,
			RulesYAML:  *commit.RulesYaml,
			RulesHash:  commit.RulesHash,
			Rules:      rules,
		}
		return nil
	})
	if err != nil {
		return RulesSnapshot{}, err
	}
	return snap, nil
}

// CreateCommit recomputa hashes canónicos fuera de TX, verifica firma Ed25519 (autor o servidor),
// bloquea ramas protegidas, aplica CAS sobre branches.head_commit_hash y audita commit.created.
func (s *Service) CreateCommit(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, branch string, in CreateCommitInput) (CommitDetail, error) {
	expectedParent := strings.ToLower(strings.TrimSpace(in.ExpectedParentHash))
	if !hex64Re.MatchString(expectedParent) {
		return CommitDetail{}, errValidation("expected_parent_hash debe ser un hash SHA-256 hexadecimal en minúsculas")
	}
	msg := strings.TrimSpace(in.Message)
	if msg == "" || len([]rune(msg)) > maxCommitMessageLength {
		return CommitDetail{}, errValidation("el mensaje de confirmación debe tener entre 1 y 500 caracteres")
	}
	if len(in.Documents) > maxDocumentsPerCommit {
		return CommitDetail{}, errValidation(fmt.Sprintf("se admite un máximo de %d documentos por confirmación", maxDocumentsPerCommit))
	}
	if in.RulesYAML != nil && in.DeleteRules {
		return CommitDetail{}, errValidation("rules_yaml y delete_rules son mutuamente excluyentes")
	}
	if len(in.Documents) == 0 && len(in.DeletedDocKeys) == 0 && in.RulesYAML == nil && !in.DeleteRules {
		return CommitDetail{}, errValidation("la confirmación debe incluir al menos un cambio en documentos o reglas")
	}

	// Validar formato de signature tempranamente si fue suministrada.
	if in.Signature != nil {
		sigKeyID := strings.ToLower(strings.TrimSpace(in.Signature.KeyID))
		if !hex64Re.MatchString(sigKeyID) {
			return CommitDetail{}, errInvalidSignature("signature.key_id debe ser un identificador SHA-256 hexadecimal de 64 caracteres")
		}
	}

	// Paso 1: Lectura breve del estado padre y clave de autor (si aplica).
	var parentCommit db.Commit
	var parentDocs []db.CommitDocument
	var userKeyRow db.UserKey
	hasUserKey := false

	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		br, brErr := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           branch,
		})
		if brErr != nil {
			return postgres.MapError(brErr)
		}
		if br.IsProtected {
			return errProtectedBranch("no está permitido confirmar cambios directamente sobre una rama protegida")
		}
		if br.HeadCommitHash != expectedParent {
			return errNonFastForward("expected_parent_hash no coincide con el HEAD vigente de la rama")
		}

		var cErr error
		parentCommit, cErr = q.GetCommit(ctx, db.GetCommitParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     expectedParent,
		})
		if cErr != nil {
			return postgres.MapError(cErr)
		}
		var dErr error
		parentDocs, dErr = q.ListCommitDocumentsFull(ctx, db.ListCommitDocumentsFullParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     expectedParent,
		})
		if dErr != nil {
			return dErr
		}
		if in.Signature != nil {
			keyID := strings.ToLower(strings.TrimSpace(in.Signature.KeyID))
			var kErr error
			userKeyRow, kErr = q.GetUserKeyByOrgAndKeyID(ctx, db.GetUserKeyByOrgAndKeyIDParams{
				OrganizationID: orgCtx.OrganizationID,
				KeyID:          keyID,
			})
			if kErr != nil {
				if errors.Is(postgres.MapError(kErr), postgres.ErrNotFound) {
					return errInvalidSignature("la clave de firma indicada no está registrada en esta organización")
				}
				return kErr
			}
			if userKeyRow.UserID != orgCtx.Principal.UserID {
				return errInvalidSignature("la clave de firma no pertenece al usuario autenticado")
			}
			hasUserKey = true
		}
		return nil
	})
	if err != nil {
		return CommitDetail{}, err
	}

	// Paso 2: Cómputo pesado fuera de transacción (goldmark, terms, HashDocV1, HashTreeV1, Ed25519).
	treeMap := make(map[string]preparedDocument, len(parentDocs)+len(in.Documents))
	for _, pd := range parentDocs {
		treeMap[pd.DocKey] = preparedDocument{
			docKey:       pd.DocKey,
			title:        pd.Title,
			docType:      pd.DocType,
			docTreeHash:  pd.DocTreeHash,
			preambleHash: pd.PreambleHash,
			rawMarkdown:  pd.RawMarkdown,
			termsJSON:    string(pd.TermsJson),
			clausesJSON:  string(pd.ClausesJson),
		}
	}

	batchKeys := make(map[string]struct{}, len(in.Documents))
	updatedPrepared := make([]preparedDocument, 0, len(in.Documents))
	for _, docIn := range in.Documents {
		prep, prepErr := parseAndPrepareDocument(docIn.Markdown)
		if prepErr != nil {
			return CommitDetail{}, prepErr
		}
		if _, dup := batchKeys[prep.docKey]; dup {
			return CommitDetail{}, errDuplicateDocKey(fmt.Sprintf("doc_key %q duplicado en el lote de documentos", prep.docKey))
		}
		batchKeys[prep.docKey] = struct{}{}
		updatedPrepared = append(updatedPrepared, prep)
	}

	deletedSeen := make(map[string]struct{}, len(in.DeletedDocKeys))
	for _, rawKey := range in.DeletedDocKeys {
		dk := strings.TrimSpace(rawKey)
		if !docKeyRe.MatchString(dk) {
			return CommitDetail{}, errValidation(fmt.Sprintf("doc_key inválido en deleted_doc_keys: %q", rawKey))
		}
		if _, dup := deletedSeen[dk]; dup {
			return CommitDetail{}, errValidation(fmt.Sprintf("doc_key duplicado en deleted_doc_keys: %q", dk))
		}
		deletedSeen[dk] = struct{}{}
		if _, inBatch := batchKeys[dk]; inBatch {
			return CommitDetail{}, errValidation(fmt.Sprintf("doc_key %q no puede actualizarse y eliminarse en la misma confirmación", dk))
		}
		if _, existsInParent := treeMap[dk]; !existsInParent {
			return CommitDetail{}, errValidation(fmt.Sprintf("no se puede eliminar doc_key %q porque no existe en la confirmación padre", dk))
		}
		delete(treeMap, dk)
	}

	for _, prep := range updatedPrepared {
		treeMap[prep.docKey] = prep
	}

	var resultingRulesYAML *string
	resultingRulesHash := ""
	switch {
	case in.DeleteRules:
		resultingRulesYAML = nil
		resultingRulesHash = ""
	case in.RulesYAML != nil:
		normRules := string(clause.Normalize([]byte(*in.RulesYAML)))
		rs, rErr := dag.ParseRules([]byte(normRules))
		if rErr != nil {
			return CommitDetail{}, errInvalidRulesFile(rErr.Error())
		}
		resultingRulesYAML = &normRules
		resultingRulesHash = dag.HashRulesV1(rs)
	default:
		resultingRulesYAML = parentCommit.RulesYaml
		resultingRulesHash = parentCommit.RulesHash
	}

	sortedKeys := make([]string, 0, len(treeMap))
	for k := range treeMap {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)

	entries := make([]dag.TreeEntry, 0, len(sortedKeys))
	for _, k := range sortedKeys {
		entries = append(entries, dag.TreeEntry{
			DocKey:      k,
			DocTreeHash: treeMap[k].docTreeHash,
		})
	}
	serverRepoTreeHash, err := dag.HashTreeV1(entries, resultingRulesHash)
	if err != nil {
		return CommitDetail{}, mapParseError(err)
	}

	var signedCommit dag.SignedCommit
	signerType := "server"
	var userKeyIDPtr *string
	var serverKeyIDPtr *string

	if in.Signature != nil {
		if !hasUserKey {
			return CommitDetail{}, errInvalidSignature("clave de usuario no disponible para verificar la firma")
		}
		clientTreeHash := strings.ToLower(strings.TrimSpace(in.Signature.RepoTreeHash))
		if subtle.ConstantTimeCompare([]byte(clientTreeHash), []byte(serverRepoTreeHash)) != 1 {
			return CommitDetail{}, errInvalidSignature("signature.repo_tree_hash no coincide con el árbol recomputado por el servidor")
		}
		var revokedAt *time.Time
		if userKeyRow.RevokedAt.Valid {
			t := userKeyRow.RevokedAt.Time.UTC()
			revokedAt = &t
		}
		keyRecord := dag.KeyRecord{
			KeyID:     userKeyRow.KeyID,
			PublicKey: ed25519.PublicKey(userKeyRow.PublicKey),
			RevokedAt: revokedAt,
		}
		signedCommit = dag.SignedCommit{
			Payload: dag.CommitPayload{
				Version:             strings.TrimSpace(in.Signature.Version),
				RepoTreeHash:        clientTreeHash,
				ParentHashes:        []string{expectedParent},
				AuthorID:            orgCtx.Principal.UserID.String(),
				TimestampRFC3339UTC: strings.TrimSpace(in.Signature.TimestampRFC3339UTC),
				Message:             msg,
				GateAttestationHash: "",
			},
			CommitHash:   strings.ToLower(strings.TrimSpace(in.Signature.CommitHash)),
			KeyID:        strings.ToLower(strings.TrimSpace(in.Signature.KeyID)),
			SignatureHex: strings.ToLower(strings.TrimSpace(in.Signature.SignatureHex)),
		}
		// Siempre VerifyModeLive en POST .../commits (anti-backdating: rechaza cualquier clave revocada).
		if verifyErr := dag.VerifyCommit(signedCommit, keyRecord, dag.VerifyOptions{Mode: dag.VerifyModeLive}); verifyErr != nil {
			return CommitDetail{}, errInvalidSignature(verifyErr.Error())
		}
		signerType = "user"
		uk := signedCommit.KeyID
		userKeyIDPtr = &uk
	} else {
		now := s.nowUTC()
		signedCommit, err = dag.SignCommit(dag.CommitPayload{
			Version:             dag.HashVersionV1,
			RepoTreeHash:        serverRepoTreeHash,
			ParentHashes:        []string{expectedParent},
			AuthorID:            orgCtx.Principal.UserID.String(),
			TimestampRFC3339UTC: now.Format(time.RFC3339Nano),
			Message:             msg,
			GateAttestationHash: "",
		}, s.signer)
		if err != nil {
			return CommitDetail{}, mapParseError(err)
		}
		sk := signedCommit.KeyID
		serverKeyIDPtr = &sk
	}

	// Paso 3: Escritura atómica con CAS sobre branches (si falla CAS, rollback elimina el commit y sus documentos).
	serverReceivedAt := s.nowUTC()
	var insertedCommit db.Commit
	docMetas := make([]TreeDocumentMeta, 0, len(sortedKeys))

	err = postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		br, brErr := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           branch,
		})
		if brErr != nil {
			return postgres.MapError(brErr)
		}
		if br.IsProtected {
			return errProtectedBranch("no está permitido confirmar cambios directamente sobre una rama protegida")
		}
		if br.HeadCommitHash != expectedParent {
			return errNonFastForward("expected_parent_hash no coincide con el HEAD vigente de la rama")
		}

		// Re-validar la clave de autor con FOR SHARE dentro de la TX de escritura para cerrar
		// cualquier carrera TOCTOU con POST .../keys/{keyId}/revoke antes de estampar server_received_at.
		if signerType == "user" && userKeyIDPtr != nil {
			lockedKey, lockErr := q.GetUserKeyByOrgAndKeyIDForShare(ctx, db.GetUserKeyByOrgAndKeyIDForShareParams{
				OrganizationID: orgCtx.OrganizationID,
				KeyID:          *userKeyIDPtr,
			})
			if lockErr != nil {
				if errors.Is(postgres.MapError(lockErr), postgres.ErrNotFound) {
					return errInvalidSignature("la clave de firma indicada no está registrada en esta organización")
				}
				return lockErr
			}
			if lockedKey.UserID != orgCtx.Principal.UserID {
				return errInvalidSignature("la clave de firma no pertenece al usuario autenticado")
			}
			if lockedKey.RevokedAt.Valid {
				return errInvalidSignature("la clave de firma fue revocada")
			}
			serverReceivedAt = s.nowUTC()
		}

		var cErr error
		insertedCommit, cErr = q.InsertCommit(ctx, db.InsertCommitParams{
			OrganizationID:      orgCtx.OrganizationID,
			RepoID:              repoID,
			CommitHash:          signedCommit.CommitHash,
			Version:             signedCommit.Payload.Version,
			RepoTreeHash:        serverRepoTreeHash,
			ParentHashes:        []string{expectedParent},
			AuthorID:            orgCtx.Principal.UserID,
			AuthoredAtRfc3339:   signedCommit.Payload.TimestampRFC3339UTC,
			ServerReceivedAt:    pgtype.Timestamptz{Time: serverReceivedAt, Valid: true},
			Message:             msg,
			GateAttestationHash: "",
			RulesYaml:           resultingRulesYAML,
			RulesHash:           resultingRulesHash,
			SignerType:          signerType,
			UserKeyID:           userKeyIDPtr,
			ServerKeyID:         serverKeyIDPtr,
			SignatureHex:        signedCommit.SignatureHex,
		})
		if cErr != nil {
			if isUniqueViolation(cErr) {
				return errConflict("la confirmación ya existe en este repositorio")
			}
			return cErr
		}

		for _, k := range sortedKeys {
			doc := treeMap[k]
			if _, dErr := q.InsertCommitDocument(ctx, db.InsertCommitDocumentParams{
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				CommitHash:     signedCommit.CommitHash,
				DocKey:         doc.docKey,
				Title:          doc.title,
				DocType:        doc.docType,
				DocTreeHash:    doc.docTreeHash,
				PreambleHash:   doc.preambleHash,
				RawMarkdown:    doc.rawMarkdown,
				TermsJson:      doc.termsJSON,
				ClausesJson:    doc.clausesJSON,
			}); dErr != nil {
				return dErr
			}
			docMetas = append(docMetas, TreeDocumentMeta{
				DocKey:       doc.docKey,
				Title:        doc.title,
				DocType:      doc.docType,
				DocTreeHash:  doc.docTreeHash,
				PreambleHash: doc.preambleHash,
			})
		}

		if _, casErr := q.UpdateBranchHeadCAS(ctx, db.UpdateBranchHeadCASParams{
			NewHeadCommitHash:  signedCommit.CommitHash,
			UpdatedAt:          pgtype.Timestamptz{Time: serverReceivedAt, Valid: true},
			OrganizationID:     orgCtx.OrganizationID,
			RepoID:             repoID,
			Name:               branch,
			ExpectedParentHash: expectedParent,
		}); casErr != nil {
			if errors.Is(postgres.MapError(casErr), postgres.ErrNotFound) {
				return errNonFastForward("conflicto CAS: el HEAD de la rama cambió concurrentemente")
			}
			return casErr
		}

		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		if _, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, serverReceivedAt, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionCommitCreated,
			ResourceType: "commit",
			ResourceID:   signedCommit.CommitHash,
			Metadata: map[string]any{
				"repo_id":        repoID.String(),
				"branch":         branch,
				"commit_hash":    signedCommit.CommitHash,
				"repo_tree_hash": serverRepoTreeHash,
				"signer_type":    signerType,
				"signer_key_id":  signedCommit.KeyID,
				"docs_count":     len(sortedKeys),
			},
		}); auditErr != nil {
			return auditErr
		}
		return nil
	})
	if err != nil {
		return CommitDetail{}, err
	}

	return CommitDetail{
		CommitSummary: mapCommitSummary(insertedCommit),
		Documents:     docMetas,
	}, nil
}

// ListCommits lista confirmaciones del repositorio o recorre ancestros desde HEAD de una rama.
func (s *Service) ListCommits(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, filter ListCommitsFilter) ([]CommitSummary, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultCommitListLimit
	}
	if limit > maxCommitListLimit {
		return nil, errValidation(fmt.Sprintf("limit debe estar entre 1 y %d", maxCommitListLimit))
	}

	var items []CommitSummary
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		if _, repoErr := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
		}); repoErr != nil {
			return postgres.MapError(repoErr)
		}

		branch := strings.TrimSpace(filter.Branch)
		if branch == "" {
			rows, listErr := q.ListCommitsByRepo(ctx, db.ListCommitsByRepoParams{
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				Limit:          int32(limit), // #nosec G115 -- validado 1..100
			})
			if listErr != nil {
				return listErr
			}
			items = make([]CommitSummary, 0, len(rows))
			for _, r := range rows {
				items = append(items, mapCommitSummary(r))
			}
			return nil
		}

		br, brErr := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           branch,
		})
		if brErr != nil {
			return postgres.MapError(brErr)
		}

		rows, listErr := q.ListBranchAncestorCommits(ctx, db.ListBranchAncestorCommitsParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			HeadCommitHash: br.HeadCommitHash,
			LimitCount:     int32(limit), // #nosec G115 -- validado 1..100
		})
		if listErr != nil {
			return listErr
		}
		items = make([]CommitSummary, 0, len(rows))
		for _, r := range rows {
			items = append(items, mapCommitSummary(db.Commit{
				OrganizationID:      r.OrganizationID,
				RepoID:              r.RepoID,
				CommitHash:          r.CommitHash,
				Version:             r.Version,
				RepoTreeHash:        r.RepoTreeHash,
				ParentHashes:        r.ParentHashes,
				AuthorID:            r.AuthorID,
				AuthoredAtRfc3339:   r.AuthoredAtRfc3339,
				ServerReceivedAt:    r.ServerReceivedAt,
				Message:             r.Message,
				GateAttestationHash: r.GateAttestationHash,
				RulesYaml:           r.RulesYaml,
				RulesHash:           r.RulesHash,
				SignerType:          r.SignerType,
				UserKeyID:           r.UserKeyID,
				ServerKeyID:         r.ServerKeyID,
				SignatureHex:        r.SignatureHex,
				IsPureSync:          r.IsPureSync,
			}))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// GetCommit devuelve el detalle completo de una confirmación y el manifiesto de sus documentos.
func (s *Service) GetCommit(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, commitHash string) (CommitDetail, error) {
	hash := strings.ToLower(strings.TrimSpace(commitHash))
	if !hex64Re.MatchString(hash) {
		return CommitDetail{}, errNotFound("confirmación no encontrada")
	}

	var detail CommitDetail
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		c, cErr := q.GetCommit(ctx, db.GetCommitParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     hash,
		})
		if cErr != nil {
			return postgres.MapError(cErr)
		}
		docs, dErr := q.ListCommitDocumentsMeta(ctx, db.ListCommitDocumentsMetaParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     hash,
		})
		if dErr != nil {
			return dErr
		}
		detail = CommitDetail{
			CommitSummary: mapCommitSummary(c),
			Documents:     mapDocMetaSlice(docs),
		}
		return nil
	})
	if err != nil {
		return CommitDetail{}, err
	}
	return detail, nil
}

// VerifyCommit re-parsea documentos y reglas desde BD, recomputa hashes canónicos y verifica
// la firma Ed25519 en modo histórico (VerifyModeHistorical con server_received_at).
func (s *Service) VerifyCommit(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, commitHash string) (CommitVerifyReport, error) {
	hash := strings.ToLower(strings.TrimSpace(commitHash))
	if !hex64Re.MatchString(hash) {
		return CommitVerifyReport{}, errNotFound("confirmación no encontrada")
	}

	var commitRow db.Commit
	var docs []db.CommitDocument
	var userKeyRow db.UserKey

	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		var cErr error
		commitRow, cErr = q.GetCommit(ctx, db.GetCommitParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     hash,
		})
		if cErr != nil {
			return postgres.MapError(cErr)
		}
		var dErr error
		docs, dErr = q.ListCommitDocumentsFull(ctx, db.ListCommitDocumentsFullParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     hash,
		})
		if dErr != nil {
			return dErr
		}
		if commitRow.SignerType == "user" && commitRow.UserKeyID != nil {
			var kErr error
			userKeyRow, kErr = q.GetUserKeyByOrgAndKeyID(ctx, db.GetUserKeyByOrgAndKeyIDParams{
				OrganizationID: orgCtx.OrganizationID,
				KeyID:          *commitRow.UserKeyID,
			})
			if kErr != nil && !errors.Is(postgres.MapError(kErr), postgres.ErrNotFound) {
				return kErr
			}
		}
		return nil
	})
	if err != nil {
		return CommitVerifyReport{}, err
	}

	report := CommitVerifyReport{
		Valid:             false,
		CommitHash:        commitRow.CommitHash,
		RepoTreeHash:      commitRow.RepoTreeHash,
		SignerType:        commitRow.SignerType,
		SignerKeyID:       signerKeyIDFromCommit(commitRow),
		ServerReceivedAt:  commitRow.ServerReceivedAt.Time.UTC(),
		DocumentsVerified: 0,
	}

	failReport := func(detail string) CommitVerifyReport {
		report.Valid = false
		report.FailureCode = dag.ErrCodeInvalidSignature
		report.FailureDetail = detail
		return report
	}

	// Cargar clave pública y fecha de revocación según signer_type.
	var keyRecord dag.KeyRecord
	if commitRow.SignerType == "user" {
		if userKeyRow.KeyID == "" || len(userKeyRow.PublicKey) != ed25519.PublicKeySize {
			return failReport("clave de autor no encontrada o corrupta en user_keys"), nil
		}
		var revokedAt *time.Time
		if userKeyRow.RevokedAt.Valid {
			t := userKeyRow.RevokedAt.Time.UTC()
			revokedAt = &t
			report.KeyRevoked = true
		}
		keyRecord = dag.KeyRecord{
			KeyID:     userKeyRow.KeyID,
			PublicKey: ed25519.PublicKey(userKeyRow.PublicKey),
			RevokedAt: revokedAt,
		}
	} else {
		if commitRow.ServerKeyID == nil {
			return failReport("server_key_id ausente en confirmación firmada por servidor"), nil
		}
		skRow, skErr := s.preTenant.GetServerKeyByID(ctx, *commitRow.ServerKeyID)
		if skErr != nil {
			if errors.Is(skErr, postgres.ErrNotFound) {
				return failReport("clave de servidor no encontrada en server_keys"), nil
			}
			return CommitVerifyReport{}, skErr
		}
		var revokedAt *time.Time
		if skRow.RevokedAt.Valid {
			t := skRow.RevokedAt.Time.UTC()
			revokedAt = &t
			report.KeyRevoked = true
		}
		keyRecord = dag.KeyRecord{
			KeyID:     skRow.KeyID,
			PublicKey: ed25519.PublicKey(skRow.PublicKey),
			RevokedAt: revokedAt,
		}
	}

	// Re-parsear cada documento y recomputar doc_tree_hash y repo_tree_hash.
	entries := make([]dag.TreeEntry, 0, len(docs))
	for _, d := range docs {
		parsed, parseErr := clause.ParseDocument([]byte(d.RawMarkdown))
		if parseErr != nil {
			return failReport(fmt.Sprintf("documento %q inválido al re-parsear: %v", d.DocKey, parseErr)), nil
		}
		if parsed.Meta.DocKey != d.DocKey {
			return failReport(fmt.Sprintf("doc_key del frontmatter (%q) no coincide con %q", parsed.Meta.DocKey, d.DocKey)), nil
		}
		res, hashErr := dag.HashDocV1(parsed)
		if hashErr != nil {
			return failReport(fmt.Sprintf("error al recomputar hash del documento %q: %v", d.DocKey, hashErr)), nil
		}
		if subtle.ConstantTimeCompare([]byte(res.DocTreeHash), []byte(d.DocTreeHash)) != 1 {
			return failReport(fmt.Sprintf("doc_tree_hash alterado en documento %q", d.DocKey)), nil
		}
		if parsed.Meta.Title != d.Title {
			return failReport(fmt.Sprintf("title alterado en documento %q", d.DocKey)), nil
		}
		if parsed.Meta.DocType != d.DocType {
			return failReport(fmt.Sprintf("doc_type alterado en documento %q", d.DocKey)), nil
		}
		if subtle.ConstantTimeCompare([]byte(res.PreambleHash), []byte(d.PreambleHash)) != 1 {
			return failReport(fmt.Sprintf("preamble_hash alterado en documento %q", d.DocKey)), nil
		}
		entries = append(entries, dag.TreeEntry{
			DocKey:      d.DocKey,
			DocTreeHash: res.DocTreeHash,
		})
		report.DocumentsVerified++
	}

	recomputedRulesHash := ""
	if commitRow.RulesYaml != nil {
		rs, rErr := dag.ParseRules([]byte(*commitRow.RulesYaml))
		if rErr != nil {
			return failReport(fmt.Sprintf(".lexdag/rules.yaml inválido: %v", rErr)), nil
		}
		rh := dag.HashRulesV1(rs)
		if subtle.ConstantTimeCompare([]byte(rh), []byte(commitRow.RulesHash)) != 1 {
			return failReport("rules_hash no coincide con rules_yaml recomputado"), nil
		}
		recomputedRulesHash = rh
	} else if commitRow.RulesHash != "" {
		return failReport("rules_hash presente sin rules_yaml"), nil
	}

	recomputedTreeHash, err := dag.HashTreeV1(entries, recomputedRulesHash)
	if err != nil {
		return failReport(fmt.Sprintf("error al recomputar repo_tree_hash: %v", err)), nil
	}
	if subtle.ConstantTimeCompare([]byte(recomputedTreeHash), []byte(commitRow.RepoTreeHash)) != 1 {
		return failReport("repo_tree_hash no coincide con el árbol recomputado"), nil
	}

	receivedAt := commitRow.ServerReceivedAt.Time.UTC()
	parents := commitRow.ParentHashes
	if parents == nil {
		parents = []string{}
	}
	sc := dag.SignedCommit{
		Payload: dag.CommitPayload{
			Version:             commitRow.Version,
			RepoTreeHash:        recomputedTreeHash,
			ParentHashes:        parents,
			AuthorID:            commitRow.AuthorID.String(),
			TimestampRFC3339UTC: commitRow.AuthoredAtRfc3339,
			Message:             commitRow.Message,
			GateAttestationHash: commitRow.GateAttestationHash,
		},
		CommitHash:   commitRow.CommitHash,
		KeyID:        report.SignerKeyID,
		SignatureHex: commitRow.SignatureHex,
	}

	if verifyErr := dag.VerifyCommit(sc, keyRecord, dag.VerifyOptions{
		Mode:             dag.VerifyModeHistorical,
		ServerReceivedAt: &receivedAt,
	}); verifyErr != nil {
		return failReport(verifyErr.Error()), nil
	}

	report.Valid = true
	return report, nil
}
