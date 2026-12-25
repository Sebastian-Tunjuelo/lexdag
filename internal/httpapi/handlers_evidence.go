package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
)

const (
	multipartEnvelopeMarginBytes int64 = 64 << 10 // 64 KiB para boundaries y campos de formulario
	maxMultipartFieldBytes       int64 = 8 << 10  // 8 KiB por campo textual
	binaryReadTimeout                  = 60 * time.Second
	binaryWriteTimeout                 = 60 * time.Second
)

type createClauseRefInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	Body   struct {
		Title         string `json:"title" minLength:"1" maxLength:"200" doc:"Título descriptivo de la evidencia."`
		Description   string `json:"description,omitempty" maxLength:"2000" doc:"Descripción opcional."`
		RefCommitHash string `json:"ref_commit_hash" doc:"Hash SHA-256 del commit inmutable."`
		RefDocKey     string `json:"ref_doc_key" doc:"doc_key canónico del documento referenciado."`
		RefClauseID   string `json:"ref_clause_id" doc:"ID de cláusula o 'preambulo'."`
	}
}

type evidenceOutput struct {
	Body evidence.EvidenceSummary
}

type listEvidenceInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	Kind   string `query:"kind" doc:"Filtro opcional: clause_ref, attachment o external_url."`
	Limit  int    `query:"limit" doc:"Límite máximo de resultados (1..100, por defecto 50)."`
}

type listEvidenceOutput struct {
	Body struct {
		Items []evidence.EvidenceSummary `json:"items"`
	}
}

type getEvidenceInput struct {
	OrgID      string `path:"orgId" doc:"UUID de la organización."`
	RepoID     string `path:"repoId" doc:"UUID del repositorio."`
	EvidenceID string `path:"evidenceId" doc:"UUID de la evidencia."`
}

func (s *Server) registerEvidenceRoutes() {
	huma.Register(s.API, huma.Operation{
		OperationID:   "org-evidence-clause-ref-create",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/repos/{repoId}/evidence/clause-refs",
		Summary:       "Registrar una evidencia trazable de tipo clause_ref sobre un commit existente",
		Tags:          []string{"Evidencias"},
		DefaultStatus: http.StatusCreated,
		MaxBodyBytes:  s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeEvidenceWrite),
		},
	}, func(ctx context.Context, in *createClauseRefInput) (*evidenceOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		created, err := s.evidenceSvc.CreateClauseRef(ctx, orgCtx, repoID, evidence.CreateClauseRefInput{
			Title:         in.Body.Title,
			Description:   in.Body.Description,
			RefCommitHash: in.Body.RefCommitHash,
			RefDocKey:     in.Body.RefDocKey,
			RefClauseID:   in.Body.RefClauseID,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &evidenceOutput{Body: created}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-evidence-list",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}/evidence",
		Summary:      "Listar evidencias trazables de un repositorio",
		Tags:         []string{"Evidencias"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *listEvidenceInput) (*listEvidenceOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		items, err := s.evidenceSvc.List(ctx, orgCtx, repoID, evidence.ListFilter{
			Kind:  in.Kind,
			Limit: in.Limit,
		})
		if err != nil {
			return nil, MapError(err)
		}
		out := &listEvidenceOutput{}
		out.Body.Items = items
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-evidence-get",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}/evidence/{evidenceId}",
		Summary:      "Consultar metadatos verificables de una evidencia (sin exponer blob_key)",
		Tags:         []string{"Evidencias"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *getEvidenceInput) (*evidenceOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		evidenceID, err := parseRepoUUID(in.EvidenceID)
		if err != nil {
			return nil, err
		}
		item, err := s.evidenceSvc.Get(ctx, orgCtx, repoID, evidenceID)
		if err != nil {
			return nil, MapError(err)
		}
		return &evidenceOutput{Body: item}, nil
	})

	// Carga multipart/form-data directa en chi (fuera de Huma v2) con margen de 64 KiB para el envelope.
	s.Router.With(
		MaxBodyBytes(s.cfg.MaxEvidenceBytes+multipartEnvelopeMarginBytes),
		RequireAuth(s.authSvc),
		RateLimitByPrincipal(s.principalLimiter),
		RequireOrgScope(s.authSvc, governance.ScopeEvidenceWrite),
	).Post("/api/v1/orgs/{orgId}/repos/{repoId}/evidence/files", s.handleUploadEvidenceFile)

	// Descarga binaria directa en chi con Content-Disposition: attachment y verificación SHA-256.
	s.Router.With(
		RequireAuth(s.authSvc),
		RateLimitByPrincipal(s.principalLimiter),
		RequireOrgScope(s.authSvc, governance.ScopeRepoRead),
	).Get("/api/v1/orgs/{orgId}/repos/{repoId}/evidence/{evidenceId}/download", s.handleDownloadEvidenceFile)
}

func (s *Server) handleUploadEvidenceFile(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(binaryReadTimeout))

	orgCtx, ok := OrgContextFromContext(r.Context())
	if !ok {
		WriteProblem(w, MapError(auth.ErrUnauthorized))
		return
	}
	repoID, err := parseRepoUUID(chi.URLParam(r, "repoId"))
	if err != nil {
		WriteProblem(w, MapError(err))
		return
	}

	mediaType, _, mimeErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mimeErr != nil || !strings.EqualFold(mediaType, "multipart/form-data") {
		WriteProblem(w, NewProblem(http.StatusBadRequest, "INVALID_REQUEST", "la petición debe usar Content-Type: multipart/form-data"))
		return
	}

	mr, err := r.MultipartReader()
	if err != nil {
		WriteProblem(w, NewProblem(http.StatusBadRequest, "INVALID_REQUEST", "cuerpo multipart/form-data inválido"))
		return
	}

	var (
		kind                string
		title               string
		description         string
		sourceURL           string
		expectedSHA256      string
		filename            string
		declaredContentType string
		hasFile             bool
		tmpFile             *os.File
		tmpPath             string
	)
	defer func() {
		if tmpFile != nil {
			_ = tmpFile.Close()
		}
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(nextErr, &maxBytesErr) {
				WriteProblem(w, NewProblem(http.StatusRequestEntityTooLarge, "INVALID_REQUEST", "el cuerpo multipart excede el tamaño máximo permitido"))
				return
			}
			WriteProblem(w, NewProblem(http.StatusBadRequest, "INVALID_REQUEST", "error al leer partes del formulario multipart"))
			return
		}

		formName := part.FormName()
		if formName == "file" {
			if hasFile {
				_ = part.Close()
				WriteProblem(w, NewProblem(http.StatusBadRequest, "INVALID_REQUEST", "se recibió más de una parte 'file' en la petición"))
				return
			}
			hasFile = true
			filename = part.FileName()
			declaredContentType = part.Header.Get("Content-Type")

			f, tmpErr := os.CreateTemp("", "lexdag-upload-*")
			if tmpErr != nil {
				_ = part.Close()
				WriteProblem(w, NewProblem(http.StatusInternalServerError, "INTERNAL_ERROR", "no se pudo preparar el archivo temporal de carga"))
				return
			}
			tmpFile = f
			tmpPath = f.Name()

			limited := io.LimitReader(part, s.cfg.MaxEvidenceBytes+1)
			buf := make([]byte, 32*1024)
			written, copyErr := io.CopyBuffer(tmpFile, limited, buf)
			_ = part.Close()
			if copyErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(copyErr, &maxBytesErr) {
					WriteProblem(w, NewProblem(http.StatusRequestEntityTooLarge, "INVALID_REQUEST", "el archivo de evidencia excede el tamaño máximo permitido"))
					return
				}
				WriteProblem(w, NewProblem(http.StatusBadRequest, "INVALID_REQUEST", "error al recibir el archivo de evidencia"))
				return
			}
			if written > s.cfg.MaxEvidenceBytes {
				WriteProblem(w, NewProblem(http.StatusRequestEntityTooLarge, "INVALID_REQUEST", "el archivo de evidencia excede el tamaño máximo permitido"))
				return
			}
			continue
		}

		rawVal, readErr := io.ReadAll(io.LimitReader(part, maxMultipartFieldBytes+1))
		_ = part.Close()
		if readErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(readErr, &maxBytesErr) {
				WriteProblem(w, NewProblem(http.StatusRequestEntityTooLarge, "INVALID_REQUEST", "el cuerpo multipart excede el tamaño máximo permitido"))
				return
			}
			WriteProblem(w, NewProblem(http.StatusBadRequest, "INVALID_REQUEST", "error al leer campo de formulario"))
			return
		}
		if int64(len(rawVal)) > maxMultipartFieldBytes {
			WriteProblem(w, NewProblem(http.StatusRequestEntityTooLarge, "INVALID_REQUEST", "un campo de formulario excede el tamaño máximo permitido"))
			return
		}
		val := string(rawVal)
		switch formName {
		case "kind":
			kind = val
		case "title":
			title = val
		case "description":
			description = val
		case "source_url":
			sourceURL = val
		case "expected_sha256":
			expectedSHA256 = val
		}
	}

	if !hasFile || tmpFile == nil {
		WriteProblem(w, NewProblem(http.StatusUnprocessableEntity, "VALIDATION_ERROR", "la parte 'file' es obligatoria"))
		return
	}
	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		WriteProblem(w, NewProblem(http.StatusInternalServerError, "INTERNAL_ERROR", "no se pudo rebobinar el archivo de carga"))
		return
	}

	created, err := s.evidenceSvc.CreateFileEvidence(r.Context(), orgCtx, repoID, evidence.CreateFileEvidenceInput{
		Kind:                kind,
		Title:               title,
		Description:         description,
		SourceURL:           sourceURL,
		ExpectedSHA256:      expectedSHA256,
		Filename:            filename,
		DeclaredContentType: declaredContentType,
		Body:                tmpFile,
	})
	if err != nil {
		WriteProblem(w, MapError(err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(created)
}

func (s *Server) handleDownloadEvidenceFile(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(binaryWriteTimeout))

	orgCtx, ok := OrgContextFromContext(r.Context())
	if !ok {
		WriteProblem(w, MapError(auth.ErrUnauthorized))
		return
	}
	repoID, err := parseRepoUUID(chi.URLParam(r, "repoId"))
	if err != nil {
		WriteProblem(w, MapError(err))
		return
	}
	evidenceID, err := parseRepoUUID(chi.URLParam(r, "evidenceId"))
	if err != nil {
		WriteProblem(w, MapError(err))
		return
	}

	payload, err := s.evidenceSvc.OpenDownload(r.Context(), orgCtx, repoID, evidenceID)
	if err != nil {
		WriteProblem(w, MapError(err))
		return
	}
	defer func() {
		_ = payload.Body.Close()
	}()

	h := w.Header()
	h.Set("Content-Type", payload.ContentType)
	h.Set("Content-Disposition", payload.ContentDisposition)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "no-store")
	h.Set("X-LexDAG-Content-SHA256", payload.ContentSHA256)
	h.Set("Content-Length", formatInt64(payload.ByteSize))

	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, payload.Body)
}

func formatInt64(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
