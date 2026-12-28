package dag

import (
	"errors"
	"strings"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"pgregory.net/rapid"
)

func mustParseDocForTreeTest(t *testing.T, md string) *clause.Document {
	t.Helper()
	doc, err := clause.ParseDocument([]byte(md))
	if err != nil {
		t.Fatalf("ParseDocument falló: %v\n%s", err, md)
	}
	return doc
}

func mustParseRulesForTreeTest(t *testing.T, raw string) *RuleSet {
	t.Helper()
	rs, err := ParseRules([]byte(raw))
	if err != nil {
		t.Fatalf("ParseRules falló: %v\n%s", err, raw)
	}
	return &rs
}

func TestRF1_ThreeWayMergeTrees(t *testing.T) {
	baseCSAMD := `---
doc_key: csa-cloud
title: Acuerdo CSA
doc_type: csa
terms:
  aviso_previo:
    value: "30"
    unit: days
---

## 1. Objeto {#objeto}

Prestación del servicio SaaS.
`
	oursCSAMD := `---
doc_key: csa-cloud
title: Acuerdo CSA
doc_type: csa
terms:
  aviso_previo:
    value: "30"
    unit: days
---

## 1. Objeto {#objeto}

Prestación del servicio SaaS corporativo.
`
	theirsSLAMDFull := `---
doc_key: sla-cloud
title: Acuerdo SLA
doc_type: sla
terms:
  aviso_previo:
    value: "15"
    unit: days
---

## 1. Disponibilidad {#disponibilidad}

Disponibilidad 99.9%.
`
	baseRulesYAML := `version: 1
rules:
  - id: aviso-sla-csa
    left:
      doc_key: sla-cloud
      term: aviso_previo
    op: "<="
    right:
      doc_key: csa-cloud
      term: aviso_previo
    message: El aviso del SLA no puede superar el del CSA.
`
	oursRulesYAML := `version: 1
rules:
  - id: aviso-sla-csa
    left:
      doc_key: sla-cloud
      term: aviso_previo
    op: "="
    right:
      doc_key: csa-cloud
      term: aviso_previo
    message: El aviso del SLA debe igualar el del CSA.
`
	theirsRulesYAML := `version: 1
rules:
  - id: aviso-sla-csa
    left:
      doc_key: sla-cloud
      term: aviso_previo
    op: ">="
    right:
      doc_key: csa-cloud
      term: aviso_previo
    message: El aviso del SLA debe ser al menos el del CSA.
`

	t.Run("fusiona documentos sobrevivientes, añadidos, eliminados y reglas sin mutar entradas", func(t *testing.T) {
		baseCSA := mustParseDocForTreeTest(t, baseCSAMD)
		oursCSA := mustParseDocForTreeTest(t, oursCSAMD)
		theirsCSA := mustParseDocForTreeTest(t, baseCSAMD)
		removedDoc := mustParseDocForTreeTest(t, `---
doc_key: dpa-old
title: DPA Antiguo
doc_type: dpa
---

## 1. Datos {#datos}

Tratamiento previo.
`)
		newDoc := mustParseDocForTreeTest(t, theirsSLAMDFull)
		baseRules := mustParseRulesForTreeTest(t, baseRulesYAML)
		oursRules := mustParseRulesForTreeTest(t, oursRulesYAML)

		origTitle := baseCSA.Meta.Title
		origBody := oursCSA.Clauses[0].NormalizedBody

		res, err := ThreeWayMergeTrees(
			map[string]*clause.Document{"csa-cloud": baseCSA, "dpa-old": removedDoc},
			map[string]*clause.Document{"csa-cloud": oursCSA, "dpa-old": removedDoc},
			map[string]*clause.Document{"csa-cloud": theirsCSA, "sla-cloud": newDoc},
			baseRules, oursRules, baseRules,
			baseRulesYAML, oursRulesYAML, baseRulesYAML,
		)
		if err != nil {
			t.Fatalf("ThreeWayMergeTrees error inesperado: %v", err)
		}
		if res.HasConflicts() {
			t.Fatalf("no esperaba conflictos: %+v", res.Conflicts)
		}
		if len(res.Documents) != 2 {
			t.Fatalf("esperaba 2 documentos fusionados, obtuve %d", len(res.Documents))
		}
		if _, exists := res.Documents["dpa-old"]; exists {
			t.Fatalf("dpa-old debió eliminarse limpiamente")
		}
		if !res.HasRules || res.Rules == nil || res.Rules.Rules[0].Op != "=" {
			t.Fatalf("regla fusionada esperada '=', obtuve: %+v", res.Rules)
		}
		if len(res.RepoTreeHash) != 64 {
			t.Fatalf("RepoTreeHash inválido: %q", res.RepoTreeHash)
		}
		if baseCSA.Meta.Title != origTitle || oursCSA.Clauses[0].NormalizedBody != origBody {
			t.Fatalf("ThreeWayMergeTrees mutó entradas")
		}
		if !strings.Contains(res.RawMarkdown["csa-cloud"], "corporativo") {
			t.Fatalf("RawMarkdown no refleja cambio fusionado: %s", res.RawMarkdown["csa-cloud"])
		}
	})

	t.Run("detecta doc_add_add convergente vs divergente", func(t *testing.T) {
		docA := mustParseDocForTreeTest(t, theirsSLAMDFull)
		docB := mustParseDocForTreeTest(t, theirsSLAMDFull)
		docDiff := mustParseDocForTreeTest(t, strings.ReplaceAll(theirsSLAMDFull, "99.9%", "99.99%"))

		conv, err := ThreeWayMergeTrees(
			nil,
			map[string]*clause.Document{"sla-cloud": docA},
			map[string]*clause.Document{"sla-cloud": docB},
			nil, nil, nil, "", "", "",
		)
		if err != nil || conv.HasConflicts() || len(conv.Documents) != 1 {
			t.Fatalf("add/add idéntico debía converger: err=%v conflicts=%+v", err, conv.Conflicts)
		}

		div, err := ThreeWayMergeTrees(
			nil,
			map[string]*clause.Document{"sla-cloud": docA},
			map[string]*clause.Document{"sla-cloud": docDiff},
			nil, nil, nil, "", "", "",
		)
		if err != nil {
			t.Fatalf("error inesperado: %v", err)
		}
		if !div.HasConflicts() || div.Documents != nil || div.Conflicts[0].Kind != ConflictDocAddAdd {
			t.Fatalf("esperaba doc_add_add, obtuve: %+v", div.Conflicts)
		}
		var domErr *DomainError
		if !errors.As(div.ConflictError(), &domErr) || domErr.Code != ErrCodeMergeConflict {
			t.Fatalf("ConflictError debía retornar MERGE_CONFLICT, obtuve: %v", div.ConflictError())
		}
	})

	t.Run("detecta doc_delete_modify, rules_conflict y conflictos intra-documento", func(t *testing.T) {
		baseCSA := mustParseDocForTreeTest(t, baseCSAMD)
		oursCSA := mustParseDocForTreeTest(t, oursCSAMD)
		theirsCSA := mustParseDocForTreeTest(t, strings.ReplaceAll(baseCSAMD, "Prestación del servicio SaaS.", "Prestación alternativa."))
		sla := mustParseDocForTreeTest(t, theirsSLAMDFull)
		slaMod := mustParseDocForTreeTest(t, strings.ReplaceAll(theirsSLAMDFull, "99.9%", "99.95%"))

		baseRules := mustParseRulesForTreeTest(t, baseRulesYAML)
		oursRules := mustParseRulesForTreeTest(t, oursRulesYAML)
		theirsRules := mustParseRulesForTreeTest(t, theirsRulesYAML)

		res, err := ThreeWayMergeTrees(
			map[string]*clause.Document{"csa-cloud": baseCSA, "sla-cloud": sla},
			map[string]*clause.Document{"csa-cloud": oursCSA, "sla-cloud": slaMod},
			map[string]*clause.Document{"csa-cloud": theirsCSA},
			baseRules, oursRules, theirsRules,
			baseRulesYAML, oursRulesYAML, theirsRulesYAML,
		)
		if err != nil {
			t.Fatalf("error inesperado: %v", err)
		}
		if len(res.Conflicts) != 3 {
			t.Fatalf("esperaba 3 conflictos ordenados, obtuve %d: %+v", len(res.Conflicts), res.Conflicts)
		}
		if res.Conflicts[0].DocKey != "" || res.Conflicts[0].Kind != ConflictRules || res.Conflicts[0].Target != "rules:.lexdag/rules.yaml" {
			t.Fatalf("conflicto #0 esperado rules_conflict, obtuve %+v", res.Conflicts[0])
		}
		if res.Conflicts[1].DocKey != "csa-cloud" || res.Conflicts[1].Kind != ConflictClauseContent {
			t.Fatalf("conflicto #1 esperado clause_content en csa-cloud, obtuve %+v", res.Conflicts[1])
		}
		if res.Conflicts[2].DocKey != "sla-cloud" || res.Conflicts[2].Kind != ConflictDocDeleteModify {
			t.Fatalf("conflicto #2 esperado doc_delete_modify en sla-cloud, obtuve %+v", res.Conflicts[2])
		}
	})

	t.Run("propaga MAX_HEADING_DEPTH_EXCEEDED al reubicar subárbol sobre nivel 6", func(t *testing.T) {
		baseDoc := mustParseDocForTreeTest(t, `---
doc_key: deep-doc
title: Deep
doc_type: csa
---

# Uno {#uno}

## Dos {#dos}

### Tres {#tres}

#### Cuatro {#cuatro}

##### Cinco {#cinco}

# Raiz {#raiz}

## Hija {#hija}
`)
		// ours mueve Hija bajo Cinco (nivel 6, gap 1).
		oursDoc := mustParseDocForTreeTest(t, `---
doc_key: deep-doc
title: Deep
doc_type: csa
---

# Uno {#uno}

## Dos {#dos}

### Tres {#tres}

#### Cuatro {#cuatro}

##### Cinco {#cinco}

###### Hija {#hija}

# Raiz {#raiz}
`)
		// theirs añade Nieta bajo Hija (gap 1); al fusionar Hija=6 + gap 1 -> Nieta=7 (>6).
		theirsDoc := mustParseDocForTreeTest(t, `---
doc_key: deep-doc
title: Deep
doc_type: csa
---

# Uno {#uno}

## Dos {#dos}

### Tres {#tres}

#### Cuatro {#cuatro}

##### Cinco {#cinco}

# Raiz {#raiz}

## Hija {#hija}

### Nieta {#nieta}
`)
		_, err := ThreeWayMergeTrees(
			map[string]*clause.Document{"deep-doc": baseDoc},
			map[string]*clause.Document{"deep-doc": oursDoc},
			map[string]*clause.Document{"deep-doc": theirsDoc},
			nil, nil, nil, "", "", "",
		)
		var domErr *DomainError
		if !errors.As(err, &domErr) || domErr.Code != ErrCodeMaxHeadingDepthExceeded {
			t.Fatalf("esperaba MAX_HEADING_DEPTH_EXCEEDED, obtuve: %v", err)
		}
	})

	t.Run("propiedad rapid: ThreeWayMergeTrees es determinístico e idempotente", func(t *testing.T) {
		rapid.Check(t, func(rt *rapid.T) {
			txt := rapid.StringMatching(`[A-Za-z0-9 ]{3,20}`).Draw(rt, "body")
			days := rapid.SampledFrom([]string{"15", "30", "45"}).Draw(rt, "days")
			md := "---\ndoc_key: prop-doc\ntitle: Doc Prop\ndoc_type: csa\nterms:\n  plazo:\n    value: \"" + days + "\"\n    unit: days\n---\n\n## 1. Cláusula {#uno}\n\n" + txt + ".\n"
			doc, err := clause.ParseDocument([]byte(md))
			if err != nil {
				rt.Fatalf("parse: %v", err)
			}
			trees := map[string]*clause.Document{"prop-doc": doc}
			r1, err := ThreeWayMergeTrees(trees, trees, trees, nil, nil, nil, "", "", "")
			if err != nil || r1.HasConflicts() {
				rt.Fatalf("merge idempotente falló: err=%v conflicts=%+v", err, r1.Conflicts)
			}
			r2, err := ThreeWayMergeTrees(r1.Documents, r1.Documents, r1.Documents, nil, nil, nil, "", "", "")
			if err != nil || r2.HasConflicts() {
				rt.Fatalf("segundo merge falló: err=%v conflicts=%+v", err, r2.Conflicts)
			}
			if r1.RepoTreeHash != r2.RepoTreeHash {
				rt.Fatalf("RepoTreeHash no idempotente: %s != %s", r1.RepoTreeHash, r2.RepoTreeHash)
			}
		})
	})

	t.Run("RF-1: ThreeWayMergeTreesForResolution conserva documentos y reglas no conflictivos", func(t *testing.T) {
		baseShared := mustParseDocForTreeTest(t, `---
doc_key: sla
title: SLA Base
doc_type: sla
---

## 1. Disponibilidad {#disp}

El servicio operará al 99.5%.
`)
		oursShared := mustParseDocForTreeTest(t, `---
doc_key: sla
title: SLA Base
doc_type: sla
---

## 1. Disponibilidad {#disp}

El servicio operará al 99.9%.
`)
		theirsShared := mustParseDocForTreeTest(t, `---
doc_key: sla
title: SLA Base
doc_type: sla
---

## 1. Disponibilidad {#disp}

El servicio operará al 99.8%.
`)
		theirsNew := mustParseDocForTreeTest(t, `---
doc_key: dpa
title: DPA Main
doc_type: dpa
---

## 1. Datos {#datos}

Tratamiento bajo instrucciones escritas.
`)
		oursNew := mustParseDocForTreeTest(t, `---
doc_key: anexo
title: Anexo Ours
doc_type: csa
---

## 1. Soporte {#soporte}

Soporte horario laboral.
`)
		theirsRulesYAML := `version: 1
rules:
  - id: r1
    left: { doc_key: sla, term: plazo }
    op: ">="
    right: { doc_key: dpa, term: plazo }
    message: "SLA debe cubrir DPA"
`
		theirsRules, err := ParseRules([]byte(theirsRulesYAML))
		if err != nil {
			t.Fatalf("ParseRules: %v", err)
		}

		// ThreeWayMergeTrees mantiene el contrato original (Documents == nil en conflicto).
		orig, err := ThreeWayMergeTrees(
			map[string]*clause.Document{"sla": baseShared},
			map[string]*clause.Document{"sla": oursShared, "anexo": oursNew},
			map[string]*clause.Document{"sla": theirsShared, "dpa": theirsNew},
			nil, nil, &theirsRules,
			"", "", theirsRulesYAML,
		)
		if err != nil {
			t.Fatalf("ThreeWayMergeTrees error: %v", err)
		}
		if !orig.HasConflicts() || orig.Documents != nil {
			t.Fatalf("contrato original roto: conflicts=%d docsNil=%v", len(orig.Conflicts), orig.Documents == nil)
		}

		// ThreeWayMergeTreesForResolution conserva no conflictivos de ours y theirs.
		res, err := ThreeWayMergeTreesForResolution(
			map[string]*clause.Document{"sla": baseShared},
			map[string]*clause.Document{"sla": oursShared, "anexo": oursNew},
			map[string]*clause.Document{"sla": theirsShared, "dpa": theirsNew},
			nil, nil, &theirsRules,
			"", "", theirsRulesYAML,
		)
		if err != nil {
			t.Fatalf("ThreeWayMergeTreesForResolution error: %v", err)
		}
		if !res.HasConflicts() || len(res.Conflicts) != 1 || res.Conflicts[0].DocKey != "sla" {
			t.Fatalf("conflictos inesperados: %+v", res.Conflicts)
		}
		if _, hasSLA := res.Documents["sla"]; hasSLA {
			t.Fatalf("el documento en conflicto sla no debe estar en Documents")
		}
		if _, hasDPA := res.Documents["dpa"]; !hasDPA {
			t.Fatalf("esperaba conservar dpa no conflictivo de theirs")
		}
		if _, hasAnexo := res.Documents["anexo"]; !hasAnexo {
			t.Fatalf("esperaba conservar anexo no conflictivo de ours")
		}
		if res.RawMarkdown["dpa"] == "" || res.RawMarkdown["anexo"] == "" {
			t.Fatalf("esperaba RawMarkdown renderizado para documentos no conflictivos")
		}
		if !res.HasRules || res.Rules == nil || len(res.Rules.Rules) != 1 {
			t.Fatalf("esperaba conservar reglas no conflictivas de theirs")
		}
		if res.RepoTreeHash != "" {
			t.Fatalf("RepoTreeHash debe quedar vacío mientras existan conflictos, obtuve %q", res.RepoTreeHash)
		}
	})
}
