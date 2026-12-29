package httpapi

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
)

func (f *integrationFixture) addMember(t *testing.T, orgID, userID uuid.UUID, role string) {
	t.Helper()
	if _, err := f.store.UpsertMembership(context.Background(), db.UpsertMembershipParams{
		OrganizationID: orgID,
		UserID:         userID,
		Role:           role,
	}); err != nil {
		t.Fatalf("UpsertMembership: %v", err)
	}
}

func (f *integrationFixture) sendJSON(t *testing.T, method, path string, payload any, bearer string, cookie *http.Cookie, withCSRF bool) *httptest.ResponseRecorder {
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
	f.srv.Router.ServeHTTP(rec, req)
	return rec
}

func (f *integrationFixture) createPATViaHTTP(t *testing.T, cookie *http.Cookie, orgID, name, kind string, scopes []string) string {
	t.Helper()
	rec := f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgID+"/pats", map[string]any{
		"name":   name,
		"kind":   kind,
		"scopes": scopes,
	}, "", cookie, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("crear PAT %s (%s) falló: %d %s", name, kind, rec.Code, rec.Body.String())
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal PAT: %v", err)
	}
	return out.Token
}

func docCSA(versionLabel string, days string) string {
	return "---\n" +
		"doc_key: csa-cloud\n" +
		"title: Acuerdo CSA " + versionLabel + "\n" +
		"doc_type: csa\n" +
		"terms:\n" +
		"  aviso_previo:\n" +
		"    value: " + days + "\n" +
		"    unit: days\n" +
		"---\n\n" +
		"## 1. Objeto {#objeto}\n\n" +
		"Servicios SaaS versión " + versionLabel + ".\n"
}

func docSLA(days string) string {
	return "---\n" +
		"doc_key: sla-cloud\n" +
		"title: Acuerdo SLA\n" +
		"doc_type: sla\n" +
		"terms:\n" +
		"  aviso_previo:\n" +
		"    value: " + days + "\n" +
		"    unit: days\n" +
		"---\n\n" +
		"## 1. Disponibilidad {#disponibilidad}\n\n" +
		"Disponibilidad mensual 99.9%.\n"
}

const sampleRulesYAML = "version: 1\n" +
	"rules:\n" +
	"  - id: aviso-sla-csa\n" +
	"    left:\n" +
	"      doc_key: sla-cloud\n" +
	"      term: aviso_previo\n" +
	"    op: \"<=\"\n" +
	"    right:\n" +
	"      doc_key: csa-cloud\n" +
	"      term: aviso_previo\n" +
	"    message: El aviso del SLA no puede superar el del CSA.\n"

func TestRF2ToRF8_ReposBranchesCommitsKeysAndIsolation(t *testing.T) {
	f := newIntegrationFixture(t)
	ctx := context.Background()

	orgA := f.createOrg(t, "repo-a")
	orgB := f.createOrg(t, "repo-b")

	ownerA, ownerAEmail := f.createUser(t, "ownera", "OwnerPass123!", true)
	editorA, editorAEmail := f.createUser(t, "editora", "EditorPass123!", true)
	viewerA, viewerAEmail := f.createUser(t, "viewera", "ViewerPass123!", true)
	ownerB, ownerBEmail := f.createUser(t, "ownerb", "OwnerBPass123!", true)

	f.addMember(t, orgA.ID, ownerA.ID, "owner")
	f.addMember(t, orgA.ID, editorA.ID, "editor")
	f.addMember(t, orgA.ID, viewerA.ID, "viewer")
	f.addMember(t, orgB.ID, ownerB.ID, "owner")

	ownerACookie := f.login(t, ownerAEmail, "OwnerPass123!")
	editorACookie := f.login(t, editorAEmail, "EditorPass123!")
	viewerACookie := f.login(t, viewerAEmail, "ViewerPass123!")
	ownerBCookie := f.login(t, ownerBEmail, "OwnerBPass123!")

	agentPAT := f.createPATViaHTTP(t, editorACookie, orgA.ID.String(), "agente-repo", "agent", []string{"repo:read", "repo:write", "pr:draft"})
	editorPersonalPAT := f.createPATViaHTTP(t, editorACookie, orgA.ID.String(), "cli-editor", "personal", []string{"repo:read", "repo:write"})

	// --- RF-2: Claves Ed25519 (user_keys y server_keys) ---
	kpEditor1, err := dag.GenerateKeyPair(nil)
	if err != nil {
		t.Fatalf("GenerateKeyPair #1: %v", err)
	}
	kpEditor2, err := dag.GenerateKeyPair(nil)
	if err != nil {
		t.Fatalf("GenerateKeyPair #2: %v", err)
	}
	pubPEM1, err := repo.EncodePublicKeyPEM(kpEditor1.PublicKey)
	if err != nil {
		t.Fatalf("EncodePublicKeyPEM: %v", err)
	}

	t.Run("RF-2: Registro, listado, revocación de user_keys, bloqueo pat_agent y GET /server-keys", func(t *testing.T) {
		// PAT kind=agent bloqueado y auditado.
		rec := f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/keys", map[string]string{
			"public_key": pubPEM1,
			"label":      "clave-agente",
		}, agentPAT, nil, false)
		assertProblemCode(t, rec, http.StatusForbidden, "AGENT_ACTION_FORBIDDEN")

		// Viewer sin repo:write → 403 FORBIDDEN.
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/keys", map[string]string{
			"public_key": pubPEM1,
			"label":      "clave-viewer",
		}, "", viewerACookie, true)
		assertProblemCode(t, rec, http.StatusForbidden, "FORBIDDEN")

		// Registro de clave 1 por PEM PKIX con PAT personal.
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/keys", map[string]string{
			"public_key": pubPEM1,
			"label":      "portatil-principal",
		}, editorPersonalPAT, nil, false)
		if rec.Code != http.StatusCreated {
			t.Fatalf("registrar clave 1 falló: %d %s", rec.Code, rec.Body.String())
		}

		// Duplicada en la misma org → 409 CONFLICT.
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/keys", map[string]string{
			"public_key": pubPEM1,
			"label":      "duplicada",
		}, editorPersonalPAT, nil, false)
		assertProblemCode(t, rec, http.StatusConflict, "CONFLICT")

		// Registro de clave 2 por hex (múltiples claves activas por usuario).
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/keys", map[string]string{
			"public_key": hex.EncodeToString(kpEditor2.PublicKey),
			"label":      "respaldo-hex",
		}, "", editorACookie, true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("registrar clave 2 falló: %d %s", rec.Code, rec.Body.String())
		}

		// Listado de toda la org visible para viewerA con ?all=true.
		rec = f.sendJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/keys?all=true", nil, "", viewerACookie, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("listar keys falló: %d %s", rec.Code, rec.Body.String())
		}
		var keysOut struct {
			Items []repo.UserKeySummary `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &keysOut); err != nil {
			t.Fatalf("unmarshal keys: %v", err)
		}
		if len(keysOut.Items) != 2 {
			t.Fatalf("esperaba 2 claves en orgA, obtuve %d", len(keysOut.Items))
		}

		// GET /api/v1/server-keys solo lectura autenticado.
		rec = f.sendJSON(t, http.MethodGet, "/api/v1/server-keys", nil, editorPersonalPAT, nil, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /server-keys falló: %d %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), f.kp.KeyID) {
			t.Fatalf("GET /server-keys no incluye la clave de prueba %s", f.kp.KeyID)
		}
	})

	// --- RF-3: CRUD repositorios con commit génesis C0 y main protegida ---
	var repoAID string
	var genesisHash string
	t.Run("RF-3: Repositorios con commit genesis C0, unicidad slug por org y archivado solo admin", func(t *testing.T) {
		rec := f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos", map[string]string{
			"slug":        "contratos-cloud",
			"name":        "Contratos Cloud SaaS",
			"description": "CSA y SLA principales",
		}, "", editorACookie, true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /repos orgA falló: %d %s", rec.Code, rec.Body.String())
		}
		var created repo.RepoSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
			t.Fatalf("unmarshal repo: %v", err)
		}
		repoAID = created.ID.String()
		genesisHash = created.HeadCommitHash
		if created.DefaultBranch != "main" || len(genesisHash) != 64 {
			t.Fatalf("repo creado inválido: %+v", created)
		}

		// Slug duplicado en orgA → 409 CONFLICT.
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos", map[string]string{
			"slug": "contratos-cloud",
			"name": "Duplicado",
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusConflict, "CONFLICT")

		// Mismo slug en orgB es válido.
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgB.ID.String()+"/repos", map[string]string{
			"slug": "contratos-cloud",
			"name": "Contratos Org B",
		}, "", ownerBCookie, true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("mismo slug en orgB debía ser 201, obtuve %d: %s", rec.Code, rec.Body.String())
		}

		// Archivar con pat_agent → 403 AGENT_ACTION_FORBIDDEN.
		archived := true
		rec = f.sendJSON(t, http.MethodPatch, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID, map[string]any{
			"archived": archived,
		}, agentPAT, nil, false)
		assertProblemCode(t, rec, http.StatusForbidden, "AGENT_ACTION_FORBIDDEN")

		// Archivar con editor (sin admin) → 403 FORBIDDEN.
		rec = f.sendJSON(t, http.MethodPatch, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID, map[string]any{
			"archived": archived,
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusForbidden, "FORBIDDEN")

		// Editar descripción con editor → 200 OK.
		newDesc := "Descripción actualizada"
		rec = f.sendJSON(t, http.MethodPatch, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID, map[string]any{
			"description": newDesc,
		}, "", editorACookie, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH descripción falló: %d %s", rec.Code, rec.Body.String())
		}

		// Archivar y restaurar con ownerA → 200 OK.
		rec = f.sendJSON(t, http.MethodPatch, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID, map[string]any{
			"archived": true,
		}, "", ownerACookie, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH archived=true falló: %d %s", rec.Code, rec.Body.String())
		}
		rec = f.sendJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos", nil, "", viewerACookie, false)
		if strings.Contains(rec.Body.String(), repoAID) {
			t.Fatal("repo archivado no debía aparecer sin ?include_archived=true")
		}
		rec = f.sendJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos?include_archived=true", nil, "", viewerACookie, false)
		if !strings.Contains(rec.Body.String(), repoAID) {
			t.Fatal("repo archivado debía aparecer con ?include_archived=true")
		}
		rec = f.sendJSON(t, http.MethodPatch, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID, map[string]any{
			"archived": false,
		}, "", ownerACookie, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH archived=false falló: %d %s", rec.Code, rec.Body.String())
		}
	})

	// --- RF-4: Ramas y protección de main ---
	t.Run("RF-4: Ramas (crear, listar, bloquear borrado de main) y tree manifest inicial", func(t *testing.T) {
		rec := f.sendJSON(t, http.MethodDelete, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID+"/branches/main", nil, "", ownerACookie, true)
		assertProblemCode(t, rec, http.StatusForbidden, "PROTECTED_BRANCH_WRITE_FORBIDDEN")

		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID+"/branches", map[string]string{
			"name": "feat-1",
		}, "", editorACookie, true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("crear rama feat-1 falló: %d %s", rec.Code, rec.Body.String())
		}

		// Rama duplicada → 409 CONFLICT.
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID+"/branches", map[string]string{
			"name": "feat-1",
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusConflict, "CONFLICT")

		// Crear rama desde from_commit_hash explícito y luego eliminarla.
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID+"/branches", map[string]string{
			"name":             "from-hash",
			"from_commit_hash": genesisHash,
		}, "", editorACookie, true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("crear rama from-hash falló: %d %s", rec.Code, rec.Body.String())
		}
		rec = f.sendJSON(t, http.MethodDelete, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID+"/branches/from-hash", nil, "", editorACookie, true)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("borrar rama from-hash falló: %d %s", rec.Code, rec.Body.String())
		}

		// Documento y reglas inexistentes → 404 RESOURCE_NOT_FOUND.
		rec = f.sendJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID+"/branches/feat-1/documents/inexistente", nil, "", viewerACookie, false)
		assertProblemCode(t, rec, http.StatusNotFound, "RESOURCE_NOT_FOUND")
		rec = f.sendJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID+"/branches/main/rules", nil, "", viewerACookie, false)
		assertProblemCode(t, rec, http.StatusNotFound, "RESOURCE_NOT_FOUND")

		// Crear y borrar una rama temporal.
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID+"/branches", map[string]string{
			"name": "temp-borrable",
		}, "", editorACookie, true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("crear rama temp-borrable falló: %d", rec.Code)
		}
		rec = f.sendJSON(t, http.MethodDelete, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID+"/branches/temp-borrable", nil, "", editorACookie, true)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("borrar rama temp-borrable falló: %d %s", rec.Code, rec.Body.String())
		}

		rec = f.sendJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID+"/branches/feat-1/tree", nil, "", viewerACookie, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /tree falló: %d %s", rec.Code, rec.Body.String())
		}
		var manifest repo.TreeManifest
		if err := json.Unmarshal(rec.Body.Bytes(), &manifest); err != nil {
			t.Fatalf("unmarshal tree: %v", err)
		}
		if manifest.HeadCommitHash != genesisHash || manifest.HasRules || len(manifest.Documents) != 0 {
			t.Fatalf("manifest génesis inesperado: %+v", manifest)
		}
	})

	// --- RF-5 & RF-6: Commits firmados (autor y servidor), CAS concurrente, anti-backdating y verificación histórica ---
	var commit1Hash string
	var commit2Hash string
	t.Run("RF-5: POST /commits con firma autor, herencia, deleted_doc_keys, rules_yaml, anti-backdating y CAS concurrente", func(t *testing.T) {
		baseURL := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoAID

		// Commit directo en main → 403 PROTECTED_BRANCH_WRITE_FORBIDDEN.
		rec := f.sendJSON(t, http.MethodPost, baseURL+"/branches/main/commits", map[string]any{
			"expected_parent_hash": genesisHash,
			"message":              "Intento directo en main",
			"documents":            []map[string]string{{"markdown": docCSA("v1", "30")}},
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusForbidden, "PROTECTED_BRANCH_WRITE_FORBIDDEN")

		// Commit 1 firmado por editorA con kpEditor1 (CSA + SLA + rules.yaml).
		csaV1 := docCSA("v1", "30")
		slaV1 := docSLA("15")
		csaDoc, err := clause.ParseDocument([]byte(csaV1))
		if err != nil {
			t.Fatalf("ParseDocument CSA: %v", err)
		}
		slaDoc, err := clause.ParseDocument([]byte(slaV1))
		if err != nil {
			t.Fatalf("ParseDocument SLA: %v", err)
		}
		csaHash, err := dag.HashDocV1(csaDoc)
		if err != nil {
			t.Fatalf("HashDocV1 CSA: %v", err)
		}
		slaHash, err := dag.HashDocV1(slaDoc)
		if err != nil {
			t.Fatalf("HashDocV1 SLA: %v", err)
		}
		rs, err := dag.ParseRules([]byte(sampleRulesYAML))
		if err != nil {
			t.Fatalf("ParseRules: %v", err)
		}
		rulesHash := dag.HashRulesV1(rs)
		repoTreeHash, err := dag.HashTreeV1([]dag.TreeEntry{
			{DocKey: "csa-cloud", DocTreeHash: csaHash.DocTreeHash},
			{DocKey: "sla-cloud", DocTreeHash: slaHash.DocTreeHash},
		}, rulesHash)
		if err != nil {
			t.Fatalf("HashTreeV1: %v", err)
		}
		authoredAt := f.now.UTC().Format(time.RFC3339Nano)
		signed, err := dag.SignCommit(dag.CommitPayload{
			Version:             dag.HashVersionV1,
			RepoTreeHash:        repoTreeHash,
			ParentHashes:        []string{genesisHash},
			AuthorID:            editorA.ID.String(),
			TimestampRFC3339UTC: authoredAt,
			Message:             "Alta inicial CSA y SLA",
		}, kpEditor1.PrivateKey)
		if err != nil {
			t.Fatalf("SignCommit: %v", err)
		}

		rulesStr := sampleRulesYAML
		rec = f.sendJSON(t, http.MethodPost, baseURL+"/branches/feat-1/commits", map[string]any{
			"expected_parent_hash": genesisHash,
			"message":              "Alta inicial CSA y SLA",
			"documents": []map[string]string{
				{"markdown": csaV1},
				{"markdown": slaV1},
			},
			"rules_yaml": rulesStr,
			"signature": map[string]string{
				"version":               signed.Payload.Version,
				"repo_tree_hash":        signed.Payload.RepoTreeHash,
				"commit_hash":           signed.CommitHash,
				"timestamp_rfc3339_utc": signed.Payload.TimestampRFC3339UTC,
				"key_id":                signed.KeyID,
				"signature_hex":         signed.SignatureHex,
			},
		}, editorPersonalPAT, nil, false)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST commit 1 firmado falló: %d %s", rec.Code, rec.Body.String())
		}
		var c1 repo.CommitDetail
		if err := json.Unmarshal(rec.Body.Bytes(), &c1); err != nil {
			t.Fatalf("unmarshal commit 1: %v", err)
		}
		commit1Hash = c1.CommitHash
		if c1.SignerType != "user" || c1.SignerKeyID != kpEditor1.KeyID || len(c1.Documents) != 2 {
			t.Fatalf("commit 1 inesperado: %+v", c1)
		}

		// Leer documento y reglas en HEAD.
		rec = f.sendJSON(t, http.MethodGet, baseURL+"/branches/feat-1/documents/csa-cloud", nil, "", viewerACookie, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET document csa-cloud falló: %d %s", rec.Code, rec.Body.String())
		}
		rec = f.sendJSON(t, http.MethodGet, baseURL+"/branches/feat-1/rules", nil, "", viewerACookie, false)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "aviso-sla-csa") {
			t.Fatalf("GET rules falló: %d %s", rec.Code, rec.Body.String())
		}

		// Errores de validación de lote: DUPLICATE_DOC_KEY, INVALID_RULES_FILE y 422 VALIDATION_ERROR.
		rec = f.sendJSON(t, http.MethodPost, baseURL+"/branches/feat-1/commits", map[string]any{
			"expected_parent_hash": commit1Hash,
			"message":              "Duplicados",
			"documents":            []map[string]string{{"markdown": docCSA("v2", "30")}, {"markdown": docCSA("v3", "45")}},
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusBadRequest, "DUPLICATE_DOC_KEY")

		badRules := "version: 99\nrules: []\n"
		rec = f.sendJSON(t, http.MethodPost, baseURL+"/branches/feat-1/commits", map[string]any{
			"expected_parent_hash": commit1Hash,
			"message":              "Reglas malas",
			"rules_yaml":           badRules,
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusBadRequest, "INVALID_RULES_FILE")

		// Commit vacío → 422 VALIDATION_ERROR.
		rec = f.sendJSON(t, http.MethodPost, baseURL+"/branches/feat-1/commits", map[string]any{
			"expected_parent_hash": commit1Hash,
			"message":              "Vacío",
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusUnprocessableEntity, "VALIDATION_ERROR")

		// rules_yaml + delete_rules simultáneos → 422 VALIDATION_ERROR.
		rec = f.sendJSON(t, http.MethodPost, baseURL+"/branches/feat-1/commits", map[string]any{
			"expected_parent_hash": commit1Hash,
			"message":              "Mutuamente excluyentes",
			"rules_yaml":           sampleRulesYAML,
			"delete_rules":         true,
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusUnprocessableEntity, "VALIDATION_ERROR")

		// deleted_doc_keys inexistente o en conflicto con documents → 422 VALIDATION_ERROR.
		rec = f.sendJSON(t, http.MethodPost, baseURL+"/branches/feat-1/commits", map[string]any{
			"expected_parent_hash": commit1Hash,
			"message":              "Baja inexistente",
			"deleted_doc_keys":     []string{"no-existe"},
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusUnprocessableEntity, "VALIDATION_ERROR")
		rec = f.sendJSON(t, http.MethodPost, baseURL+"/branches/feat-1/commits", map[string]any{
			"expected_parent_hash": commit1Hash,
			"message":              "Conflicto alta+baja",
			"documents":            []map[string]string{{"markdown": docCSA("v2", "30")}},
			"deleted_doc_keys":     []string{"csa-cloud"},
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusUnprocessableEntity, "VALIDATION_ERROR")

		// Firma con clave ajena (ownerA intentando usar kpEditor2 de editorA) → 400 INVALID_SIGNATURE.
		foreignSigned, _ := dag.SignCommit(dag.CommitPayload{
			Version:             dag.HashVersionV1,
			RepoTreeHash:        repoTreeHash,
			ParentHashes:        []string{commit1Hash},
			AuthorID:            ownerA.ID.String(),
			TimestampRFC3339UTC: authoredAt,
			Message:             "Firma ajena",
		}, kpEditor2.PrivateKey)
		rec = f.sendJSON(t, http.MethodPost, baseURL+"/branches/feat-1/commits", map[string]any{
			"expected_parent_hash": commit1Hash,
			"message":              "Firma ajena",
			"documents":            []map[string]string{{"markdown": csaV1}},
			"signature": map[string]string{
				"version":               foreignSigned.Payload.Version,
				"repo_tree_hash":        foreignSigned.Payload.RepoTreeHash,
				"commit_hash":           foreignSigned.CommitHash,
				"timestamp_rfc3339_utc": foreignSigned.Payload.TimestampRFC3339UTC,
				"key_id":                foreignSigned.KeyID,
				"signature_hex":         foreignSigned.SignatureHex,
			},
		}, "", ownerACookie, true)
		assertProblemCode(t, rec, http.StatusBadRequest, "INVALID_SIGNATURE")

		// Commit 2 en modo servidor: actualiza CSA, borra SLA y elimina rules.yaml explícitamente.
		rec = f.sendJSON(t, http.MethodPost, baseURL+"/branches/feat-1/commits", map[string]any{
			"expected_parent_hash": commit1Hash,
			"message":              "Actualiza CSA, retira SLA y elimina reglas",
			"documents":            []map[string]string{{"markdown": docCSA("v2", "45")}},
			"deleted_doc_keys":     []string{"sla-cloud"},
			"delete_rules":         true,
		}, "", editorACookie, true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST commit 2 falló: %d %s", rec.Code, rec.Body.String())
		}
		var c2 repo.CommitDetail
		if err := json.Unmarshal(rec.Body.Bytes(), &c2); err != nil {
			t.Fatalf("unmarshal commit 2: %v", err)
		}
		commit2Hash = c2.CommitHash
		if c2.SignerType != "server" || len(c2.Documents) != 1 || c2.Documents[0].DocKey != "csa-cloud" {
			t.Fatalf("commit 2 inesperado: %+v", c2)
		}
		rec = f.sendJSON(t, http.MethodGet, baseURL+"/branches/feat-1/rules", nil, "", viewerACookie, false)
		assertProblemCode(t, rec, http.StatusNotFound, "RESOURCE_NOT_FOUND")

		// Avanzar reloj, probar restricciones de revocación y revocar kpEditor1.
		f.advance(10 * time.Minute)
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/keys/"+kpEditor1.KeyID+"/revoke", map[string]string{
			"reason": "Intento agente",
		}, agentPAT, nil, false)
		assertProblemCode(t, rec, http.StatusForbidden, "AGENT_ACTION_FORBIDDEN")
		readOnlyPAT := f.createPATViaHTTP(t, editorACookie, orgA.ID.String(), "solo-lectura", "personal", []string{"repo:read"})
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/keys/"+kpEditor1.KeyID+"/revoke", map[string]string{
			"reason": "Intento PAT solo lectura",
		}, readOnlyPAT, nil, false)
		assertProblemCode(t, rec, http.StatusForbidden, "FORBIDDEN")
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/keys/"+kpEditor1.KeyID+"/revoke", map[string]string{
			"reason": "Intento viewer",
		}, "", viewerACookie, true)
		assertProblemCode(t, rec, http.StatusForbidden, "FORBIDDEN")

		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/keys/"+kpEditor1.KeyID+"/revoke", map[string]string{
			"reason": "Rotación programada",
		}, "", editorACookie, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("revocar kpEditor1 falló: %d %s", rec.Code, rec.Body.String())
		}
		// ?active_only=true solo debe incluir kpEditor2.
		rec = f.sendJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/keys?all=true&active_only=true", nil, "", viewerACookie, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("listar keys active_only falló: %d %s", rec.Code, rec.Body.String())
		}
		var activeKeys struct {
			Items []repo.UserKeySummary `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &activeKeys); err != nil {
			t.Fatalf("unmarshal active_only keys: %v", err)
		}
		if len(activeKeys.Items) != 1 || activeKeys.Items[0].KeyID != kpEditor2.KeyID {
			t.Fatalf("esperaba solo kpEditor2 activa, obtuve %+v", activeKeys.Items)
		}
		// Owner puede revocar una clave de otro miembro (kpEditor2).
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/keys/"+kpEditor2.KeyID+"/revoke", map[string]string{
			"reason": "Revocación administrativa",
		}, "", ownerACookie, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("owner revocar kpEditor2 falló: %d %s", rec.Code, rec.Body.String())
		}
		// Revocar de nuevo → 409 CONFLICT.
		rec = f.sendJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/keys/"+kpEditor1.KeyID+"/revoke", map[string]string{}, "", ownerACookie, true)
		assertProblemCode(t, rec, http.StatusConflict, "CONFLICT")

		// Intento de firmar con kpEditor1 revocada usando un timestamp retrodatado → 400 INVALID_SIGNATURE.
		backdatedCSAH, _ := dag.HashDocV1(csaDoc)
		backdatedTree, _ := dag.HashTreeV1([]dag.TreeEntry{{DocKey: "csa-cloud", DocTreeHash: backdatedCSAH.DocTreeHash}}, "")
		backdatedSigned, _ := dag.SignCommit(dag.CommitPayload{
			Version:             dag.HashVersionV1,
			RepoTreeHash:        backdatedTree,
			ParentHashes:        []string{commit2Hash},
			AuthorID:            editorA.ID.String(),
			TimestampRFC3339UTC: f.now.Add(-24 * time.Hour).UTC().Format(time.RFC3339Nano),
			Message:             "Intento backdating",
		}, kpEditor1.PrivateKey)
		rec = f.sendJSON(t, http.MethodPost, baseURL+"/branches/feat-1/commits", map[string]any{
			"expected_parent_hash": commit2Hash,
			"message":              "Intento backdating",
			"documents":            []map[string]string{{"markdown": csaV1}},
			"signature": map[string]string{
				"version":               backdatedSigned.Payload.Version,
				"repo_tree_hash":        backdatedSigned.Payload.RepoTreeHash,
				"commit_hash":           backdatedSigned.CommitHash,
				"timestamp_rfc3339_utc": backdatedSigned.Payload.TimestampRFC3339UTC,
				"key_id":                backdatedSigned.KeyID,
				"signature_hex":         backdatedSigned.SignatureHex,
			},
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusBadRequest, "INVALID_SIGNATURE")

		// Concurrencia CAS real: 6 goroutines compitiendo sobre commit2Hash.
		const racers = 6
		codes := make([]int, racers)
		var wg sync.WaitGroup
		wg.Add(racers)
		for i := 0; i < racers; i++ {
			go func(idx int) {
				defer wg.Done()
				msg := "Carrera #" + uuid.NewString()[:6]
				r := f.sendJSON(t, http.MethodPost, baseURL+"/branches/feat-1/commits", map[string]any{
					"expected_parent_hash": commit2Hash,
					"message":              msg,
					"documents":            []map[string]string{{"markdown": docCSA("race-"+uuid.NewString()[:4], "60")}},
				}, "", editorACookie, true)
				codes[idx] = r.Code
			}(i)
		}
		wg.Wait()
		wins := 0
		conflicts := 0
		for _, c := range codes {
			switch c {
			case http.StatusCreated:
				wins++
			case http.StatusConflict:
				conflicts++
			default:
				t.Fatalf("código inesperado en carrera CAS: %d (todos=%v)", c, codes)
			}
		}
		if wins != 1 || conflicts != racers-1 {
			t.Fatalf("CAS debía tener exactamente 1 ganador y %d conflictos, obtuve wins=%d conflicts=%d", racers-1, wins, conflicts)
		}
	})

	t.Run("RF-6: Historial y verificación histórica (VerifyModeHistorical) + detección de manipulación en BD", func(t *testing.T) {
		baseURL := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoAID

		rec := f.sendJSON(t, http.MethodGet, baseURL+"/commits?branch=feat-1&limit=10", nil, "", viewerACookie, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /commits?branch=feat-1 falló: %d %s", rec.Code, rec.Body.String())
		}
		var listOut struct {
			Items []repo.CommitSummary `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &listOut); err != nil {
			t.Fatalf("unmarshal commits: %v", err)
		}
		// genesis + commit1 + commit2 + 1 ganador CAS = 4 commits en feat-1 (cero huérfanos).
		if len(listOut.Items) != 4 {
			t.Fatalf("esperaba 4 commits en feat-1 sin huérfanos, obtuve %d", len(listOut.Items))
		}

		// Verificar commit1 firmado con kpEditor1 (ahora revocada, pero server_received_at < revoked_at).
		rec = f.sendJSON(t, http.MethodGet, baseURL+"/commits/"+commit1Hash+"/verify", nil, "", viewerACookie, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /verify commit1 falló: %d %s", rec.Code, rec.Body.String())
		}
		var rep repo.CommitVerifyReport
		if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal verify report: %v", err)
		}
		if !rep.Valid || !rep.KeyRevoked || rep.DocumentsVerified != 2 {
			t.Fatalf("verify commit1 histórico inesperado: %+v", rep)
		}

		// Simular manipulación directa en BD (raw_markdown alterado en commit2) si hay superuser DSN.
		if superDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_SUPERUSER_DSN")); superDSN != "" {
			superPool, pErr := postgres.NewPool(ctx, postgres.PoolConfig{DSN: superDSN})
			if pErr != nil {
				t.Fatalf("NewPool superuser: %v", pErr)
			}
			defer superPool.Close()
			if _, err := superPool.Exec(ctx, `UPDATE commit_documents SET raw_markdown = raw_markdown || E'\nAlterado.\n' WHERE organization_id = $1 AND commit_hash = $2`, orgA.ID, commit2Hash); err != nil {
				t.Fatalf("alterar commit_documents: %v", err)
			}
			rec = f.sendJSON(t, http.MethodGet, baseURL+"/commits/"+commit2Hash+"/verify", nil, "", viewerACookie, false)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /verify commit2 manipulado falló: %d %s", rec.Code, rec.Body.String())
			}
			var tamperedRep repo.CommitVerifyReport
			if err := json.Unmarshal(rec.Body.Bytes(), &tamperedRep); err != nil {
				t.Fatalf("unmarshal tampered report: %v", err)
			}
			if tamperedRep.Valid || tamperedRep.FailureCode != dag.ErrCodeInvalidSignature {
				t.Fatalf("esperaba valid=false INVALID_SIGNATURE tras manipular BD, obtuve: %+v", tamperedRep)
			}

			// Simular manipulación de columna de proyección title en commit1 → valid=false INVALID_SIGNATURE.
			if _, err := superPool.Exec(ctx, `UPDATE commit_documents SET title = 'Título Alterado' WHERE organization_id = $1 AND commit_hash = $2 AND doc_key = 'csa-cloud'`, orgA.ID, commit1Hash); err != nil {
				t.Fatalf("alterar title en commit_documents: %v", err)
			}
			rec = f.sendJSON(t, http.MethodGet, baseURL+"/commits/"+commit1Hash+"/verify", nil, "", viewerACookie, false)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /verify commit1 title manipulado falló: %d %s", rec.Code, rec.Body.String())
			}
			var titleRep repo.CommitVerifyReport
			if err := json.Unmarshal(rec.Body.Bytes(), &titleRep); err != nil {
				t.Fatalf("unmarshal titleRep: %v", err)
			}
			if titleRep.Valid || titleRep.FailureCode != dag.ErrCodeInvalidSignature {
				t.Fatalf("esperaba valid=false INVALID_SIGNATURE tras alterar title, obtuve: %+v", titleRep)
			}

			// Simular commit recibido después de revoked_at (restaurando title primero) → valid=false INVALID_SIGNATURE.
			if _, err := superPool.Exec(ctx, `UPDATE commit_documents SET title = 'Acuerdo CSA v1' WHERE organization_id = $1 AND commit_hash = $2 AND doc_key = 'csa-cloud'`, orgA.ID, commit1Hash); err != nil {
				t.Fatalf("restaurar title en commit_documents: %v", err)
			}
			if _, err := superPool.Exec(ctx, `UPDATE commits SET server_received_at = server_received_at + interval '1 day' WHERE organization_id = $1 AND commit_hash = $2`, orgA.ID, commit1Hash); err != nil {
				t.Fatalf("alterar server_received_at en commits: %v", err)
			}
			rec = f.sendJSON(t, http.MethodGet, baseURL+"/commits/"+commit1Hash+"/verify", nil, "", viewerACookie, false)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /verify commit1 post-revocación falló: %d %s", rec.Code, rec.Body.String())
			}
			var postRevRep repo.CommitVerifyReport
			if err := json.Unmarshal(rec.Body.Bytes(), &postRevRep); err != nil {
				t.Fatalf("unmarshal postRevRep: %v", err)
			}
			if postRevRep.Valid || !postRevRep.KeyRevoked || postRevRep.FailureCode != dag.ErrCodeInvalidSignature {
				t.Fatalf("esperaba valid=false, key_revoked=true, INVALID_SIGNATURE para server_received_at >= revoked_at, obtuve: %+v", postRevRep)
			}
		}
	})

	t.Run("RF-8: Aislamiento cross-tenant 404 anti-IDOR y verificación VerifyOrgAuditChain", func(t *testing.T) {
		baseA := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoAID
		crossPaths := []string{
			baseA,
			baseA + "/branches",
			baseA + "/branches/feat-1/tree",
			baseA + "/commits",
			baseA + "/commits/" + commit1Hash,
			baseA + "/commits/" + commit1Hash + "/verify",
			"/api/v1/orgs/" + orgA.ID.String() + "/keys",
		}
		for _, p := range crossPaths {
			r := f.sendJSON(t, http.MethodGet, p, nil, "", ownerBCookie, false)
			assertProblemCode(t, r, http.StatusNotFound, "RESOURCE_NOT_FOUND")
		}
		rMut := f.sendJSON(t, http.MethodPost, baseA+"/branches", map[string]string{"name": "intrusion"}, "", ownerBCookie, true)
		assertProblemCode(t, rMut, http.StatusNotFound, "RESOURCE_NOT_FOUND")

		// Verificar cadena de auditoría íntegra en ambas organizaciones y que auth.agent_action_forbidden quedó persistido.
		if err := postgres.VerifyOrgAuditChain(ctx, f.pool, orgA.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain(orgA) falló: %v", err)
		}
		if err := postgres.VerifyOrgAuditChain(ctx, f.pool, orgB.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain(orgB) falló: %v", err)
		}
		var agentForbCount int
		if err := postgres.WithTenantTx(ctx, f.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			rows, listErr := q.ListAuditLogsByOrg(ctx, orgA.ID)
			if listErr != nil {
				return listErr
			}
			for _, row := range rows {
				if row.Action == "auth.agent_action_forbidden" {
					agentForbCount++
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("ListAuditLogsByOrg(orgA): %v", err)
		}
		if agentForbCount < 3 {
			t.Fatalf("esperaba al menos 3 entradas auth.agent_action_forbidden (keys register + keys revoke + repo archive), obtuve %d", agentForbCount)
		}
	})

	t.Run("AUD-17: ListCommits por rama usa CTE recursivo respetando orden DESC y limit en DAG con ramas", func(t *testing.T) {
		rec := f.sendJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID+"/commits?branch=feat-1&limit=1", nil, "", viewerACookie, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /commits?branch=feat-1&limit=1 falló: %d %s", rec.Code, rec.Body.String())
		}
		var pageOne struct {
			Items []repo.CommitSummary `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &pageOne); err != nil {
			t.Fatalf("unmarshal pageOne: %v", err)
		}
		if len(pageOne.Items) != 1 {
			t.Fatalf("esperaba 1 commit con limit=1, obtuve %d", len(pageOne.Items))
		}

		recAll := f.sendJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoAID+"/commits?branch=feat-1&limit=50", nil, "", viewerACookie, false)
		if recAll.Code != http.StatusOK {
			t.Fatalf("GET /commits?branch=feat-1&limit=50 falló: %d %s", recAll.Code, recAll.Body.String())
		}
		var pageAll struct {
			Items []repo.CommitSummary `json:"items"`
		}
		if err := json.Unmarshal(recAll.Body.Bytes(), &pageAll); err != nil {
			t.Fatalf("unmarshal pageAll: %v", err)
		}
		if len(pageAll.Items) < 2 {
			t.Fatalf("esperaba al menos 2 ancestros en feat-1, obtuve %d", len(pageAll.Items))
		}
		if pageOne.Items[0].CommitHash != pageAll.Items[0].CommitHash {
			t.Fatalf("limit=1 no devolvió el ancestro más reciente: %s vs %s", pageOne.Items[0].CommitHash, pageAll.Items[0].CommitHash)
		}
		for i := 1; i < len(pageAll.Items); i++ {
			prev := pageAll.Items[i-1]
			cur := pageAll.Items[i]
			if prev.ServerReceivedAt.Before(cur.ServerReceivedAt) {
				t.Fatalf("orden no DESC en posición %d: %v antes de %v", i, prev.ServerReceivedAt, cur.ServerReceivedAt)
			}
			if prev.ServerReceivedAt.Equal(cur.ServerReceivedAt) && prev.CommitHash > cur.CommitHash {
				t.Fatalf("desempate hash no ASC en posición %d: %s antes de %s", i, prev.CommitHash, cur.CommitHash)
			}
		}
	})
}
