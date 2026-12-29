package apiclient

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// --- Salud del servidor (sin credenciales ni acceso a BD) ---

// Healthz consulta GET /healthz sin enviar Authorization ni cookies.
func (c *Client) Healthz(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.buildURL("/healthz", nil), nil)
	if err != nil {
		return newLocalError(ErrCodeNetworkError, "no se pudo construir la petición /healthz", err)
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return newLocalError(ErrCodeNetworkError, fmt.Sprintf("error de conectividad con %s: %s", c.baseURL, sanitizeNetworkError(err, c.token)), err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decodeAPIError(resp)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// --- Auth & Claves ---

// GetMe consulta el perfil autenticado y sus membresías activas (GET /api/v1/auth/me).
func (c *Client) GetMe(ctx context.Context) (MeResponse, error) {
	var out MeResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/auth/me", nil, nil, &out)
	return out, err
}

// RegisterUserKey registra una clave pública Ed25519 para el usuario autenticado.
func (c *Client) RegisterUserKey(ctx context.Context, orgID, publicKey, label string) (UserKeySummary, error) {
	var out UserKeySummary
	path := fmt.Sprintf("/api/v1/orgs/%s/keys", pathSeg(orgID))
	body := map[string]string{
		"public_key": publicKey,
		"label":      label,
	}
	err := c.doJSON(ctx, http.MethodPost, path, nil, body, &out)
	return out, err
}

// ListUserKeys lista claves públicas Ed25519 de la organización.
func (c *Client) ListUserKeys(ctx context.Context, orgID string, all, activeOnly bool) ([]UserKeySummary, error) {
	q := url.Values{}
	if all {
		q.Set("all", "true")
	}
	if activeOnly {
		q.Set("active_only", "true")
	}
	var env itemsEnvelope[UserKeySummary]
	path := fmt.Sprintf("/api/v1/orgs/%s/keys", pathSeg(orgID))
	err := c.doJSON(ctx, http.MethodGet, path, q, nil, &env)
	return env.Items, err
}

// RevokeUserKey revoca una clave pública Ed25519 sin eliminarla.
func (c *Client) RevokeUserKey(ctx context.Context, orgID, keyID, reason string) (UserKeySummary, error) {
	var out UserKeySummary
	path := fmt.Sprintf("/api/v1/orgs/%s/keys/%s/revoke", pathSeg(orgID), pathSeg(keyID))
	body := map[string]string{}
	if strings.TrimSpace(reason) != "" {
		body["reason"] = strings.TrimSpace(reason)
	}
	err := c.doJSON(ctx, http.MethodPost, path, nil, body, &out)
	return out, err
}

// ListServerKeys consulta las claves públicas globales del servidor (solo lectura).
func (c *Client) ListServerKeys(ctx context.Context) ([]ServerKeySummary, error) {
	var env itemsEnvelope[ServerKeySummary]
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/server-keys", nil, nil, &env)
	return env.Items, err
}

// --- Repositorios ---

// CreateRepo crea un repositorio contractual en la organización.
func (c *Client) CreateRepo(ctx context.Context, orgID string, req CreateRepoRequest) (RepoSummary, error) {
	var out RepoSummary
	path := fmt.Sprintf("/api/v1/orgs/%s/repos", pathSeg(orgID))
	err := c.doJSON(ctx, http.MethodPost, path, nil, req, &out)
	return out, err
}

// ListRepos lista los repositorios de la organización.
func (c *Client) ListRepos(ctx context.Context, orgID string, includeArchived bool) ([]RepoSummary, error) {
	q := url.Values{}
	if includeArchived {
		q.Set("include_archived", "true")
	}
	var env itemsEnvelope[RepoSummary]
	path := fmt.Sprintf("/api/v1/orgs/%s/repos", pathSeg(orgID))
	err := c.doJSON(ctx, http.MethodGet, path, q, nil, &env)
	return env.Items, err
}

// GetRepo obtiene un repositorio por UUID.
func (c *Client) GetRepo(ctx context.Context, orgID, repoID string) (RepoSummary, error) {
	var out RepoSummary
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s", pathSeg(orgID), pathSeg(repoID))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// UpdateRepo actualiza metadatos o estado de archivo de un repositorio.
func (c *Client) UpdateRepo(ctx context.Context, orgID, repoID string, req UpdateRepoRequest) (RepoSummary, error) {
	var out RepoSummary
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s", pathSeg(orgID), pathSeg(repoID))
	err := c.doJSON(ctx, http.MethodPatch, path, nil, req, &out)
	return out, err
}

// --- Ramas, Tree Manifest y Blame ---

// CreateBranch crea una rama de trabajo no protegida.
func (c *Client) CreateBranch(ctx context.Context, orgID, repoID string, req CreateBranchRequest) (BranchSummary, error) {
	var out BranchSummary
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/branches", pathSeg(orgID), pathSeg(repoID))
	err := c.doJSON(ctx, http.MethodPost, path, nil, req, &out)
	return out, err
}

// ListBranches lista todas las ramas de un repositorio.
func (c *Client) ListBranches(ctx context.Context, orgID, repoID string) ([]BranchSummary, error) {
	var env itemsEnvelope[BranchSummary]
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/branches", pathSeg(orgID), pathSeg(repoID))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &env)
	return env.Items, err
}

// GetBranch obtiene los metadatos de una rama.
func (c *Client) GetBranch(ctx context.Context, orgID, repoID, branch string) (BranchSummary, error) {
	var out BranchSummary
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/branches/%s", pathSeg(orgID), pathSeg(repoID), pathSeg(branch))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// DeleteBranch elimina una rama no protegida.
func (c *Client) DeleteBranch(ctx context.Context, orgID, repoID, branch string) error {
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/branches/%s", pathSeg(orgID), pathSeg(repoID), pathSeg(branch))
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil, nil)
}

// GetBranchTree obtiene el tree manifest liviano del HEAD de la rama.
func (c *Client) GetBranchTree(ctx context.Context, orgID, repoID, branch string) (TreeManifest, error) {
	var out TreeManifest
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/branches/%s/tree", pathSeg(orgID), pathSeg(repoID), pathSeg(branch))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// GetBranchDocument lee un documento canónico completo desde HEAD de la rama.
func (c *Client) GetBranchDocument(ctx context.Context, orgID, repoID, branch, docKey string) (DocumentSnapshot, error) {
	var out DocumentSnapshot
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/branches/%s/documents/%s",
		pathSeg(orgID), pathSeg(repoID), pathSeg(branch), pathSeg(docKey))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// GetBranchRules lee el archivo .lexdag/rules.yaml vigente en HEAD de la rama.
func (c *Client) GetBranchRules(ctx context.Context, orgID, repoID, branch string) (RulesSnapshot, error) {
	var out RulesSnapshot
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/branches/%s/rules",
		pathSeg(orgID), pathSeg(repoID), pathSeg(branch))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// GetDocumentBlame consulta la atribución de documento o historial de una cláusula/preámbulo.
func (c *Client) GetDocumentBlame(ctx context.Context, orgID, repoID, branch, docKey, clauseID string, limit int) (DocumentBlameReport, error) {
	q := url.Values{}
	if strings.TrimSpace(clauseID) != "" {
		q.Set("clause_id", strings.TrimSpace(clauseID))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out DocumentBlameReport
	path := fmt.Sprintf(
		"/api/v1/orgs/%s/repos/%s/branches/%s/documents/%s/blame",
		pathSeg(orgID), pathSeg(repoID), pathSeg(branch), pathSeg(docKey),
	)
	err := c.doJSON(ctx, http.MethodGet, path, q, nil, &out)
	return out, err
}

// --- Confirmaciones ---

// CreateCommit envía una confirmación sobre una rama no protegida con CAS.
func (c *Client) CreateCommit(ctx context.Context, orgID, repoID, branch string, req CreateCommitRequest) (CommitDetail, error) {
	var out CommitDetail
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/branches/%s/commits", pathSeg(orgID), pathSeg(repoID), pathSeg(branch))
	err := c.doJSON(ctx, http.MethodPost, path, nil, req, &out)
	return out, err
}

// GetCommit obtiene el detalle de una confirmación.
func (c *Client) GetCommit(ctx context.Context, orgID, repoID, commitHash string) (CommitDetail, error) {
	var out CommitDetail
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/commits/%s", pathSeg(orgID), pathSeg(repoID), pathSeg(commitHash))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// VerifyCommit solicita al servidor la verificación histórica completa de un commit.
func (c *Client) VerifyCommit(ctx context.Context, orgID, repoID, commitHash string) (CommitVerifyReport, error) {
	var out CommitVerifyReport
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/commits/%s/verify", pathSeg(orgID), pathSeg(repoID), pathSeg(commitHash))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// --- Evidencias ---

// CreateClauseRefEvidence registra una evidencia de tipo clause_ref.
func (c *Client) CreateClauseRefEvidence(ctx context.Context, orgID, repoID string, req CreateClauseRefRequest) (EvidenceSummary, error) {
	var out EvidenceSummary
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/evidence/clause-refs", pathSeg(orgID), pathSeg(repoID))
	err := c.doJSON(ctx, http.MethodPost, path, nil, req, &out)
	return out, err
}

// UploadEvidenceFile sube una evidencia attachment o external_url mediante multipart/form-data.
func (c *Client) UploadEvidenceFile(ctx context.Context, orgID, repoID string, req UploadEvidenceRequest) (EvidenceSummary, error) {
	f, err := os.Open(req.FilePath) // #nosec G304 -- ruta proporcionada explícitamente por el usuario
	if err != nil {
		return EvidenceSummary{}, newLocalError("IO_ERROR", fmt.Sprintf("no se pudo abrir %q: %v", req.FilePath, err), err)
	}
	defer func() {
		_ = f.Close()
	}()

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	contentType := mw.FormDataContentType()
	done := make(chan struct{})

	// Cerrar pr y esperar la goroutine antes de que defer f.Close() cierre el archivo (orden LIFO).
	defer func() {
		_ = pr.Close()
		<-done
	}()

	go func() {
		defer close(done)
		writeField := func(name, value string) error {
			if strings.TrimSpace(value) == "" {
				return nil
			}
			return mw.WriteField(name, value)
		}
		var pipeErr error
		if pipeErr = writeField("kind", req.Kind); pipeErr == nil {
			pipeErr = writeField("title", req.Title)
		}
		if pipeErr == nil {
			pipeErr = writeField("description", req.Description)
		}
		if pipeErr == nil {
			pipeErr = writeField("source_url", req.SourceURL)
		}
		if pipeErr == nil {
			pipeErr = writeField("expected_sha256", req.ExpectedSHA256)
		}
		if pipeErr == nil {
			var part io.Writer
			part, pipeErr = mw.CreateFormFile("file", filepath.Base(req.FilePath))
			if pipeErr == nil {
				_, pipeErr = io.Copy(part, f)
			}
		}
		if pipeErr != nil {
			_ = mw.Close()
			_ = pw.CloseWithError(pipeErr)
			return
		}
		if closeErr := mw.Close(); closeErr != nil {
			_ = pw.CloseWithError(closeErr)
			return
		}
		_ = pw.Close()
	}()

	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/evidence/files", pathSeg(orgID), pathSeg(repoID))
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.buildURL(path, nil), pr)
	if err != nil {
		return EvidenceSummary{}, newLocalError(ErrCodeNetworkError, "no se pudo construir la petición multipart", err)
	}
	c.setCommonHeaders(httpReq)
	httpReq.Header.Set("Content-Type", contentType)
	httpReq.Header.Set("Accept", "application/json, application/problem+json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return EvidenceSummary{}, newLocalError(ErrCodeNetworkError, fmt.Sprintf("error de conectividad con %s: %s", c.baseURL, sanitizeNetworkError(err, c.token)), err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return EvidenceSummary{}, decodeAPIError(resp)
	}

	var out EvidenceSummary
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return EvidenceSummary{}, newLocalError(ErrCodeNetworkError, "el servidor devolvió una respuesta JSON inválida al subir evidencia", err)
	}
	return out, nil
}

// ListEvidence lista evidencias de un repositorio.
func (c *Client) ListEvidence(ctx context.Context, orgID, repoID, kind string, limit int) ([]EvidenceSummary, error) {
	q := url.Values{}
	if strings.TrimSpace(kind) != "" {
		q.Set("kind", strings.TrimSpace(kind))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var env itemsEnvelope[EvidenceSummary]
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/evidence", pathSeg(orgID), pathSeg(repoID))
	err := c.doJSON(ctx, http.MethodGet, path, q, nil, &env)
	return env.Items, err
}

// GetEvidence obtiene metadatos de una evidencia.
func (c *Client) GetEvidence(ctx context.Context, orgID, repoID, evidenceID string) (EvidenceSummary, error) {
	var out EvidenceSummary
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/evidence/%s", pathSeg(orgID), pathSeg(repoID), pathSeg(evidenceID))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// DownloadEvidenceFile transmite una evidencia hacia dst validando en streaming el SHA-256
// contra la cabecera X-LexDAG-Content-SHA256 antes de devolver éxito.
func (c *Client) DownloadEvidenceFile(ctx context.Context, orgID, repoID, evidenceID string, dst io.Writer) (DownloadResult, error) {
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/evidence/%s/download", pathSeg(orgID), pathSeg(repoID), pathSeg(evidenceID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.buildURL(path, nil), nil)
	if err != nil {
		return DownloadResult{}, newLocalError(ErrCodeNetworkError, "no se pudo construir la petición de descarga", err)
	}
	c.setCommonHeaders(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return DownloadResult{}, newLocalError(ErrCodeNetworkError, fmt.Sprintf("error de conectividad con %s: %s", c.baseURL, sanitizeNetworkError(err, c.token)), err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return DownloadResult{}, decodeAPIError(resp)
	}

	expected := strings.ToLower(strings.TrimSpace(resp.Header.Get("X-LexDAG-Content-SHA256")))
	if expected == "" {
		return DownloadResult{}, newLocalError(ErrCodeHashMismatch, "la respuesta del servidor no incluyó la cabecera X-LexDAG-Content-SHA256", nil)
	}

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(dst, hasher), resp.Body)
	if err != nil {
		return DownloadResult{}, newLocalError(ErrCodeNetworkError, "error al descargar el flujo binario de la evidencia", err)
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) != 1 {
		return DownloadResult{}, newLocalError(
			ErrCodeHashMismatch,
			fmt.Sprintf("el SHA-256 descargado no coincide: esperado %s, recibido %s", expected, actual),
			nil,
		)
	}

	return DownloadResult{
		ContentSHA256:      actual,
		ContentType:        resp.Header.Get("Content-Type"),
		ContentDisposition: resp.Header.Get("Content-Disposition"),
		ByteSize:           written,
	}, nil
}

// --- Propuestas de cambio (PRs) — sin reviews ni merge (HITL web-only) ---

// CreatePR abre un PR desde una rama de trabajo hacia main.
func (c *Client) CreatePR(ctx context.Context, orgID, repoID string, req CreatePRRequest) (PRDetail, error) {
	var out PRDetail
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs", pathSeg(orgID), pathSeg(repoID))
	err := c.doJSON(ctx, http.MethodPost, path, nil, req, &out)
	return out, err
}

// ListPRs lista propuestas de cambio de un repositorio.
func (c *Client) ListPRs(ctx context.Context, orgID, repoID, status string, limit int) ([]PRSummary, error) {
	q := url.Values{}
	if strings.TrimSpace(status) != "" {
		q.Set("status", strings.TrimSpace(status))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var env itemsEnvelope[PRSummary]
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs", pathSeg(orgID), pathSeg(repoID))
	err := c.doJSON(ctx, http.MethodGet, path, q, nil, &env)
	return env.Items, err
}

// GetPR obtiene el detalle completo de un PR.
func (c *Client) GetPR(ctx context.Context, orgID, repoID, prID string) (PRDetail, error) {
	var out PRDetail
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs/%s", pathSeg(orgID), pathSeg(repoID), pathSeg(prID))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// UpdatePR actualiza título, descripción o cierra un PR abierto.
func (c *Client) UpdatePR(ctx context.Context, orgID, repoID, prID string, req UpdatePRRequest) (PRSummary, error) {
	var out PRSummary
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs/%s", pathSeg(orgID), pathSeg(repoID), pathSeg(prID))
	err := c.doJSON(ctx, http.MethodPatch, path, nil, req, &out)
	return out, err
}

// GetPRDiff obtiene el diff estructural y conflictos potenciales del PR.
func (c *Client) GetPRDiff(ctx context.Context, orgID, repoID, prID string) (PRDiffReport, error) {
	var out PRDiffReport
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs/%s/diff", pathSeg(orgID), pathSeg(repoID), pathSeg(prID))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// SyncPR sincroniza la rama origen del PR con main.
func (c *Client) SyncPR(ctx context.Context, orgID, repoID, prID string) (SyncResult, error) {
	var out SyncResult
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs/%s/sync", pathSeg(orgID), pathSeg(repoID), pathSeg(prID))
	err := c.doJSON(ctx, http.MethodPost, path, nil, nil, &out)
	return out, err
}

// AddPRCitation añade una cita verificable para la Compuerta 1.
func (c *Client) AddPRCitation(ctx context.Context, orgID, repoID, prID string, req AddCitationRequest) (CitationSummary, error) {
	var out CitationSummary
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs/%s/citations", pathSeg(orgID), pathSeg(repoID), pathSeg(prID))
	err := c.doJSON(ctx, http.MethodPost, path, nil, req, &out)
	return out, err
}

// ListPRCitations lista las citas vinculadas a un PR.
func (c *Client) ListPRCitations(ctx context.Context, orgID, repoID, prID string) ([]CitationSummary, error) {
	var env itemsEnvelope[CitationSummary]
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs/%s/citations", pathSeg(orgID), pathSeg(repoID), pathSeg(prID))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &env)
	return env.Items, err
}

// DeletePRCitation elimina una cita de un PR abierto.
func (c *Client) DeletePRCitation(ctx context.Context, orgID, repoID, prID, citationID string) error {
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs/%s/citations/%s", pathSeg(orgID), pathSeg(repoID), pathSeg(prID), pathSeg(citationID))
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil, nil)
}

// GetPRChecks consulta las verificaciones del par vigente (solo lectura).
func (c *Client) GetPRChecks(ctx context.Context, orgID, repoID, prID string) (PRChecksSnapshot, error) {
	var out PRChecksSnapshot
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs/%s/checks", pathSeg(orgID), pathSeg(repoID), pathSeg(prID))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// RetryPRChecks solicita explícitamente re-ejecutar las verificaciones determinísticas.
func (c *Client) RetryPRChecks(ctx context.Context, orgID, repoID, prID string) (RetryChecksResult, error) {
	var out RetryChecksResult
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs/%s/checks/retry", pathSeg(orgID), pathSeg(repoID), pathSeg(prID))
	err := c.doJSON(ctx, http.MethodPost, path, nil, nil, &out)
	return out, err
}

// GetPRGates consulta la evaluación de las 4 Compuertas de Fusión (solo lectura).
func (c *Client) GetPRGates(ctx context.Context, orgID, repoID, prID string) (MergeGatesReport, error) {
	var out MergeGatesReport
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs/%s/gates", pathSeg(orgID), pathSeg(repoID), pathSeg(prID))
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

// --- Búsqueda RAG híbrida ---

// Search ejecuta una búsqueda híbrida, fts o vector sobre el HEAD de una rama.
func (c *Client) Search(ctx context.Context, orgID, repoID string, req SearchRequest) (SearchResponse, error) {
	var out SearchResponse
	path := fmt.Sprintf("/api/v1/orgs/%s/repos/%s/search", pathSeg(orgID), pathSeg(repoID))
	err := c.doJSON(ctx, http.MethodPost, path, nil, req, &out)
	return out, err
}
