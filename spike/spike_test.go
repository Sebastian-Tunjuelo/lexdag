package spike

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

func TestNormalizationAndParity(t *testing.T) {
	base := loadFixture(t, "sla_base.md")
	docNFC, err := ParseDocument(base)
	if err != nil {
		t.Fatalf("parse NFC: %v", err)
	}

	// Build equivalent with BOM, CRLF, trailing spaces/tabs, and NFD Unicode.
	nfd := norm.NFD.Bytes(base)
	withCRLF := strings.ReplaceAll(string(nfd), "\n", "  \t\r\n")
	dirty := append([]byte{0xEF, 0xBB, 0xBF}, []byte(withCRLF)...)

	docDirty, err := ParseDocument(dirty)
	if err != nil {
		t.Fatalf("parse dirty: %v", err)
	}

	if docNFC.DocHash != docDirty.DocHash {
		t.Fatalf("expected identical DocHash after normalization:\nNFC:   %s\ndirty: %s", docNFC.DocHash, docDirty.DocHash)
	}
}

func TestStrictGrammarRejections(t *testing.T) {
	validBase := `---
doc_key: test-doc
title: Prueba
doc_type: sla
---
`
	cases := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"missing id", "## 1. Sin identificador\n\nTexto.\n", true},
		{"duplicate id", "## 1. Uno {#dup}\n\nTexto.\n\n## 2. Dos {#dup}\n\nOtro.\n", true},
		{"setext heading", "Titulo setext {#setext}\n===\n\nTexto.\n", true},
		{"heading in blockquote", "> ## 1. Citado {#citado}\n\nTexto.\n", true},
		{"heading in list", "- ## 1. En lista {#lista}\n", true},
		{"raw html block", "## 1. Html {#html}\n\n<div>bloque</div>\n", true},
		{"inline raw html", "## 1. Span {#span}\n\nTexto con <span class=\"x\">html</span>.\n", true},
		{"hash in fenced code block ok", "## 1. Codigo {#codigo}\n\n```sh\n# esto no es heading\necho ok\n```\n", false},
		{"gfm table ok", "## 1. Tabla {#tabla}\n\n| A | B |\n|---|---|\n| 1 | 2 |\n", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseDocument([]byte(validBase + tc.body))
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected no error for %s, got: %v", tc.name, err)
			}
		})
	}
}

func TestParentExcludesChildBody(t *testing.T) {
	base, err := ParseDocument(loadFixture(t, "sla_base.md"))
	if err != nil {
		t.Fatalf("parse base: %v", err)
	}
	branchB, err := ParseDocument(loadFixture(t, "sla_branch_b.md"))
	if err != nil {
		t.Fatalf("parse branchB: %v", err)
	}

	pBase := base.Clauses[base.ByID["limitacion-responsabilidad"]]
	pB := branchB.Clauses[branchB.ByID["limitacion-responsabilidad"]]
	if pBase.ClauseHash != pB.ClauseHash {
		t.Fatalf("editing child #tope-general must not change parent #limitacion-responsabilidad hash")
	}

	cBase := base.Clauses[base.ByID["tope-general"]]
	cB := branchB.Clauses[branchB.ByID["tope-general"]]
	if cBase.ClauseHash == cB.ClauseHash {
		t.Fatalf("expected child #tope-general hash to change")
	}
}

func TestRenumberingPreservesHash(t *testing.T) {
	base, err := ParseDocument(loadFixture(t, "sla_base.md"))
	if err != nil {
		t.Fatalf("parse base: %v", err)
	}
	branchA, err := ParseDocument(loadFixture(t, "sla_branch_a.md"))
	if err != nil {
		t.Fatalf("parse branchA: %v", err)
	}

	diff := DiffDocuments(base, branchA)
	ch, ok := diff.Clauses["limitacion-responsabilidad"]
	if !ok {
		t.Fatalf("expected change entry for limitacion-responsabilidad")
	}
	if ch.Modified {
		t.Fatalf("expected Modified=false when only renumbering ## 4. -> ## 7., got Modified=true")
	}
	if !ch.Moved {
		t.Fatalf("expected Moved=true for limitacion-responsabilidad")
	}

	// Child clause #tope-general kept parent limitacion-responsabilidad and position 0 -> NOT moved, NOT modified!
	if childCh, exists := diff.Clauses["tope-general"]; exists {
		t.Fatalf("expected child #tope-general unchanged (only ordinal 4.1 -> 7.1), got: %+v", childCh)
	}
}

func TestLCSNoFalseMovedOnInsert(t *testing.T) {
	baseSrc := `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Uno {#uno}

Texto uno.

## 2. Dos {#dos}

Texto dos.

## 3. Tres {#tres}

Texto tres.
`
	withInsert := `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Intro {#intro}

Texto nuevo.

## 2. Uno {#uno}

Texto uno.

## 3. Dos {#dos}

Texto dos.

## 4. Tres {#tres}

Texto tres.
`
	base, err := ParseDocument([]byte(baseSrc))
	if err != nil {
		t.Fatalf("parse base: %v", err)
	}
	target, err := ParseDocument([]byte(withInsert))
	if err != nil {
		t.Fatalf("parse target: %v", err)
	}

	diff := DiffDocuments(base, target)
	if len(diff.Clauses) != 1 {
		t.Fatalf("expected only #intro Added (no false Moved), got: %+v", diff.Clauses)
	}
	if !diff.Clauses["intro"].Added {
		t.Fatalf("expected #intro Added=true")
	}
}

func TestOrthogonalMovedAndModified(t *testing.T) {
	baseSrc := `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Uno {#uno}

Texto uno.

## 2. Dos {#dos}

Texto dos.

## 3. Tres {#tres}

Texto tres.
`
	movedAndEdited := `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Dos {#dos}

Texto dos.

## 2. Tres {#tres}

Texto tres.

## 3. Uno {#uno}

Texto uno modificado.
`
	base, _ := ParseDocument([]byte(baseSrc))
	target, _ := ParseDocument([]byte(movedAndEdited))

	diff := DiffDocuments(base, target)
	ch := diff.Clauses["uno"]
	if !ch.Moved || !ch.Modified {
		t.Fatalf("expected Moved=true && Modified=true for #uno, got: %+v", ch)
	}
}

func TestCrossReferencesAndDanglingCheck(t *testing.T) {
	base, err := ParseDocument(loadFixture(t, "sla_base.md"))
	if err != nil {
		t.Fatalf("parse base: %v", err)
	}
	if dangling := CheckDanglingRefs(base); len(dangling) != 0 {
		t.Fatalf("expected 0 dangling refs in sla_base.md, got: %+v", dangling)
	}

	brokenSrc := strings.Replace(string(loadFixture(t, "sla_base.md")), "#tabla-terminos-clave", "#clausula-inexistente", 1)
	broken, err := ParseDocument([]byte(brokenSrc))
	if err != nil {
		t.Fatalf("parse broken: %v", err)
	}
	dangling := CheckDanglingRefs(broken)
	if len(dangling) != 1 || dangling[0].FromClauseID != "niveles-servicio" || dangling[0].TargetID != "clausula-inexistente" {
		t.Fatalf("unexpected dangling refs: %+v", dangling)
	}
}

func TestFlagshipScenarioMergeAndCrossDocTerms(t *testing.T) {
	base, err := ParseDocument(loadFixture(t, "sla_base.md"))
	if err != nil {
		t.Fatalf("parse base: %v", err)
	}
	branchA, err := ParseDocument(loadFixture(t, "sla_branch_a.md"))
	if err != nil {
		t.Fatalf("parse branchA: %v", err)
	}
	branchB, err := ParseDocument(loadFixture(t, "sla_branch_b.md"))
	if err != nil {
		t.Fatalf("parse branchB: %v", err)
	}
	csa, err := ParseDocument(loadFixture(t, "csa_sibling.md"))
	if err != nil {
		t.Fatalf("parse csa: %v", err)
	}

	// 3-way merge: Branch A reorders #limitacion-responsabilidad; Branch B edits child #tope-general and uptime_sla_pct.
	merged := ThreeWayMerge(base, branchA, branchB)
	if len(merged.Conflicts) != 0 {
		t.Fatalf("expected 0 merge conflicts, got: %+v", merged.Conflicts)
	}
	// Verify order came from branchA (limitacion-responsabilidad is last).
	rootOrder := merged.Order[""]
	if rootOrder[len(rootOrder)-1] != "limitacion-responsabilidad" {
		t.Fatalf("expected limitacion-responsabilidad moved to end, got order: %v", rootOrder)
	}
	// Verify edited child content came from branchB.
	if !strings.Contains(merged.Clauses["tope-general"].NormalizedBody, "6 meses") {
		t.Fatalf("expected merged #tope-general to contain '6 meses', got: %q", merged.Clauses["tope-general"].NormalizedBody)
	}
	// Verify merged term came from branchB.
	if merged.Terms["uptime_sla_pct"].Value != "99.5" {
		t.Fatalf("expected merged uptime_sla_pct=99.5, got: %+v", merged.Terms["uptime_sla_pct"])
	}

	// Cross-document rule check on merged SLA vs sibling CSA.
	mergedSLA := *branchA
	mergedSLA.Meta.Terms = merged.Terms
	docs := map[string]*Document{
		"sla-cloud": &mergedSLA,
		"csa-cloud": csa,
	}
	ok, reason := EvaluateTermRule(docs, TermRule{
		LeftDoc: "sla-cloud", LeftTerm: "uptime_sla_pct",
		Op: ">=",
		RightDoc: "csa-cloud", RightTerm: "uptime_sla_pct",
	})
	if ok {
		t.Fatalf("expected cross-doc term violation (99.5 < 99.9)")
	}
	if !strings.Contains(reason, "99.5") || !strings.Contains(reason, "99.9") {
		t.Fatalf("unexpected violation reason: %s", reason)
	}

	// Cross-unit normalization check: 30 days != 5 years (1825 days).
	ok2, reason2 := EvaluateTermRule(docs, TermRule{
		LeftDoc: "sla-cloud", LeftTerm: "credit_claim_window",
		Op: "=",
		RightDoc: "csa-cloud", RightTerm: "data_retention",
	})
	if ok2 {
		t.Fatalf("expected unit-normalized violation (30 days != 1825 days)")
	}
	if !strings.Contains(reason2, "30 days") || !strings.Contains(reason2, "1825 days") {
		t.Fatalf("unexpected unit violation reason: %s", reason2)
	}
}

func buildSyntheticDoc(n int, mutateIdx int) []byte {
	var b strings.Builder
	b.WriteString("---\ndoc_key: bench-doc\ntitle: Benchmark\ndoc_type: sla\n---\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "## %d. Cláusula %d {#clausula-%d}\n\n", i+1, i+1, i+1)
		if i == mutateIdx {
			fmt.Fprintf(&b, "Contenido modificado de la cláusula %d con obligaciones verificables.\n\n", i+1)
		} else {
			fmt.Fprintf(&b, "Contenido estándar de la cláusula %d con obligaciones verificables.\n\n", i+1)
		}
	}
	return []byte(b.String())
}

func BenchmarkParseHashDiff1000Clauses(b *testing.B) {
	rawA := buildSyntheticDoc(1000, -1)
	rawB := buildSyntheticDoc(1000, 500)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		docA, err := ParseDocument(rawA)
		if err != nil {
			b.Fatal(err)
		}
		docB, err := ParseDocument(rawB)
		if err != nil {
			b.Fatal(err)
		}
		_ = DiffDocuments(docA, docB)
	}
}
