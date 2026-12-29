package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/google/uuid"
)

type evidenceFixture struct {
	*integrationFixture
	blobStore blobs.BlobStore
	memStore  *blobs.MemoryStore
	evSvc     *evidence.Service
	evSrv     *Server
	maxBytes  int64
}

func newEvidenceFixture(t *testing.T, maxBytes int64, forceMemory bool) *evidenceFixture {
	t.Helper()
	f := newIntegrationFixture(t)
	if maxBytes <= 0 {
		maxBytes = 256 << 10
	}

	var (
		store    blobs.BlobStore
		memStore *blobs.MemoryStore
	)
	endpoint := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_ENDPOINT"))
	bucket := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_BUCKET"))
	accessKey := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_ACCESS_KEY_ID"))
	secretKey := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_SECRET_ACCESS_KEY"))
	region := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_REGION"))
	if !forceMemory && endpoint != "" && bucket != "" && accessKey != "" && secretKey != "" {
		s3Store, err := blobs.NewS3Store(context.Background(), blobs.S3Config{
			Endpoint:        endpoint,
			Region:          region,
			Bucket:          bucket,
			AccessKeyID:     accessKey,
			SecretAccessKey: secretKey,
			UsePathStyle:    true,
		})
		if err != nil {
			t.Fatalf("NewS3Store: %v", err)
		}
		if err := s3Store.EnsureBucket(context.Background()); err != nil {
			t.Fatalf("EnsureBucket: %v", err)
		}
		store = s3Store
	} else {
		memStore = blobs.NewMemoryStore()
		store = memStore
	}

	evSvc, err := evidence.NewService(f.pool, store, f.kp.PrivateKey, evidence.ServiceOptions{
		MaxBytes: maxBytes,
		Clock: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.now
		},
	})
	if err != nil {
		t.Fatalf("evidence.NewService: %v", err)
	}

	evSrv, err := NewServer(ServerConfig{
		AllowedOrigins:   []string{testOrigin},
		CookieSecure:     false,
		EnableDocs:       true,
		MaxEvidenceBytes: maxBytes,
		IPRateLimiter:    NewRateLimiter(1000, 1000, nil),
		PreAuthIPLimiter: NewRateLimiter(1000, 1000, nil),
		PrincipalLimiter: NewRateLimiter(1000, 1000, nil),
		ParseRateLimiter: NewRateLimiter(1000, 1000, nil),
	}, f.authSvc, f.repoSvc, evSvc, nil)
	if err != nil {
		t.Fatalf("NewServer(evidence): %v", err)
	}

	return &evidenceFixture{
		integrationFixture: f,
		blobStore:          store,
		memStore:           memStore,
		evSvc:              evSvc,
		evSrv:              evSrv,
		maxBytes:           maxBytes,
	}
}

func (ef *evidenceFixture) sendJSONEv(t *testing.T, method, path string, payload any, bearer string, cookie *http.Cookie, withCSRF bool) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if payload != nil {
		if err := json.NewEncoder(&buf).Encode(payload); err != nil {
			t.Fatalf("encode JSON: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if withCSRF {
		req.Header.Set("Origin", testOrigin)
		req.Header.Set(CSRFHeader, CSRFHeaderValue)
	}
	rec := httptest.NewRecorder()
	ef.evSrv.Router.ServeHTTP(rec, req)
	return rec
}

func (ef *evidenceFixture) sendMultipart(
	t *testing.T,
	path string,
	fields map[string]string,
	filename string,
	partContentType string,
	fileData []byte,
	bearer string,
	cookie *http.Cookie,
	withCSRF bool,
) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("WriteField(%s): %v", k, err)
		}
	}
	if filename != "" {
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
		if partContentType != "" {
			h.Set("Content-Type", partContentType)
		}
		pw, err := mw.CreatePart(h)
		if err != nil {
			t.Fatalf("CreatePart: %v", err)
		}
		if _, err := pw.Write(fileData); err != nil {
			t.Fatalf("Write file part: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("multipart close: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if withCSRF {
		req.Header.Set("Origin", testOrigin)
		req.Header.Set(CSRFHeader, CSRFHeaderValue)
	}
	rec := httptest.NewRecorder()
	ef.evSrv.Router.ServeHTTP(rec, req)
	return rec
}

func (ef *evidenceFixture) setupRepoWithCommit(t *testing.T, orgID uuid.UUID, cookie *http.Cookie) (repoID string, commitHash string) {
	t.Helper()
	rec := ef.sendJSONEv(t, http.MethodPost, "/api/v1/orgs/"+orgID.String()+"/repos", map[string]any{
		"slug": "ev-repo-" + uuid.NewString()[:8],
		"name": "Repo Evidencias",
	}, "", cookie, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("crear repo falló: %d %s", rec.Code, rec.Body.String())
	}
	var createdRepo struct {
		ID             string `json:"id"`
		HeadCommitHash string `json:"head_commit_hash"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createdRepo); err != nil {
		t.Fatalf("unmarshal repo: %v", err)
	}

	brRec := ef.sendJSONEv(t, http.MethodPost, "/api/v1/orgs/"+orgID.String()+"/repos/"+createdRepo.ID+"/branches", map[string]any{
		"name":        "borrador",
		"from_branch": "main",
	}, "", cookie, true)
	if brRec.Code != http.StatusCreated {
		t.Fatalf("crear rama falló: %d %s", brRec.Code, brRec.Body.String())
	}

	doc := "---\n" +
		"doc_key: csa-cloud\n" +
		"title: Acuerdo CSA Demo\n" +
		"doc_type: csa\n" +
		"---\n" +
		"Texto de preámbulo verificable.\n\n" +
		"## 1. Objeto {#objeto}\n\n" +
		"Prestación de servicios en la nube.\n"

	cRec := ef.sendJSONEv(t, http.MethodPost, "/api/v1/orgs/"+orgID.String()+"/repos/"+createdRepo.ID+"/branches/borrador/commits", map[string]any{
		"expected_parent_hash": createdRepo.HeadCommitHash,
		"message":              "Commit inicial con preámbulo y cláusula objeto",
		"documents":            []map[string]string{{"markdown": doc}},
	}, "", cookie, true)
	if cRec.Code != http.StatusCreated {
		t.Fatalf("crear commit falló: %d %s", cRec.Code, cRec.Body.String())
	}
	var createdCommit struct {
		CommitHash string `json:"commit_hash"`
	}
	if err := json.Unmarshal(cRec.Body.Bytes(), &createdCommit); err != nil {
		t.Fatalf("unmarshal commit: %v", err)
	}
	return createdRepo.ID, createdCommit.CommitHash
}

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestRF3_RF4_RF5_EvidenceEndpoints(t *testing.T) {
	const testMaxBytes int64 = 16 << 10 // 16 KiB para probar borde exacto y 413 rápidamente
	ef := newEvidenceFixture(t, testMaxBytes, false)

	orgA := ef.createOrg(t, "ev-org-a")
	orgB := ef.createOrg(t, "ev-org-b")
	const pw = "PasswordSegura2026!"

	owner, ownerEmail := ef.createUser(t, "ev-owner", pw, true)
	viewer, viewerEmail := ef.createUser(t, "ev-viewer", pw, true)
	orgBOwner, orgBOwnerEmail := ef.createUser(t, "ev-ownerb", pw, true)
	ef.addMember(t, orgA.ID, owner.ID, "owner")
	ef.addMember(t, orgA.ID, viewer.ID, "viewer")
	ef.addMember(t, orgB.ID, orgBOwner.ID, "owner")

	ownerCookie := ef.login(t, ownerEmail, pw)
	viewerCookie := ef.login(t, viewerEmail, pw)
	orgBCookie := ef.login(t, orgBOwnerEmail, pw)

	repoID, commitHash := ef.setupRepoWithCommit(t, orgA.ID, ownerCookie)
	basePath := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoID + "/evidence"

	var clauseRefID, attachmentID, extURLID string
	attachmentData := []byte("Resumen de prueba sin PII.\n")
	attachmentSHA := shaHex(attachmentData)

	t.Run("RF-3: alta clause_ref (clausula, preambulo, regex invalido y clausula inexistente)", func(t *testing.T) {
		rec := ef.sendJSONEv(t, http.MethodPost, basePath+"/clause-refs", map[string]any{
			"title":           "Cláusula objeto",
			"ref_commit_hash": commitHash,
			"ref_doc_key":     "csa-cloud",
			"ref_clause_id":   "objeto",
		}, "", ownerCookie, true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("clause_ref válido falló: %d %s", rec.Code, rec.Body.String())
		}
		var out evidence.EvidenceSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal clause_ref: %v", err)
		}
		clauseRefID = out.ID.String()
		if out.Kind != "clause_ref" || out.Downloadable || len(out.ContentSHA256) != 64 {
			t.Fatalf("respuesta clause_ref inesperada: %+v", out)
		}

		// Preámbulo exacto.
		recPre := ef.sendJSONEv(t, http.MethodPost, basePath+"/clause-refs", map[string]any{
			"title":           "Referencia preámbulo",
			"ref_commit_hash": commitHash,
			"ref_doc_key":     "csa-cloud",
			"ref_clause_id":   "preambulo",
		}, "", ownerCookie, true)
		if recPre.Code != http.StatusCreated {
			t.Fatalf("clause_ref preambulo falló: %d %s", recPre.Code, recPre.Body.String())
		}

		// Regex inválido -> 422.
		recBad := ef.sendJSONEv(t, http.MethodPost, basePath+"/clause-refs", map[string]any{
			"title":           "ID inválido",
			"ref_commit_hash": commitHash,
			"ref_doc_key":     "csa-cloud",
			"ref_clause_id":   "MAYUSCULAS!",
		}, "", ownerCookie, true)
		assertProblemCode(t, recBad, http.StatusUnprocessableEntity, "VALIDATION_ERROR")

		// Cláusula inexistente -> 422.
		recMiss := ef.sendJSONEv(t, http.MethodPost, basePath+"/clause-refs", map[string]any{
			"title":           "Cláusula ausente",
			"ref_commit_hash": commitHash,
			"ref_doc_key":     "csa-cloud",
			"ref_clause_id":   "no-existe",
		}, "", ownerCookie, true)
		assertProblemCode(t, recMiss, http.StatusUnprocessableEntity, "VALIDATION_ERROR")
	})

	t.Run("RF-3: alta attachment y external_url, MIME, expected_sha256, borde exacto MaxEvidenceBytes y 413", func(t *testing.T) {
		// attachment válido con expected_sha256 correcto.
		rec := ef.sendMultipart(t, basePath+"/files", map[string]string{
			"kind":            "attachment",
			"title":           "Nota auditoría",
			"expected_sha256": attachmentSHA,
		}, "reporte-secreto.txt", "text/plain", attachmentData, "", ownerCookie, true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("attachment válido falló: %d %s", rec.Code, rec.Body.String())
		}
		var out evidence.EvidenceSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal attachment: %v", err)
		}
		attachmentID = out.ID.String()
		if out.ContentSHA256 != attachmentSHA || !out.Downloadable || out.ContentType == nil || *out.ContentType != "text/plain" {
			t.Fatalf("attachment inesperado: %+v", out)
		}

		// external_url válido (https:// + copia verificable).
		mdData := []byte("# Copia externa\n\nSin HTML activo.\n")
		recExt := ef.sendMultipart(t, basePath+"/files", map[string]string{
			"kind":       "external_url",
			"title":      "Política pública",
			"source_url": "https://ejemplo.org/politica-demo",
		}, "politica.md", "text/markdown", mdData, "", ownerCookie, true)
		if recExt.Code != http.StatusCreated {
			t.Fatalf("external_url válido falló: %d %s", recExt.Code, recExt.Body.String())
		}
		var extOut evidence.EvidenceSummary
		if err := json.Unmarshal(recExt.Body.Bytes(), &extOut); err != nil {
			t.Fatalf("unmarshal external_url: %v", err)
		}
		extURLID = extOut.ID.String()
		if extOut.ContentType == nil || *extOut.ContentType != "text/markdown" {
			t.Fatalf("esperaba text/markdown, obtuve: %+v", extOut)
		}

		// JSON válido.
		recJSON := ef.sendMultipart(t, basePath+"/files", map[string]string{
			"kind":  "attachment",
			"title": "Reporte JSON",
		}, "datos.json", "application/json", []byte(`{"estado":"conforme"}`), "", ownerCookie, true)
		if recJSON.Code != http.StatusCreated {
			t.Fatalf("JSON válido falló: %d %s", recJSON.Code, recJSON.Body.String())
		}

		// Rechazo expected_sha256 discrepante -> 422.
		recSHA := ef.sendMultipart(t, basePath+"/files", map[string]string{
			"kind":            "attachment",
			"title":           "Hash malo",
			"expected_sha256": strings.Repeat("0", 64),
		}, "nota.txt", "text/plain", attachmentData, "", ownerCookie, true)
		assertProblemCode(t, recSHA, http.StatusUnprocessableEntity, "VALIDATION_ERROR")

		// Rechazo MIME HTML y SVG -> 422.
		recHTML := ef.sendMultipart(t, basePath+"/files", map[string]string{
			"kind":  "attachment",
			"title": "HTML prohibido",
		}, "mal.html", "text/html", []byte("<!DOCTYPE html><html></html>"), "", ownerCookie, true)
		assertProblemCode(t, recHTML, http.StatusUnprocessableEntity, "VALIDATION_ERROR")

		// Rechazo external_url con http:// -> 422.
		recHTTP := ef.sendMultipart(t, basePath+"/files", map[string]string{
			"kind":       "external_url",
			"title":      "URL insegura",
			"source_url": "http://ejemplo.org/insegura",
		}, "copia.txt", "text/plain", attachmentData, "", ownerCookie, true)
		assertProblemCode(t, recHTTP, http.StatusUnprocessableEntity, "VALIDATION_ERROR")

		// Archivo exactamente igual a MaxEvidenceBytes (+ envelope multipart <= 64 KiB) DEBE aceptarse.
		exactData := bytes.Repeat([]byte("A"), int(testMaxBytes))
		recExact := ef.sendMultipart(t, basePath+"/files", map[string]string{
			"kind":  "attachment",
			"title": "Borde exacto",
		}, "exacto.txt", "text/plain", exactData, "", ownerCookie, true)
		if recExact.Code != http.StatusCreated {
			t.Fatalf("archivo exacto de MaxEvidenceBytes debía aceptarse (201), obtuve %d: %s", recExact.Code, recExact.Body.String())
		}

		// Archivo MaxEvidenceBytes + 1 -> 413 INVALID_REQUEST.
		overData := bytes.Repeat([]byte("A"), int(testMaxBytes)+1)
		recOver := ef.sendMultipart(t, basePath+"/files", map[string]string{
			"kind":  "attachment",
			"title": "Sobredimensionado",
		}, "grande.txt", "text/plain", overData, "", ownerCookie, true)
		assertProblemCode(t, recOver, http.StatusRequestEntityTooLarge, "INVALID_REQUEST")
	})

	t.Run("RF-4: listado con filtros, consulta sin blob_key y descarga binaria segura", func(t *testing.T) {
		listRec := ef.sendJSONEv(t, http.MethodGet, basePath+"?kind=external_url&limit=10", nil, "", viewerCookie, false)
		if listRec.Code != http.StatusOK {
			t.Fatalf("listado falló: %d %s", listRec.Code, listRec.Body.String())
		}
		var listOut struct {
			Items []evidence.EvidenceSummary `json:"items"`
		}
		if err := json.Unmarshal(listRec.Body.Bytes(), &listOut); err != nil {
			t.Fatalf("unmarshal list: %v", err)
		}
		if len(listOut.Items) != 1 || listOut.Items[0].ID.String() != extURLID {
			t.Fatalf("filtro kind=external_url inesperado: %+v", listOut.Items)
		}

		getRec := ef.sendJSONEv(t, http.MethodGet, basePath+"/"+attachmentID, nil, "", viewerCookie, false)
		if getRec.Code != http.StatusOK {
			t.Fatalf("get evidence falló: %d %s", getRec.Code, getRec.Body.String())
		}
		if strings.Contains(getRec.Body.String(), "blob_key") {
			t.Fatalf("la respuesta JSON no debe exponer blob_key: %s", getRec.Body.String())
		}

		dlRec := ef.sendJSONEv(t, http.MethodGet, basePath+"/"+attachmentID+"/download", nil, "", viewerCookie, false)
		if dlRec.Code != http.StatusOK {
			t.Fatalf("descarga falló: %d %s", dlRec.Code, dlRec.Body.String())
		}
		if !bytes.Equal(dlRec.Body.Bytes(), attachmentData) {
			t.Fatalf("bytes descargados no coinciden")
		}
		if cd := dlRec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") {
			t.Fatalf("falta Content-Disposition: attachment: %q", cd)
		}
		if dlRec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("falta X-Content-Type-Options: nosniff")
		}
		if dlRec.Header().Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
			t.Fatalf("CSP inesperada: %q", dlRec.Header().Get("Content-Security-Policy"))
		}
		if dlRec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("falta Cache-Control: no-store")
		}
		if dlRec.Header().Get("X-LexDAG-Content-SHA256") != attachmentSHA {
			t.Fatalf("X-LexDAG-Content-SHA256 inesperado: %q", dlRec.Header().Get("X-LexDAG-Content-SHA256"))
		}

		// Descargar clause_ref -> 422 VALIDATION_ERROR.
		dlRefRec := ef.sendJSONEv(t, http.MethodGet, basePath+"/"+clauseRefID+"/download", nil, "", viewerCookie, false)
		assertProblemCode(t, dlRefRec, http.StatusUnprocessableEntity, "VALIDATION_ERROR")
	})

	t.Run("RF-5: RBAC viewer/pat_agent, CSRF 403 en multipart, cross-tenant 404 y VerifyOrgAuditChain sin privacidad filtrada", func(t *testing.T) {
		// Sin credenciales -> 401.
		unauthRec := ef.sendJSONEv(t, http.MethodGet, basePath, nil, "", nil, false)
		assertProblemCode(t, unauthRec, http.StatusUnauthorized, "UNAUTHORIZED")

		// viewer no puede crear evidencias -> 403 FORBIDDEN.
		viewerPost := ef.sendMultipart(t, basePath+"/files", map[string]string{
			"kind":  "attachment",
			"title": "Viewer no debe subir",
		}, "nota.txt", "text/plain", attachmentData, "", viewerCookie, true)
		assertProblemCode(t, viewerPost, http.StatusForbidden, "FORBIDDEN")

		// Cookie sin CSRF en multipart -> 403 CSRF_VALIDATION_FAILED.
		csrfRec := ef.sendMultipart(t, basePath+"/files", map[string]string{
			"kind":  "attachment",
			"title": "Sin CSRF",
		}, "nota.txt", "text/plain", attachmentData, "", ownerCookie, false)
		assertProblemCode(t, csrfRec, http.StatusForbidden, "CSRF_VALIDATION_FAILED")

		// PAT kind=agent con evidence:write sí puede crear evidencias.
		agentPAT := ef.createPATViaHTTP(t, ownerCookie, orgA.ID.String(), "agente-ev", "agent", []string{"repo:read", "evidence:write"})
		agentRec := ef.sendMultipart(t, basePath+"/files", map[string]string{
			"kind":  "attachment",
			"title": "Evidencia agente",
		}, "agente.txt", "text/plain", []byte("hallazgo sintetico"), agentPAT, nil, false)
		if agentRec.Code != http.StatusCreated {
			t.Fatalf("pat_agent con evidence:write debía poder subir evidencia, obtuve %d: %s", agentRec.Code, agentRec.Body.String())
		}

		// Cross-tenant (orgB sobre orgA) -> 404 RESOURCE_NOT_FOUND.
		crossGet := ef.sendJSONEv(t, http.MethodGet, basePath+"/"+attachmentID, nil, "", orgBCookie, false)
		assertProblemCode(t, crossGet, http.StatusNotFound, "RESOURCE_NOT_FOUND")
		crossDL := ef.sendJSONEv(t, http.MethodGet, basePath+"/"+attachmentID+"/download", nil, "", orgBCookie, false)
		assertProblemCode(t, crossDL, http.StatusNotFound, "RESOURCE_NOT_FOUND")

		// Cadena de auditoría intacta y sin original_filename ni source_url en metadata.
		if err := postgres.VerifyOrgAuditChain(context.Background(), ef.pool, orgA.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain falló: %v", err)
		}
		tx, err := ef.pool.Begin(context.Background())
		if err != nil {
			t.Fatalf("Begin: %v", err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := tx.Exec(context.Background(), `SELECT set_config('app.org_id', $1, true)`, orgA.ID.String()); err != nil {
			t.Fatalf("set_config: %v", err)
		}
		rows, err := tx.Query(context.Background(), `SELECT metadata::text FROM audit_logs WHERE action = 'evidence.created'`)
		if err != nil {
			t.Fatalf("query audit_logs: %v", err)
		}
		defer rows.Close()
		count := 0
		for rows.Next() {
			var meta string
			if err := rows.Scan(&meta); err != nil {
				t.Fatalf("scan metadata: %v", err)
			}
			if strings.Contains(meta, "reporte-secreto.txt") || strings.Contains(meta, "ejemplo.org") {
				t.Fatalf("audit_logs.metadata no debe contener original_filename ni source_url: %s", meta)
			}
			count++
		}
		if count == 0 {
			t.Fatal("esperaba entradas evidence.created en audit_logs")
		}
	})
}

func TestRF4_DetectCorruptedBlobOnDownload(t *testing.T) {
	ef := newEvidenceFixture(t, 16<<10, true)
	orgA := ef.createOrg(t, "ev-corrupt")
	const pw = "PasswordSegura2026!"
	u, email := ef.createUser(t, "ev-corrupt", pw, true)
	ef.addMember(t, orgA.ID, u.ID, "owner")
	cookie := ef.login(t, email, pw)
	repoID, _ := ef.setupRepoWithCommit(t, orgA.ID, cookie)
	basePath := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoID + "/evidence"

	origData := []byte("contenido integro original")
	rec := ef.sendMultipart(t, basePath+"/files", map[string]string{
		"kind":  "attachment",
		"title": "Para corromper",
	}, "integro.txt", "text/plain", origData, "", cookie, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload falló: %d %s", rec.Code, rec.Body.String())
	}
	var out evidence.EvidenceSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	blobKey := orgA.ID.String() + "/" + repoID + "/" + out.ID.String() + "/" + out.ContentSHA256
	ef.memStore.CorruptForTest(blobKey, []byte("contenido corrompido!!!!"))

	dlRec := ef.sendJSONEv(t, http.MethodGet, basePath+"/"+out.ID.String()+"/download", nil, "", cookie, false)
	assertProblemCode(t, dlRec, http.StatusInternalServerError, "INTERNAL_ERROR")
	body, _ := io.ReadAll(dlRec.Body)
	if bytes.Contains(body, []byte("corrompido")) {
		t.Fatalf("no debe filtrar bytes corruptos en respuesta 500: %s", string(body))
	}
}

func TestRF3_OrphanBlobRollbackAndLoweredMaxBytesDownload(t *testing.T) {
	ef := newEvidenceFixture(t, 8<<10, true)
	orgA := ef.createOrg(t, "ev-rollback")
	const pw = "PasswordSegura2026!"
	u, email := ef.createUser(t, "ev-rollback", pw, true)
	ef.addMember(t, orgA.ID, u.ID, "owner")
	cookie := ef.login(t, email, pw)
	repoIDStr, _ := ef.setupRepoWithCommit(t, orgA.ID, cookie)
	repoID := uuid.MustParse(repoIDStr)

	// 1. Rollback compensatorio: UserID inexistente hace fallar el INSERT en PostgreSQL tras Put en BlobStore.
	fakeOrgCtx := auth.OrgContext{
		Principal: auth.Principal{
			UserID: uuid.New(),
			Method: governance.AuthMethodSession,
		},
		OrganizationID:  orgA.ID,
		LiveRole:        governance.RoleOwner,
		EffectiveScopes: governance.EffectiveScopes(governance.RoleOwner, governance.AuthMethodSession, nil),
	}
	_, err := ef.evSvc.CreateFileEvidence(context.Background(), fakeOrgCtx, repoID, evidence.CreateFileEvidenceInput{
		Kind:                evidence.KindAttachment,
		Title:               "Debe revertir blob",
		Filename:            "huérfano.txt",
		DeclaredContentType: "text/plain",
		Body:                bytes.NewReader([]byte("contenido que no debe quedar huérfano")),
	})
	if err == nil {
		t.Fatal("esperaba error de FK al insertar con UserID inexistente")
	}
	if ef.memStore.Len() != 0 {
		t.Fatalf("limpieza compensatoria fallida: esperaba 0 blobs en MemoryStore, obtuve %d", ef.memStore.Len())
	}

	// 2. OpenDownload no debe depender de s.maxBytes actual si se reduce tras subir una evidencia válida.
	bigData := bytes.Repeat([]byte("Z"), 4096)
	basePath := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoIDStr + "/evidence"
	rec := ef.sendMultipart(t, basePath+"/files", map[string]string{
		"kind":  "attachment",
		"title": "Archivo previo mayor al nuevo límite",
	}, "previo.txt", "text/plain", bigData, "", cookie, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload previo falló: %d %s", rec.Code, rec.Body.String())
	}
	var created evidence.EvidenceSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	smallerSvc, err := evidence.NewService(ef.pool, ef.memStore, ef.kp.PrivateKey, evidence.ServiceOptions{
		MaxBytes: 1024,
	})
	if err != nil {
		t.Fatalf("NewService(MaxBytes=1024): %v", err)
	}
	realOrgCtx := auth.OrgContext{
		Principal: auth.Principal{
			UserID: u.ID,
			Method: governance.AuthMethodSession,
		},
		OrganizationID:  orgA.ID,
		LiveRole:        governance.RoleOwner,
		EffectiveScopes: governance.EffectiveScopes(governance.RoleOwner, governance.AuthMethodSession, nil),
	}
	dl, err := smallerSvc.OpenDownload(context.Background(), realOrgCtx, repoID, created.ID)
	if err != nil {
		t.Fatalf("OpenDownload con MaxBytes reducido no debía fallar: %v", err)
	}
	defer func() { _ = dl.Body.Close() }()
	got, err := io.ReadAll(dl.Body)
	if err != nil {
		t.Fatalf("ReadAll download: %v", err)
	}
	if !bytes.Equal(got, bigData) {
		t.Fatalf("bytes descargados con MaxBytes reducido no coinciden (len=%d)", len(got))
	}
}
