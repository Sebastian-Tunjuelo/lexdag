package governance

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"pgregory.net/rapid"
)

func TestRF1_ValidateTargetKey(t *testing.T) {
	valid := []string{
		"rules:.lexdag/rules.yaml",
		"doc:csa-cloud",
		"doc:csa-cloud:meta",
		"doc:csa-cloud:preambulo",
		"doc:csa-cloud:clause:sla-uptime",
		"doc:csa-cloud:term:aviso_previo",
	}
	for _, tk := range valid {
		if err := ValidateTargetKey(tk); err != nil {
			t.Errorf("ValidateTargetKey(%q) esperaba válido, obtuve: %v", tk, err)
		}
	}

	invalid := []string{
		"",
		"rules:other.yaml",
		"doc:",
		"doc:INVALID",
		"doc:csa-cloud:unknown",
		"doc:csa-cloud:clause:",
		"doc:csa-cloud:clause:BAD_ID",
		"doc:csa-cloud:term:",
		"doc:csa-cloud:term:   ",
		"doc:csa-cloud:term:con\nsalto",
		"doc:csa-cloud:term:" + strings.Repeat("a", 129),
		"other:foo",
	}
	for _, tk := range invalid {
		if err := ValidateTargetKey(tk); err == nil {
			t.Errorf("ValidateTargetKey(%q) esperaba error, obtuve nil", tk)
		}
	}
}

func TestRF1_ExtractSubstantiveChanges(t *testing.T) {
	termOld := dag.CanonicalTerm{Dimension: dag.DimDurationExact, CanonicalUnit: "days", CanonicalValue: "30"}
	termNew := dag.CanonicalTerm{Dimension: dag.DimDurationExact, CanonicalUnit: "days", CanonicalValue: "45"}

	diff := dag.RepoDiff{
		AddedDocs:    []string{"dpa-cloud"},
		RemovedDocs:  []string{"nda-old"},
		RulesChanged: true,
		ModifiedDocs: map[string]dag.DocDiff{
			"sla-cloud": {
				DocKey:          "sla-cloud",
				MetadataChanged: true,
				PreambleChanged: true,
				TermChanges: []dag.TermChange{
					{Key: "aviso_previo", Old: &termOld, New: &termNew},
				},
				Clauses: map[string]dag.ClauseChange{
					"solo-reorder": {
						ID:        "solo-reorder",
						Moved:     true,
						OldParent: "padre-a",
						NewParent: "padre-a",
					},
					"moved-cross-parent": {
						ID:        "moved-cross-parent",
						Moved:     true,
						OldParent: "padre-a",
						NewParent: "padre-b",
					},
					"editada": {
						ID:       "editada",
						Modified: true,
						Moved:    true,
					},
					"nueva": {
						ID:    "nueva",
						Added: true,
					},
					"borrada": {
						ID:      "borrada",
						Removed: true,
					},
				},
			},
		},
	}

	changes := ExtractSubstantiveChanges(diff)
	gotKeys := make([]string, 0, len(changes))
	for _, c := range changes {
		gotKeys = append(gotKeys, c.TargetKey)
	}

	wantKeys := []string{
		"doc:dpa-cloud",
		"doc:nda-old",
		"doc:sla-cloud:clause:borrada",
		"doc:sla-cloud:clause:editada",
		"doc:sla-cloud:clause:moved-cross-parent",
		"doc:sla-cloud:clause:nueva",
		"doc:sla-cloud:meta",
		"doc:sla-cloud:preambulo",
		"doc:sla-cloud:term:aviso_previo",
		"rules:.lexdag/rules.yaml",
	}
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("ExtractSubstantiveChanges distinto:\nobtuve: %v\nesperaba: %v", gotKeys, wantKeys)
	}
}

func TestRF1_ResolveApproverEligibility(t *testing.T) {
	graph := dag.MemoryCommitGraph{
		"c0": {},
		"m1": {"c0"},
		"s1": {"c0"},
		"s2": {"s1", "m1"}, // sync puro realizado por approver
	}
	meta := map[string]CommitAuthorship{
		"c0": {AuthorID: "owner", IsPureSync: false},
		"m1": {AuthorID: "main-author", IsPureSync: false},
		"s1": {AuthorID: "editor", IsPureSync: false},
		"s2": {AuthorID: "approver", IsPureSync: true},
	}

	ineligible, err := ResolveApproverEligibility(graph, "s2", "m1", meta)
	if err != nil {
		t.Fatalf("ResolveApproverEligibility falló: %v", err)
	}
	if !ineligible["editor"] {
		t.Fatalf("editor debía ser inelegible (autor de s1)")
	}
	if ineligible["approver"] {
		t.Fatalf("approver NO debía ser inelegible (solo creó sync puro s2)")
	}
	if ineligible["owner"] || ineligible["main-author"] {
		t.Fatalf("autores ya presentes en targetHead no deben marcarse inelegibles: %+v", ineligible)
	}

	// Falta de metadatos de autoría falla cerrado.
	_, err = ResolveApproverEligibility(graph, "s2", "m1", map[string]CommitAuthorship{"s2": {AuthorID: "approver", IsPureSync: true}})
	var domErr *DomainError
	if !errors.As(err, &domErr) || domErr.Code != dag.ErrCodeInvalidCommitGraph {
		t.Fatalf("esperaba INVALID_COMMIT_GRAPH ante metadata faltante, obtuve: %v", err)
	}
}

func TestRF1_EvaluateMergeGatesAndAttestation(t *testing.T) {
	const (
		hSource = "1111111111111111111111111111111111111111111111111111111111111111"
		hTarget = "2222222222222222222222222222222222222222222222222222222222222222"
		hLCA    = "3333333333333333333333333333333333333333333333333333333333333333"
		hTree   = "4444444444444444444444444444444444444444444444444444444444444444"
		hEv1    = "5555555555555555555555555555555555555555555555555555555555555555"
		hEv2    = "6666666666666666666666666666666666666666666666666666666666666666"
	)

	baseInput := func() GateEvaluationInput {
		return GateEvaluationInput{
			HeadCommitHash:   hSource,
			TargetCommitHash: hTarget,
			SubstantiveChanges: []SubstantiveChange{
				{TargetKey: "doc:sla:clause:uptime", DocKey: "sla", ClauseID: "uptime", Modified: true},
			},
			Citations: []CitationRecord{
				{TargetKey: "doc:sla:clause:uptime", EvidenceID: "ev-1", EvidenceSHA256: hEv1},
			},
			ReviewsOnHead: []ReviewRecord{
				{ReviewerID: "approver-1", CommitHash: hSource, Decision: "approved", ReviewerLiveRole: RoleApprover, CreatedAtRFC3339: "2026-12-25T10:00:00Z"},
			},
			IneligibleAuthors: map[string]bool{"editor-1": true},
			Checks: []CheckRecord{
				{CheckType: "dangling_refs", HeadCommitHash: hSource, TargetCommitHash: hTarget, Status: "passed", CriticalCount: 0},
				{CheckType: "term_rules", HeadCommitHash: hSource, TargetCommitHash: hTarget, Status: "passed", CriticalCount: 0},
			},
		}
	}

	t.Run("caso feliz pasa las 4 compuertas", func(t *testing.T) {
		rep := EvaluateMergeGates(baseInput())
		if !rep.ReadyToMerge || len(rep.FailedGates) != 0 {
			t.Fatalf("esperaba ReadyToMerge=true sin fallos: %+v", rep)
		}
	})

	t.Run("cada compuerta falla cerrado de forma independiente", func(t *testing.T) {
		in1 := baseInput()
		in1.Citations = nil
		if r := EvaluateMergeGates(in1); r.ReadyToMerge || r.Gate1.Passed {
			t.Fatalf("Gate 1 debía bloquear sin citas: %+v", r)
		}

		in2OldHead := baseInput()
		in2OldHead.ReviewsOnHead[0].CommitHash = hLCA
		if r := EvaluateMergeGates(in2OldHead); r.ReadyToMerge || r.Gate2.Passed {
			t.Fatalf("Gate 2 debía invalidar aprobación en head antiguo: %+v", r)
		}

		in2Self := baseInput()
		in2Self.ReviewsOnHead[0].ReviewerID = "editor-1"
		if r := EvaluateMergeGates(in2Self); r.ReadyToMerge || r.Gate2.Passed {
			t.Fatalf("Gate 2 debía bloquear auto-aprobación: %+v", r)
		}

		in2Demoted := baseInput()
		in2Demoted.ReviewsOnHead[0].ReviewerLiveRole = RoleViewer
		if r := EvaluateMergeGates(in2Demoted); r.ReadyToMerge || r.Gate2.Passed {
			t.Fatalf("Gate 2 debía bloquear aprobador degradado a viewer: %+v", r)
		}

		in2Changes := baseInput()
		in2Changes.ReviewsOnHead = append(in2Changes.ReviewsOnHead, ReviewRecord{
			ReviewerID: "approver-2", CommitHash: hSource, Decision: "changes_requested", ReviewerLiveRole: RoleOwner,
		})
		if r := EvaluateMergeGates(in2Changes); r.ReadyToMerge || r.Gate2.Passed {
			t.Fatalf("Gate 2 debía bloquear ante changes_requested vigente: %+v", r)
		}

		in3 := baseInput()
		in3.MergeConflicts = []dag.TreeConflict{{DocKey: "sla", Kind: dag.ConflictClauseContent, Target: "uptime"}}
		if r := EvaluateMergeGates(in3); r.ReadyToMerge || r.Gate3.Passed {
			t.Fatalf("Gate 3 debía bloquear ante conflictos: %+v", r)
		}

		in4Missing := baseInput()
		in4Missing.Checks = in4Missing.Checks[:1]
		if r := EvaluateMergeGates(in4Missing); r.ReadyToMerge || r.Gate4.Passed {
			t.Fatalf("Gate 4 debía bloquear si falta check requerido: %+v", r)
		}

		in4Stale := baseInput()
		in4Stale.Checks[0].TargetCommitHash = hLCA
		if r := EvaluateMergeGates(in4Stale); r.ReadyToMerge || r.Gate4.Passed {
			t.Fatalf("Gate 4 debía bloquear ante checks desactualizados: %+v", r)
		}

		in4Crit := baseInput()
		in4Crit.Checks[1].Status = "passed"
		in4Crit.Checks[1].CriticalCount = 1
		if r := EvaluateMergeGates(in4Crit); r.ReadyToMerge || r.Gate4.Passed {
			t.Fatalf("Gate 4 debía bloquear ante critical_count > 0: %+v", r)
		}
	})

	t.Run("propiedad rapid: HashGateAttestationV1 es invariante al orden y sensible a mutaciones", func(t *testing.T) {
		rapid.Check(t, func(rt *rapid.T) {
			cits := []AttestedCitation{
				{TargetKey: "doc:a:clause:uno", EvidenceID: "ev-1", EvidenceSHA256: hEv1},
				{TargetKey: "doc:b:preambulo", EvidenceID: "ev-2", EvidenceSHA256: hEv2},
			}
			apps := []AttestedApproval{
				{ReviewerID: "u1", CommitHash: hSource, Role: "approver", CreatedAtRFC3339: "2026-12-25T10:00:00Z"},
				{ReviewerID: "u2", CommitHash: hSource, Role: "owner", CreatedAtRFC3339: "2026-12-25T10:05:00Z"},
			}
			checks := []AttestedCheck{
				{CheckType: "dangling_refs", Status: "passed", CriticalCount: 0, WarningCount: 0},
				{CheckType: "term_rules", Status: "passed", CriticalCount: 0, WarningCount: 1},
			}
			p1 := GateAttestationPayload{
				Version:            "v1",
				OrganizationID:     "org-1",
				RepoID:             "repo-1",
				PRID:               "pr-1",
				PRNumber:           1,
				SourceHeadHash:     hSource,
				TargetHeadHash:     hTarget,
				LCACommitHash:      hLCA,
				MergedRepoTreeHash: hTree,
				Citations:          slices.Clone(cits),
				Approvals:          slices.Clone(apps),
				Checks:             slices.Clone(checks),
			}
			hash1, err := HashGateAttestationV1(p1)
			if err != nil || len(hash1) != 64 {
				rt.Fatalf("HashGateAttestationV1 falló: hash=%q err=%v", hash1, err)
			}

			// Permutar slices aleatoriamente.
			if rapid.Bool().Draw(rt, "swap_cits") {
				slices.Reverse(cits)
			}
			if rapid.Bool().Draw(rt, "swap_apps") {
				slices.Reverse(apps)
			}
			if rapid.Bool().Draw(rt, "swap_checks") {
				slices.Reverse(checks)
			}
			p2 := p1
			p2.Citations = cits
			p2.Approvals = apps
			p2.Checks = checks
			hash2, err := HashGateAttestationV1(p2)
			if err != nil || hash1 != hash2 {
				rt.Fatalf("HashGateAttestationV1 debe ser invariante al orden: %s != %s (err=%v)", hash1, hash2, err)
			}

			// Alterar un campo produce hash distinto.
			p3 := p1
			p3.PRNumber = rapid.Int32Range(2, 1000).Draw(rt, "pr_num")
			hash3, err := HashGateAttestationV1(p3)
			if err != nil || hash3 == hash1 {
				rt.Fatalf("alterar PRNumber debía cambiar el hash")
			}
		})
	})
}
