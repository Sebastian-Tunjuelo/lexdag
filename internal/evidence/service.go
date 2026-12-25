package evidence

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// KindClauseRef referencia una cláusula o preámbulo de una confirmación inmutable.
	KindClauseRef = "clause_ref"
	// KindAttachment almacena un archivo binario opaco verificado por SHA-256.
	KindAttachment = "attachment"
	// KindExternalURL almacena una copia verificable de una URL externa HTTPS sin descargas salientes.
	KindExternalURL = "external_url"

	// DefaultMaxEvidenceBytes es el límite por defecto de 10 MiB por archivo de evidencia.
	DefaultMaxEvidenceBytes int64 = 10 << 20
	// MinAllowedEvidenceBytes es el límite mínimo configurable (1 KiB).
	MinAllowedEvidenceBytes int64 = 1 << 10
	// MaxAllowedEvidenceBytes es el límite máximo configurable (25 MiB).
	MaxAllowedEvidenceBytes int64 = 25 << 20

	defaultListLimit        = 50
	maxListLimit            = 100
	maxTitleRunes           = 200
	maxDescriptionRunes     = 2000
	auditActionCreated      = "evidence.created"
	compensateDeleteTimeout = 5 * time.Second
)

var (
	hex64Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
	idRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

// ServiceOptions configura parámetros opcionales del servicio de evidencias.
type ServiceOptions struct {
	MaxBytes int64
	Clock    func() time.Time
}

// Service implementa el catálogo inmutable de evidencias trazables (Postgres + BlobStore + auditoría Ed25519).
type Service struct {
	pool     *pgxpool.Pool
	blobs    blobs.BlobStore
	signer   ed25519.PrivateKey
	maxBytes int64
	clock    func() time.Time
}

// EvidenceSummary expone metadatos verificables de una evidencia sin revelar blob_key interno.
type EvidenceSummary struct {
	ID               uuid.UUID `json:"id"`
	RepoID           uuid.UUID `json:"repo_id"`
	Kind             string    `json:"kind"`
	Title            string    `json:"title"`
	Description      string    `json:"description"`
	ContentSHA256    string    `json:"content_sha256"`
	RefCommitHash    *string   `json:"ref_commit_hash,omitempty"`
	RefDocKey        *string   `json:"ref_doc_key,omitempty"`
	RefClauseID      *string   `json:"ref_clause_id,omitempty"`
	OriginalFilename *string   `json:"original_filename,omitempty"`
	ContentType      *string   `json:"content_type,omitempty"`
	ByteSize         *int64    `json:"byte_size,omitempty"`
	SourceURL        *string   `json:"source_url,omitempty"`
	Downloadable     bool      `json:"downloadable"`
	CreatedBy        uuid.UUID `json:"created_by"`
	CreatedAt        time.Time `json:"created_at"`
}

// CreateClauseRefInput define la entrada para registrar una evidencia clause_ref.
type CreateClauseRefInput struct {
	Title         string
	Description   string
	RefCommitHash string
	RefDocKey     string
	RefClauseID   string
}

// CreateFileEvidenceInput define la entrada para registrar una evidencia attachment o external_url.
type CreateFileEvidenceInput struct {
	Kind                string
	Title               string
	Description         string
	SourceURL           string
	ExpectedSHA256      string
	Filename            string
	DeclaredContentType string
	Body                io.Reader
}

// ListFilter filtra el listado de evidencias de un repositorio.
type ListFilter struct {
	Kind  string
	Limit int
}

// DownloadPayload contiene el flujo verificado por SHA-256 listo para servir como attachment.
type DownloadPayload struct {
	Body               io.ReadCloser
	ContentType        string
	ContentDisposition string
	ByteSize           int64
	ContentSHA256      string
}

type storedClauseRef struct {
	ID         string `json:"id"`
	ClauseHash string `json:"clause_hash"`
}

type tempReadCloser struct {
	file *os.File
	path string
}

type prehashedFilePutter interface {
	PutFile(ctx context.Context, orgID uuid.UUID, relPrefix string, file *os.File, size int64, sha256Hex, contentType string) (blobs.PutResult, error)
}

func (t *tempReadCloser) Read(p []byte) (int, error) {
	return t.file.Read(p)
}

func (t *tempReadCloser) Close() error {
	var err error
	if t.file != nil {
		err = t.file.Close()
		t.file = nil
	}
	if t.path != "" {
		_ = os.Remove(t.path)
		t.path = ""
	}
	return err
}

// NewService crea un servicio de evidencias validando dependencias y límites.
func NewService(pool *pgxpool.Pool, store blobs.BlobStore, signer ed25519.PrivateKey, opts ServiceOptions) (*Service, error) {
	if pool == nil {
		return nil, errors.New("evidence: pool PostgreSQL nulo")
	}
	if store == nil {
		return nil, errors.New("evidence: BlobStore nulo")
	}
	if len(signer) != ed25519.PrivateKeySize {
		return nil, errors.New("evidence: clave privada Ed25519 del servidor inválida")
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxEvidenceBytes
	}
	if maxBytes < MinAllowedEvidenceBytes || maxBytes > MaxAllowedEvidenceBytes {
		return nil, fmt.Errorf("evidence: MaxBytes (%d) debe estar entre %d y %d", maxBytes, MinAllowedEvidenceBytes, MaxAllowedEvidenceBytes)
	}
	clock := opts.Clock
	if clock == nil {
		clock = time.Now
	}
	return &Service{
		pool:     pool,
		blobs:    store,
		signer:   signer,
		maxBytes: maxBytes,
		clock:    clock,
	}, nil
}

func (s *Service) nowUTC() time.Time {
	return s.clock().UTC().Truncate(time.Microsecond)
}

func newUUIDv7() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.New()
	}
	return id
}

func auditActorFromOrgCtx(orgCtx auth.OrgContext) (actorType string, actorID, tokenID *uuid.UUID) {
	uid := orgCtx.Principal.UserID
	actorID = &uid
	switch orgCtx.Principal.Method {
	case governance.AuthMethodPATPersonal:
		actorType = "pat_personal"
		tokenID = orgCtx.Principal.TokenID
	case governance.AuthMethodPATAgent:
		actorType = "pat_agent"
		tokenID = orgCtx.Principal.TokenID
	default:
		actorType = "user"
	}
	return actorType, actorID, tokenID
}

func validateTitleAndDesc(rawTitle, rawDesc string) (title, desc string, err error) {
	title = strings.TrimSpace(rawTitle)
	if title == "" || len([]rune(title)) > maxTitleRunes {
		return "", "", errValidation("el título de la evidencia debe tener entre 1 y 200 caracteres")
	}
	desc = strings.TrimSpace(rawDesc)
	if len([]rune(desc)) > maxDescriptionRunes {
		return "", "", errValidation("la descripción de la evidencia excede los 2000 caracteres")
	}
	return title, desc, nil
}

func mapSummary(row db.EvidenceItem) EvidenceSummary {
	return EvidenceSummary{
		ID:               row.ID,
		RepoID:           row.RepoID,
		Kind:             row.Kind,
		Title:            row.Title,
		Description:      row.Description,
		ContentSHA256:    row.ContentSha256,
		RefCommitHash:    row.RefCommitHash,
		RefDocKey:        row.RefDocKey,
		RefClauseID:      row.RefClauseID,
		OriginalFilename: row.OriginalFilename,
		ContentType:      row.ContentType,
		ByteSize:         row.ByteSize,
		SourceURL:        row.SourceUrl,
		Downloadable:     row.Kind != KindClauseRef,
		CreatedBy:        row.CreatedBy,
		CreatedAt:        row.CreatedAt.Time.UTC(),
	}
}

func mapBlobError(err error) error {
	switch {
	case errors.Is(err, blobs.ErrEmptyBody):
		return errValidation("el archivo de evidencia está vacío")
	case errors.Is(err, blobs.ErrBodyTooLarge):
		return errPayloadTooLarge("el archivo de evidencia excede el tamaño máximo permitido")
	case errors.Is(err, blobs.ErrNotFound):
		return errNotFound("objeto de evidencia no encontrado en el almacenamiento")
	case errors.Is(err, blobs.ErrUnavailable):
		return errUnavailable("el almacenamiento de evidencias no está disponible temporalmente", err)
	default:
		return errInternal("error al acceder al almacenamiento de evidencias", err)
	}
}

// CreateClauseRef valida una referencia a cláusula o preámbulo de un commit existente,
// persiste el registro inmutable y audita evidence.created.
func (s *Service) CreateClauseRef(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, in CreateClauseRefInput) (EvidenceSummary, error) {
	title, desc, err := validateTitleAndDesc(in.Title, in.Description)
	if err != nil {
		return EvidenceSummary{}, err
	}
	commitHash := strings.ToLower(strings.TrimSpace(in.RefCommitHash))
	if !hex64Re.MatchString(commitHash) {
		return EvidenceSummary{}, errValidation("ref_commit_hash debe ser un hash SHA-256 hexadecimal en minúsculas")
	}
	docKey := strings.TrimSpace(in.RefDocKey)
	if !idRe.MatchString(docKey) {
		return EvidenceSummary{}, errValidation("ref_doc_key no tiene un formato válido")
	}
	clauseID := strings.TrimSpace(in.RefClauseID)
	if !idRe.MatchString(clauseID) {
		return EvidenceSummary{}, errValidation("ref_clause_id debe coincidir con ^[a-z0-9][a-z0-9_-]*$")
	}

	now := s.nowUTC()
	evID := newUUIDv7()
	var created db.EvidenceItem

	err = postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		if _, repoErr := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
		}); repoErr != nil {
			return postgres.MapError(repoErr)
		}
		if _, cErr := q.GetCommit(ctx, db.GetCommitParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     commitHash,
		}); cErr != nil {
			return postgres.MapError(cErr)
		}

		docRow, dErr := q.GetCommitDocument(ctx, db.GetCommitDocumentParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			CommitHash:     commitHash,
			DocKey:         docKey,
		})
		if dErr != nil {
			if errors.Is(postgres.MapError(dErr), postgres.ErrNotFound) {
				return errValidation(fmt.Sprintf("el documento %q no existe en la confirmación indicada", docKey))
			}
			return dErr
		}

		var contentHash string
		if clauseID == "preambulo" {
			if docRow.PreambleHash == "" {
				return errValidation("el documento referenciado no posee un preámbulo con hash")
			}
			contentHash = docRow.PreambleHash
		} else {
			var clauses []storedClauseRef
			if err := json.Unmarshal(docRow.ClausesJson, &clauses); err != nil {
				return errInternal("no se pudo leer clauses_json del documento referenciado", err)
			}
			for _, c := range clauses {
				if c.ID == clauseID {
					contentHash = c.ClauseHash
					break
				}
			}
			if contentHash == "" {
				return errValidation(fmt.Sprintf("la cláusula %q no existe en el documento %q", clauseID, docKey))
			}
		}

		var insErr error
		created, insErr = q.InsertEvidenceItem(ctx, db.InsertEvidenceItemParams{
			ID:             evID,
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Kind:           KindClauseRef,
			Title:          title,
			Description:    desc,
			RefCommitHash:  &commitHash,
			RefDocKey:      &docKey,
			RefClauseID:    &clauseID,
			ContentSha256:  contentHash,
			CreatedBy:      orgCtx.Principal.UserID,
			CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		})
		if insErr != nil {
			return insErr
		}

		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		if _, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionCreated,
			ResourceType: "evidence_item",
			ResourceID:   evID.String(),
			Metadata: map[string]any{
				"repo_id":        repoID.String(),
				"evidence_id":    evID.String(),
				"kind":           KindClauseRef,
				"content_sha256": contentHash,
			},
		}); auditErr != nil {
			return auditErr
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return EvidenceSummary{}, errNotFound("repositorio o confirmación no encontrados")
		}
		return EvidenceSummary{}, err
	}

	return mapSummary(created), nil
}

// CreateFileEvidence valida tipo MIME real y SHA-256 en servidor mediante archivo temporal acotado,
// almacena el blob bajo <org_id>/<repo_id>/<evidence_id>/<sha256> y persiste la fila con limpieza
// compensatoria en caso de fallo de base de datos.
func (s *Service) CreateFileEvidence(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, in CreateFileEvidenceInput) (EvidenceSummary, error) {
	kind := strings.TrimSpace(in.Kind)
	if kind != KindAttachment && kind != KindExternalURL {
		return EvidenceSummary{}, errValidation("kind debe ser 'attachment' o 'external_url'")
	}
	title, desc, err := validateTitleAndDesc(in.Title, in.Description)
	if err != nil {
		return EvidenceSummary{}, err
	}

	var sourceURLPtr *string
	rawSourceURL := strings.TrimSpace(in.SourceURL)
	if kind == KindExternalURL {
		validated, uErr := ValidateExternalURL(rawSourceURL)
		if uErr != nil {
			return EvidenceSummary{}, uErr
		}
		sourceURLPtr = &validated
	} else if rawSourceURL != "" {
		return EvidenceSummary{}, errValidation("source_url no está permitido para evidencias de tipo attachment")
	}

	expectedSHA := strings.ToLower(strings.TrimSpace(in.ExpectedSHA256))
	if expectedSHA != "" && !hex64Re.MatchString(expectedSHA) {
		return EvidenceSummary{}, errValidation("expected_sha256 debe ser un hash SHA-256 hexadecimal de 64 caracteres")
	}
	if in.Body == nil {
		return EvidenceSummary{}, errValidation("el archivo de evidencia es obligatorio")
	}

	// Validar pertenencia y existencia del repositorio antes de leer/almacenar el blob.
	if err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		_, repoErr := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
		})
		return postgres.MapError(repoErr)
	}); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return EvidenceSummary{}, errNotFound("repositorio no encontrado")
		}
		return EvidenceSummary{}, err
	}

	// Si in.Body ya es un *os.File posicionable (p. ej. multipart temporal de handlers_evidence),
	// se reutiliza directamente para evitar un segundo spooling a disco; en caso contrario se
	// vuelca una única vez a un archivo temporal acotado a s.maxBytes.
	var (
		workFile *os.File
		cleanup  func()
		written  int64
		copyErr  error
	)
	hasher := sha256.New()
	buf := make([]byte, 32*1024)

	if existing, ok := in.Body.(*os.File); ok {
		if _, seekErr := existing.Seek(0, io.SeekStart); seekErr == nil {
			workFile = existing
			written, copyErr = io.CopyBuffer(hasher, io.LimitReader(existing, s.maxBytes+1), buf)
		}
	}
	if workFile == nil {
		tmp, err := os.CreateTemp("", "lexdag-evidence-*")
		if err != nil {
			return EvidenceSummary{}, errInternal("no se pudo crear archivo temporal de evidencia", err)
		}
		tmpPath := tmp.Name()
		cleanup = func() {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
		defer cleanup()
		workFile = tmp
		written, copyErr = io.CopyBuffer(io.MultiWriter(tmp, hasher), io.LimitReader(in.Body, s.maxBytes+1), buf)
	}
	if copyErr != nil {
		var maxErr *http.MaxBytesError
		if errors.As(copyErr, &maxErr) {
			return EvidenceSummary{}, errPayloadTooLarge("el archivo de evidencia excede el tamaño máximo permitido")
		}
		return EvidenceSummary{}, errBadRequest("no se pudo leer el archivo de evidencia")
	}
	if written == 0 {
		return EvidenceSummary{}, errValidation("el archivo de evidencia está vacío")
	}
	if written > s.maxBytes {
		return EvidenceSummary{}, errPayloadTooLarge("el archivo de evidencia excede el tamaño máximo permitido")
	}

	computedSHA := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA != "" && subtle.ConstantTimeCompare([]byte(computedSHA), []byte(expectedSHA)) != 1 {
		return EvidenceSummary{}, errValidation("el hash SHA-256 calculado por el servidor no coincide con expected_sha256")
	}

	safeFilename := SanitizeFilename(in.Filename)
	canonicalMIME, err := DetectAndValidateMIME(workFile, in.DeclaredContentType, safeFilename)
	if err != nil {
		return EvidenceSummary{}, err
	}
	if _, err := workFile.Seek(0, io.SeekStart); err != nil {
		return EvidenceSummary{}, errInternal("no se pudo rebobinar el archivo temporal", err)
	}

	evID := newUUIDv7()
	relPrefix := repoID.String() + "/" + evID.String()
	var putRes blobs.PutResult
	if fp, ok := s.blobs.(prehashedFilePutter); ok {
		putRes, err = fp.PutFile(ctx, orgCtx.OrganizationID, relPrefix, workFile, written, computedSHA, canonicalMIME)
	} else {
		putRes, err = s.blobs.Put(ctx, orgCtx.OrganizationID, relPrefix, workFile, s.maxBytes, canonicalMIME)
	}
	if err != nil {
		return EvidenceSummary{}, mapBlobError(err)
	}

	now := s.nowUTC()
	var created db.EvidenceItem
	blobKey := putRes.Key
	byteSize := putRes.SizeBytes

	err = postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		var insErr error
		created, insErr = q.InsertEvidenceItem(ctx, db.InsertEvidenceItemParams{
			ID:               evID,
			OrganizationID:   orgCtx.OrganizationID,
			RepoID:           repoID,
			Kind:             kind,
			Title:            title,
			Description:      desc,
			BlobKey:          &blobKey,
			OriginalFilename: &safeFilename,
			ContentType:      &canonicalMIME,
			ByteSize:         &byteSize,
			ContentSha256:    putRes.SHA256Hex,
			SourceUrl:        sourceURLPtr,
			CreatedBy:        orgCtx.Principal.UserID,
			CreatedAt:        pgtype.Timestamptz{Time: now, Valid: true},
		})
		if insErr != nil {
			return insErr
		}

		// No registrar original_filename ni source_url en audit_logs.metadata (privacidad).
		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		if _, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionCreated,
			ResourceType: "evidence_item",
			ResourceID:   evID.String(),
			Metadata: map[string]any{
				"repo_id":        repoID.String(),
				"evidence_id":    evID.String(),
				"kind":           kind,
				"content_type":   canonicalMIME,
				"byte_size":      byteSize,
				"content_sha256": putRes.SHA256Hex,
			},
		}); auditErr != nil {
			return auditErr
		}
		return nil
	})
	if err != nil {
		// Limpieza compensatoria del blob huérfano antes de devolver el error.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), compensateDeleteTimeout)
		_ = s.blobs.Delete(cleanupCtx, orgCtx.OrganizationID, blobKey)
		cancel()
		return EvidenceSummary{}, err
	}

	return mapSummary(created), nil
}

// List devuelve el listado de evidencias de un repositorio ordenado por created_at DESC, id DESC.
func (s *Service) List(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, filter ListFilter) ([]EvidenceSummary, error) {
	kind := strings.TrimSpace(filter.Kind)
	if kind != "" && kind != KindClauseRef && kind != KindAttachment && kind != KindExternalURL {
		return nil, errValidation("filtro kind inválido; use clause_ref, attachment o external_url")
	}
	limit := filter.Limit
	if limit == 0 {
		limit = defaultListLimit
	}
	if limit < 1 || limit > maxListLimit {
		return nil, errValidation("limit debe estar entre 1 y 100")
	}

	items := []EvidenceSummary{}
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		if _, repoErr := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
		}); repoErr != nil {
			return postgres.MapError(repoErr)
		}

		var rows []db.EvidenceItem
		var listErr error
		if kind == "" {
			rows, listErr = q.ListEvidenceItemsByRepo(ctx, db.ListEvidenceItemsByRepoParams{
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				Limit:          int32(limit), // #nosec G115 -- limit acotado a [1, 100]
			})
		} else {
			rows, listErr = q.ListEvidenceItemsByRepoAndKind(ctx, db.ListEvidenceItemsByRepoAndKindParams{
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				Kind:           kind,
				Limit:          int32(limit), // #nosec G115 -- limit acotado a [1, 100]
			})
		}
		if listErr != nil {
			return listErr
		}
		items = make([]EvidenceSummary, 0, len(rows))
		for _, r := range rows {
			items = append(items, mapSummary(r))
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return nil, errNotFound("repositorio no encontrado")
		}
		return nil, err
	}
	return items, nil
}

// Get obtiene los metadatos verificables de una evidencia concreta (sin exponer blob_key).
func (s *Service) Get(ctx context.Context, orgCtx auth.OrgContext, repoID, evidenceID uuid.UUID) (EvidenceSummary, error) {
	var summary EvidenceSummary
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		row, getErr := q.GetEvidenceItemByOrgRepoAndID(ctx, db.GetEvidenceItemByOrgRepoAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			ID:             evidenceID,
		})
		if getErr != nil {
			return postgres.MapError(getErr)
		}
		summary = mapSummary(row)
		return nil
	})
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return EvidenceSummary{}, errNotFound("evidencia no encontrada")
		}
		return EvidenceSummary{}, err
	}
	return summary, nil
}

// OpenDownload recupera el blob desde BlobStore, verifica tamaño y SHA-256 en archivo temporal
// antes de exponer bytes al llamador, y prepara las cabeceras de descarga segura.
func (s *Service) OpenDownload(ctx context.Context, orgCtx auth.OrgContext, repoID, evidenceID uuid.UUID) (DownloadPayload, error) {
	var row db.EvidenceItem
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		var getErr error
		row, getErr = q.GetEvidenceItemByOrgRepoAndID(ctx, db.GetEvidenceItemByOrgRepoAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			ID:             evidenceID,
		})
		return postgres.MapError(getErr)
	})
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return DownloadPayload{}, errNotFound("evidencia no encontrada")
		}
		return DownloadPayload{}, err
	}

	if row.Kind == KindClauseRef || row.BlobKey == nil || row.ContentType == nil || row.OriginalFilename == nil || row.ByteSize == nil {
		return DownloadPayload{}, errValidation("las evidencias de tipo clause_ref no tienen archivo descargable")
	}
	if *row.ByteSize <= 0 {
		return DownloadPayload{}, errInternal("metadatos de tamaño de evidencia inválidos", nil)
	}

	getRes, err := s.blobs.Get(ctx, orgCtx.OrganizationID, *row.BlobKey)
	if err != nil {
		if errors.Is(err, blobs.ErrNotFound) {
			return DownloadPayload{}, errInternal("el archivo respaldado en almacenamiento no se encuentra disponible", err)
		}
		return DownloadPayload{}, mapBlobError(err)
	}
	defer func() {
		_ = getRes.Body.Close()
	}()

	tmp, err := os.CreateTemp("", "lexdag-dl-*")
	if err != nil {
		return DownloadPayload{}, errInternal("no se pudo crear archivo temporal de descarga", err)
	}
	tmpPath := tmp.Name()
	cleanupTmp := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	hasher := sha256.New()
	limited := io.LimitReader(getRes.Body, *row.ByteSize+1)
	buf := make([]byte, 32*1024)
	n, copyErr := io.CopyBuffer(io.MultiWriter(tmp, hasher), limited, buf)
	if copyErr != nil {
		cleanupTmp()
		return DownloadPayload{}, errInternal("error al leer el archivo de evidencia desde almacenamiento", copyErr)
	}
	if n != *row.ByteSize {
		cleanupTmp()
		return DownloadPayload{}, errInternal("discrepancia de integridad: el tamaño del archivo en almacenamiento no coincide", nil)
	}
	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(actualSHA), []byte(row.ContentSha256)) != 1 {
		cleanupTmp()
		return DownloadPayload{}, errInternal("discrepancia de integridad: el hash SHA-256 del archivo en almacenamiento no coincide", nil)
	}
	if _, seekErr := tmp.Seek(0, io.SeekStart); seekErr != nil {
		cleanupTmp()
		return DownloadPayload{}, errInternal("no se pudo rebobinar el archivo temporal de descarga", seekErr)
	}

	return DownloadPayload{
		Body:               &tempReadCloser{file: tmp, path: tmpPath},
		ContentType:        *row.ContentType,
		ContentDisposition: ContentDispositionAttachment(*row.OriginalFilename),
		ByteSize:           n,
		ContentSHA256:      actualSHA,
	}, nil
}
