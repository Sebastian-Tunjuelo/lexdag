package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
)

func TestRF1_ResolveSyncConflictsEndpointAndGate2HITL(t *testing.T) {
	pf := newPRTestFixture(t, 100, 100)
	ctx := context.Background()

	orgA := pf.createOrg(t, "res-a")
	orgB := pf.createOrg(t, "res-b")

	ownerA, ownerAEmail := pf.createUser(t, "res-ownera", "OwnerPass123!", true)
	approverA, approverAEmail := pf.createUser(t, "res-appra", "ApprPass123!", true)
	approver2A, approver2AEmail := pf.createUser(t, "res-appr2a", "Appr2Pass123!", true)
	editorA, editorAEmail := pf.createUser(t, "res-edita", "EditPass123!", true)
	ownerB, ownerBEmail := pf.createUser(t, "res-ownerb", "OwnerBPass123!", true)

	pf.addMember(t, orgA.ID, ownerA.ID, "owner")
	pf.addMember(t, orgA.ID, approverA.ID, "approver")
	pf.addMember(t, orgA.ID, approver2A.ID, "approver")
	pf.addMember(t, orgA.ID, editorA.ID, "editor")
	pf.addMember(t, orgB.ID, ownerB.ID, "owner")

	ownerACookie := pf.login(t, ownerAEmail, "OwnerPass123!")
	approverACookie := pf.login(t, approverAEmail, "ApprPass123!")
	approver2ACookie := pf.login(t, approver2AEmail, "Appr2Pass123!")
	editorACookie := pf.login(t, editorAEmail, "EditPass123!")
	ownerBCookie := pf.login(t, ownerBEmail, "OwnerBPass123!")

	repoA, genesisA := pf.createRepo(t, orgA.ID.String(), ownerACookie, "repo-res-a")

	// Sembrar main con csa-cloud y sla-cloud.
	rulesV1 := sampleRulesYAML
	baseHead := pf.advanceMainViaPR(
		t,
		orgA.ID.String(),
		repoA,
		editorACookie,
		approverACookie,
		genesisA,
		"bootstrap-res",
		[]string{docCSA("v1", "30"), docSLA("15")},
		&rulesV1,
		[]string{"doc:csa-cloud", "doc:sla-cloud", "rules:.lexdag/rules.yaml"},
	)

	// Crear rama de trabajo y modificar csa-cloud (generará conflicto con main).
	pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "rama-conflicto", "main")
	srcHead := pf.commitBranch(
		t,
		orgA.ID.String(),
		repoA,
		"rama-conflicto",
		editorACookie,
		baseHead,
		"Versión ours de CSA",
		[]string{docCSA("ours-texto", "30")},
		nil,
	)

	prRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
		"source_branch": "rama-conflicto",
		"title":         "PR con conflicto 3-way",
	}, "", editorACookie, true)
	if prRec.Code != http.StatusCreated {
		t.Fatalf("crear PR: %d %s", prRec.Code, prRec.Body.String())
	}
	var prObj pr.PRDetail
	if err := json.Unmarshal(prRec.Body.Bytes(), &prObj); err != nil {
		t.Fatalf("unmarshal PR: %v", err)
	}
	prPath := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/prs/" + prObj.ID.String()

	// Aprobación previa sobre srcHead por approver2A (deberá invalidarse al resolver).
	revBefore := pf.doJSON(t, http.MethodPost, prPath+"/reviews", map[string]any{
		"commit_hash": srcHead,
		"decision":    "approved",
		"comment":     "Aprobado antes del conflicto",
	}, "", approver2ACookie, true)
	if revBefore.Code != http.StatusCreated {
		t.Fatalf("revisión previa: %d %s", revBefore.Code, revBefore.Body.String())
	}

	// Avanzar main modificando csa-cloud (conflicto) y añadiendo un doc no conflictivo (dpa-extra).
	docDPA := `---
doc_key: dpa-extra
title: Anexo DPA Main
doc_type: dpa
---

## 1. Tratamiento {#tratamiento}

Cláusula no conflictiva agregada en main.
`
	newMainHead := pf.advanceMainViaPR(
		t,
		orgA.ID.String(),
		repoA,
		editorACookie,
		approverACookie,
		baseHead,
		"avance-main-conflicto",
		[]string{docCSA("theirs-texto", "30"), docDPA},
		nil,
		[]string{"doc:csa-cloud:clause:objeto", "doc:csa-cloud:meta", "doc:dpa-extra"},
	)

	// Confirmar que sync puro devuelve 409 MERGE_CONFLICT.
	syncRec := pf.doJSON(t, http.MethodPost, prPath+"/sync", nil, "", approverACookie, true)
	assertProblemCode(t, syncRec, http.StatusConflict, "MERGE_CONFLICT")

	// Cross-tenant 404.
	crossRec := pf.doJSON(t, http.MethodPost, prPath+"/sync/resolve", map[string]any{
		"expected_source_head": srcHead,
		"expected_target_head": newMainHead,
		"message":              "Intento cross-tenant",
		"documents":            []map[string]string{{"markdown": docCSA("reconciliado", "30")}},
	}, "", ownerBCookie, true)
	assertProblemCode(t, crossRec, http.StatusNotFound, "RESOURCE_NOT_FOUND")

	// Cobertura incompleta -> 422 VALIDATION_ERROR.
	incompRec := pf.doJSON(t, http.MethodPost, prPath+"/sync/resolve", map[string]any{
		"expected_source_head": srcHead,
		"expected_target_head": newMainHead,
		"message":              "Falta documento en conflicto",
		"documents":            []map[string]string{},
	}, "", approverACookie, true)
	assertProblemCode(t, incompRec, http.StatusUnprocessableEntity, "VALIDATION_ERROR")

	// CAS obsoleto -> 409 NON_FAST_FORWARD.
	casRec := pf.doJSON(t, http.MethodPost, prPath+"/sync/resolve", map[string]any{
		"expected_source_head": strings.Repeat("a", 64),
		"expected_target_head": newMainHead,
		"message":              "CAS inválido",
		"documents":            []map[string]string{{"markdown": docCSA("reconciliado", "30")}},
	}, "", approverACookie, true)
	assertProblemCode(t, casRec, http.StatusConflict, "NON_FAST_FORWARD")

	// Error de parser Go -> 400.
	badParseRec := pf.doJSON(t, http.MethodPost, prPath+"/sync/resolve", map[string]any{
		"expected_source_head": srcHead,
		"expected_target_head": newMainHead,
		"message":              "Documento sin frontmatter",
		"documents":            []map[string]string{{"markdown": "# Sin frontmatter"}},
	}, "", approverACookie, true)
	if badParseRec.Code != http.StatusBadRequest {
		t.Fatalf("esperaba 400 ante error de parser, obtuve %d: %s", badParseRec.Code, badParseRec.Body.String())
	}

	// Resolución válida efectuada por approverA (inhabilita su autoaprobación en Gate 2).
	resolveRec := pf.doJSON(t, http.MethodPost, prPath+"/sync/resolve", map[string]any{
		"expected_source_head": srcHead,
		"expected_target_head": newMainHead,
		"message":              "Reconciliación editorial de CSA",
		"documents":            []map[string]string{{"markdown": docCSA("reconciliado-final", "30")}},
	}, "", approverACookie, true)
	if resolveRec.Code != http.StatusOK {
		t.Fatalf("sync/resolve esperaba 200, obtuve %d: %s", resolveRec.Code, resolveRec.Body.String())
	}
	var resOut pr.SyncResult
	if err := json.Unmarshal(resolveRec.Body.Bytes(), &resOut); err != nil {
		t.Fatalf("unmarshal SyncResult: %v", err)
	}
	if !resOut.Synced || resOut.Status != "resolved" || resOut.IsPureSync {
		t.Fatalf("SyncResult inesperado: %+v", resOut)
	}
	if resOut.TargetHeadHash != newMainHead {
		t.Fatalf("target_head_hash esperado %s, obtuve %s", newMainHead, resOut.TargetHeadHash)
	}

	// Verificar commit de 2 padres, is_pure_sync=false y preservación de dpa-extra de main.
	repoUUID, _ := uuid.Parse(repoA)
	err := postgres.WithTenantTx(ctx, pf.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
		cRow, err := q.GetCommit(ctx, db.GetCommitParams{
			OrganizationID: orgA.ID,
			RepoID:         repoUUID,
			CommitHash:     resOut.CommitHash,
		})
		if err != nil {
			return err
		}
		if cRow.IsPureSync {
			t.Fatalf("el commit de resolución no debe tener is_pure_sync=true")
		}
		if len(cRow.ParentHashes) != 2 || cRow.ParentHashes[0] != srcHead || cRow.ParentHashes[1] != newMainHead {
			t.Fatalf("parent_hashes inesperados: %+v", cRow.ParentHashes)
		}
		if cRow.SignerType != "server" {
			t.Fatalf("signer_type esperado server, obtuve %s", cRow.SignerType)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("verificar commit en BD: %v", err)
	}

	// Confirmar que dpa-extra no conflictivo de main fue conservado en la rama origen.
	dpaGet := pf.doJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/branches/rama-conflicto/documents/dpa-extra", nil, "", approverACookie, false)
	if dpaGet.Code != http.StatusOK {
		t.Fatalf("esperaba dpa-extra preservado en rama origen, obtuve %d: %s", dpaGet.Code, dpaGet.Body.String())
	}

	// Reintentar sync/resolve sin conflictos -> 409 CONFLICT.
	dupResolve := pf.doJSON(t, http.MethodPost, prPath+"/sync/resolve", map[string]any{
		"expected_source_head": resOut.CommitHash,
		"expected_target_head": newMainHead,
		"message":              "Ya resuelto",
		"documents":            []map[string]string{{"markdown": docCSA("reconciliado-final", "30")}},
	}, "", approverACookie, true)
	assertProblemCode(t, dupResolve, http.StatusConflict, "CONFLICT")

	// Gate 3 en verde, 0 conflictos y Gate 2 invalidó la aprobación previa sobre srcHead.
	getPRRec := pf.doJSON(t, http.MethodGet, prPath, nil, "", approverACookie, false)
	if getPRRec.Code != http.StatusOK {
		t.Fatalf("GET PR tras resolución: %d %s", getPRRec.Code, getPRRec.Body.String())
	}
	var afterPR pr.PRDetail
	_ = json.Unmarshal(getPRRec.Body.Bytes(), &afterPR)
	if afterPR.Gates == nil || !afterPR.Gates.Gate3.Passed {
		t.Fatalf("Compuerta 3 debe estar en verde: %+v", afterPR.Gates)
	}
	if afterPR.Gates.Gate2.Passed {
		t.Fatalf("Compuerta 2 no debe conservar la aprobación previa tras commit de resolución")
	}

	// Citar cambios sustantivos del PR para Gate 1.
	evID := pf.createClauseEvidence(t, orgA.ID.String(), repoA, editorACookie, resOut.CommitHash, "csa-cloud", "objeto", "Evidencia resolución")
	for _, tk := range afterPR.Gates.Gate1.MissingTargetKeys {
		cRec := pf.doJSON(t, http.MethodPost, prPath+"/citations", map[string]any{
			"target_key":  tk,
			"evidence_id": evID,
		}, "", editorACookie, true)
		if cRec.Code != http.StatusCreated {
			t.Fatalf("citar %s: %d %s", tk, cRec.Code, cRec.Body.String())
		}
	}

	// approverA (autor de la resolución con is_pure_sync=false) no puede autoaprobarse -> 403/422.
	selfRev := pf.doJSON(t, http.MethodPost, prPath+"/reviews", map[string]any{
		"commit_hash": resOut.CommitHash,
		"decision":    "approved",
		"comment":     "Intento autoaprobación",
	}, "", approverACookie, true)
	if selfRev.Code == http.StatusCreated {
		t.Fatalf("approverA no debe poder autoaprobar su propio commit de resolución (is_pure_sync=false)")
	}

	// approver2A sí puede aprobar el nuevo head y fusionar limpiamente en main.
	rev2 := pf.doJSON(t, http.MethodPost, prPath+"/reviews", map[string]any{
		"commit_hash": resOut.CommitHash,
		"decision":    "approved",
		"comment":     "Aprobación independiente tras resolución",
	}, "", approver2ACookie, true)
	if rev2.Code != http.StatusCreated {
		t.Fatalf("aprobación por approver2A: %d %s", rev2.Code, rev2.Body.String())
	}

	mergeRec := pf.doJSON(t, http.MethodPost, prPath+"/merge", map[string]any{}, "", approver2ACookie, true)
	if mergeRec.Code != http.StatusOK {
		t.Fatalf("merge tras resolución esperaba 200, obtuve %d: %s", mergeRec.Code, mergeRec.Body.String())
	}

	// Cadena de auditoría Ed25519 íntegra y sin PII.
	if err := postgres.VerifyOrgAuditChain(ctx, pf.pool, orgA.ID); err != nil {
		t.Fatalf("VerifyOrgAuditChain falló: %v", err)
	}
}
