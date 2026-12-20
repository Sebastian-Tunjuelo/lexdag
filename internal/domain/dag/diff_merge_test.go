package dag

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
)

func mustParseDoc(t *testing.T, src string) *clause.Document {
	t.Helper()
	doc, err := clause.ParseDocument([]byte(src))
	if err != nil {
		t.Fatalf("ParseDocument falló: %v\n--- src ---\n%s", err, src)
	}
	return doc
}

func TestRF1_DiffDocuments(t *testing.T) {
	t.Run("RF-1: DiffDocuments calcula Moved por LIS sin falsos positivos, separa Modified, detecta LevelChanged/PreambleChanged y normaliza terms", func(t *testing.T) {
		baseSrc := `---
doc_key: sla-cloud
title: Acuerdo de Nivel de Servicio
doc_type: sla
terms:
  uptime_sla_pct:
    value: "99.9"
    unit: percent
  term_len:
    value: 1
    unit: years
  legacy_fee:
    value: 50
    unit: USD
---
Preámbulo inicial.

## 1. Objeto {#objeto}

Alcance general del servicio.

## 2. Disponibilidad {#disponibilidad}

Compromiso mensual.

## 3. Soporte {#soporte}

Mesa de ayuda.

## 4. Limitación de responsabilidad {#limitacion}

Texto del padre.

### 4.1 Tope general {#tope-general}

El tope será de 12 meses.
`
		targetReorderedSrc := `---
doc_key: sla-cloud
title: Acuerdo de Nivel de Servicio v2
doc_type: sla
terms:
  uptime_sla_pct:
    value: "99.90"
    unit: percent
  term_len:
    value: 12
    unit: months
  credit_window:
    value: 30
    unit: days
---
Preámbulo actualizado.

## 0. Intro {#intro}

Cláusula insertada al índice 0.

## 1. Objeto {#objeto}

Alcance general del servicio.

## 2. Soporte {#soporte}

Mesa de ayuda.

## 7. Limitación de responsabilidad {#limitacion}

Texto del padre.

### 7.1 Tope general {#tope-general}

El tope será de 12 meses.

## 8. Disponibilidad {#disponibilidad}

Compromiso mensual actualizado.
`
		base := mustParseDoc(t, baseSrc)
		targetReordered := mustParseDoc(t, targetReorderedSrc)

		diff, err := DiffDocuments(base, targetReordered)
		if err != nil {
			t.Fatalf("DiffDocuments falló: %v", err)
		}

		// Metadatos y preámbulo.
		if !diff.MetadataChanged || diff.OldTitle != "Acuerdo de Nivel de Servicio" || diff.NewTitle != "Acuerdo de Nivel de Servicio v2" {
			t.Fatalf("MetadataChanged inesperado: %+v", diff)
		}
		if !diff.PreambleChanged || diff.OldPreambleHash == diff.NewPreambleHash || diff.OldPreambleHash == "" || diff.NewPreambleHash == "" {
			t.Fatalf("PreambleChanged inesperado: %+v", diff)
		}

		// Términos: solo credit_window (added) y legacy_fee (removed); uptime_sla_pct y term_len son equivalentes.
		if len(diff.TermChanges) != 2 {
			t.Fatalf("esperaba 2 TermChanges ordenados, obtuve: %+v", diff.TermChanges)
		}
		if diff.TermChanges[0].Key != "credit_window" || diff.TermChanges[0].Old != nil || diff.TermChanges[0].New == nil {
			t.Fatalf("TermChanges[0] inesperado: %+v", diff.TermChanges[0])
		}
		if diff.TermChanges[1].Key != "legacy_fee" || diff.TermChanges[1].Old == nil || diff.TermChanges[1].New != nil {
			t.Fatalf("TermChanges[1] inesperado: %+v", diff.TermChanges[1])
		}

		// Cláusula insertada al índice 0.
		if ch := diff.Clauses["intro"]; !ch.Added || ch.NewPos != 0 {
			t.Fatalf("intro debe figurar Added en pos 0: %+v", ch)
		}

		// #objeto no debe marcarse Moved (evita falso positivo por inserción al inicio).
		if ch, exists := diff.Clauses["objeto"]; exists {
			t.Fatalf("objeto no debe aparecer como cambiado: %+v", ch)
		}

		// #disponibilidad quedó fuera de la LIS única [objeto, soporte, limitacion] y cambió cuerpo -> Moved=true y Modified=true (ortogonal).
		disp := diff.Clauses["disponibilidad"]
		if !disp.Moved || !disp.Modified {
			t.Fatalf("disponibilidad debe tener Moved=true y Modified=true: %+v", disp)
		}

		if _, exists := diff.Clauses["tope-general"]; exists {
			t.Fatalf("tope-general no debe aparecer cambiado cuando solo cambia el ordinal 4.1 -> 7.1")
		}

		// Caso puro de renumeración + reordenamiento (## 4. -> ## 7. al inicio) + LevelChanged.
		baseLvl := mustParseDoc(t, `---
doc_key: sla-cloud
title: SLA
doc_type: sla
---
## 1. Uno {#uno}

Texto uno.

## 2. Dos {#dos}

Texto dos.

## 4. Limitación {#limitacion}

Texto padre.

### 4.1 Tope {#tope}

Texto hijo.
`)
		targetLvl := mustParseDoc(t, `---
doc_key: sla-cloud
title: SLA
doc_type: sla
---
## 7. Limitación {#limitacion}

Texto padre.

### 7.1 Tope {#tope}

Texto hijo.

## 1. Uno {#uno}

Texto uno.

### 2. Dos {#dos}

Texto dos.
`)
		diff2, err := DiffDocuments(baseLvl, targetLvl)
		if err != nil {
			t.Fatalf("DiffDocuments baseLvl/targetLvl falló: %v", err)
		}
		lim := diff2.Clauses["limitacion"]
		if !lim.Moved || lim.Modified {
			t.Fatalf("limitacion debe ser Moved=true, Modified=false: %+v", lim)
		}
		if _, exists := diff2.Clauses["tope"]; exists {
			t.Fatalf("tope no debe aparecer cambiado (4.1 -> 7.1)")
		}
		dos := diff2.Clauses["dos"]
		if !dos.LevelChanged || dos.OldLevel != 2 || dos.NewLevel != 3 || !dos.Moved {
			t.Fatalf("dos debe marcar LevelChanged (2->3) y cambio de padre a uno: %+v", dos)
		}

		// Caso LevelChanged puro manteniendo padre y orden.
		basePureLvl := mustParseDoc(t, `---
doc_key: sla-cloud
title: SLA
doc_type: sla
---
## 1. Uno {#uno}

Texto uno.
`)
		targetPureLvl := mustParseDoc(t, `---
doc_key: sla-cloud
title: SLA
doc_type: sla
---
### 1. Uno {#uno}

Texto uno.
`)
		diffPureLvl, err := DiffDocuments(basePureLvl, targetPureLvl)
		if err != nil {
			t.Fatalf("DiffDocuments pure level falló: %v", err)
		}
		u := diffPureLvl.Clauses["uno"]
		if !u.LevelChanged || u.OldLevel != 2 || u.NewLevel != 3 || u.Moved || u.Modified {
			t.Fatalf("uno debe marcar solo LevelChanged: %+v", u)
		}

		// Errores de doc_key distinto y término inválido.
		otherDoc := mustParseDoc(t, `---
doc_key: csa-cloud
title: CSA
doc_type: csa
---
## 1. A {#a}

X.
`)
		_, err = DiffDocuments(base, otherDoc)
		assertDomainErrCode(t, err, ErrCodeInvalidDocKey)

		badTermDoc := mustParseDoc(t, `---
doc_key: sla-cloud
title: SLA
doc_type: sla
terms:
  malo:
    value: 10
    unit: parsecs
---
## 1. A {#a}

X.
`)
		_, err = DiffDocuments(base, badTermDoc)
		assertDomainErrCode(t, err, ErrCodeUnsupportedTermUnit)
	})
}

func TestRF2_DiffTrees(t *testing.T) {
	t.Run("RF-2: DiffTrees clasifica documentos agregados/eliminados/modificados y detecta RulesChanged por HashRulesV1", func(t *testing.T) {
		docSame := mustParseDoc(t, `---
doc_key: doc-same
title: Same
doc_type: nda
---
## 1. A {#a}

Igual.
`)
		docRemoved := mustParseDoc(t, `---
doc_key: doc-removed
title: Removed
doc_type: nda
---
## 1. A {#a}

Viejo.
`)
		docModBase := mustParseDoc(t, `---
doc_key: doc-mod
title: Mod
doc_type: sla
---
## 1. A {#a}

Antes.
`)
		docModTarget := mustParseDoc(t, `---
doc_key: doc-mod
title: Mod
doc_type: sla
---
## 1. A {#a}

Después.
`)
		docAdded := mustParseDoc(t, `---
doc_key: doc-added
title: Added
doc_type: csa
---
## 1. A {#a}

Nuevo.
`)

		r1 := RuleSet{
			Version: 1,
			Rules: []Rule{
				{ID: "r-b", Left: RuleRef{DocKey: "doc-mod", Term: "a"}, Op: "=", Right: RuleRef{DocKey: "doc-added", Term: "a"}},
				{ID: "r-a", Left: RuleRef{DocKey: "doc-mod", Term: "b"}, Op: "<=", Right: RuleRef{DocKey: "doc-added", Term: "b"}},
			},
		}
		r1Reordered := RuleSet{
			Version: 1,
			Rules:   []Rule{r1.Rules[1], r1.Rules[0]},
		}
		r2 := RuleSet{
			Version: 1,
			Rules:   []Rule{r1.Rules[0]},
		}

		baseDocs := map[string]*clause.Document{
			"doc-same":    docSame,
			"doc-removed": docRemoved,
			"doc-mod":     docModBase,
		}
		targetDocs := map[string]*clause.Document{
			"doc-same":  docSame,
			"doc-mod":   docModTarget,
			"doc-added": docAdded,
		}

		// Reglas reordenadas no deben marcar RulesChanged.
		rdSameRules, err := DiffTrees(baseDocs, targetDocs, &r1, &r1Reordered)
		if err != nil {
			t.Fatalf("DiffTrees falló: %v", err)
		}
		if !reflect.DeepEqual(rdSameRules.AddedDocs, []string{"doc-added"}) {
			t.Fatalf("AddedDocs inesperado: %v", rdSameRules.AddedDocs)
		}
		if !reflect.DeepEqual(rdSameRules.RemovedDocs, []string{"doc-removed"}) {
			t.Fatalf("RemovedDocs inesperado: %v", rdSameRules.RemovedDocs)
		}
		if len(rdSameRules.ModifiedDocs) != 1 || rdSameRules.ModifiedDocs["doc-mod"].DocKey != "doc-mod" {
			t.Fatalf("ModifiedDocs inesperado: %+v", rdSameRules.ModifiedDocs)
		}
		if rdSameRules.RulesChanged {
			t.Fatalf("RulesChanged debe ser false ante simple reordenamiento YAML")
		}

		// Reglas añadidas / eliminadas / modificadas sí marcan RulesChanged.
		rdAddedRules, err := DiffTrees(baseDocs, targetDocs, nil, &r1)
		if err != nil {
			t.Fatal(err)
		}
		if !rdAddedRules.RulesChanged || rdAddedRules.OldRulesHash != "" || rdAddedRules.NewRulesHash != HashRulesV1(r1) {
			t.Fatalf("RulesChanged (añadidas) inesperado: %+v", rdAddedRules)
		}

		rdChangedRules, err := DiffTrees(baseDocs, targetDocs, &r1, &r2)
		if err != nil {
			t.Fatal(err)
		}
		if !rdChangedRules.RulesChanged || rdChangedRules.OldRulesHash == rdChangedRules.NewRulesHash {
			t.Fatalf("RulesChanged (modificadas) inesperado: %+v", rdChangedRules)
		}

		rdRemovedRules, err := DiffTrees(baseDocs, targetDocs, &r1, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !rdRemovedRules.RulesChanged || rdRemovedRules.NewRulesHash != "" {
			t.Fatalf("RulesChanged (eliminadas) inesperado: %+v", rdRemovedRules)
		}

		// Error por doc_key inconsistente con clave del mapa.
		_, err = DiffTrees(map[string]*clause.Document{"clave-distinta": docSame}, nil, nil, nil)
		assertDomainErrCode(t, err, ErrCodeInvalidDocKey)
	})
}

func TestRF3_FindLCA(t *testing.T) {
	t.Run("RF-3: FindLCA resuelve ancestro comun unico y rechaza criss-cross (MULTIPLE_LCA_DETECTED), desconectados y ciclos", func(t *testing.T) {
		// Historial lineal + bifurcación + merge previo.
		g := MemoryCommitGraph{
			"root":   nil,
			"c1":     {"root"},
			"c2":     {"c1"},
			"a1":     {"c2"},
			"b1":     {"c2"},
			"merge1": {"a1", "b1"},
			"a2":     {"merge1"},
			"b2":     {"b1"},
			"orphan": nil,
		}

		cases := []struct {
			a, b string
			want string
		}{
			{"c2", "c2", "c2"},
			{"c1", "c2", "c1"},
			{"a1", "b1", "c2"},
			{"a2", "b2", "b1"},
			{"merge1", "a1", "a1"},
		}
		for _, tc := range cases {
			got, err := FindLCA(g, tc.a, tc.b)
			if err != nil {
				t.Fatalf("FindLCA(%s, %s) falló: %v", tc.a, tc.b, err)
			}
			if got != tc.want {
				t.Fatalf("FindLCA(%s, %s) = %q, esperaba %q", tc.a, tc.b, got, tc.want)
			}
		}

		// Criss-cross con dos LCAs maximales.
		crissCross := MemoryCommitGraph{
			"root": nil,
			"lca2": {"root"},
			"lca1": {"root"},
			"topA": {"lca1", "lca2"},
			"topB": {"lca2", "lca1"},
		}
		_, err := FindLCA(crissCross, "topA", "topB")
		assertDomainErrCode(t, err, ErrCodeMultipleLCADetected)
		if !strings.Contains(err.Error(), "lca1, lca2") {
			t.Fatalf("el error MULTIPLE_LCA_DETECTED debe listar candidatos ordenados, obtuve: %v", err)
		}

		// Desconectados.
		_, err = FindLCA(g, "a1", "orphan")
		assertDomainErrCode(t, err, ErrCodeNoCommonAncestor)

		// Commit ausente y referencia padre ausente.
		_, err = FindLCA(g, "missing", "root")
		assertDomainErrCode(t, err, ErrCodeInvalidCommitGraph)

		brokenRef := MemoryCommitGraph{"c1": {"no-existe"}}
		_, err = FindLCA(brokenRef, "c1", "c1")
		assertDomainErrCode(t, err, ErrCodeInvalidCommitGraph)

		// Ciclo en el grafo.
		cyclic := MemoryCommitGraph{
			"x": {"y"},
			"y": {"x"},
		}
		_, err = FindLCA(cyclic, "x", "x")
		assertDomainErrCode(t, err, ErrCodeInvalidCommitGraph)

		// Grafo nulo.
		_, err = FindLCA(nil, "a", "b")
		assertDomainErrCode(t, err, ErrCodeInvalidCommitGraph)
	})
}

func TestRF4_ThreeWayMergeConverges(t *testing.T) {
	t.Run("RF-4: ThreeWayMerge converge escenario estrella, fusiona orden en todos los niveles y ajusta Level por delta relativo", func(t *testing.T) {
		// Escenario estrella + metadatos + preámbulo + equivalencia canónica (24 hours == 1 days).
		base := mustParseDoc(t, `---
doc_key: sla-cloud
title: SLA Base
doc_type: sla
terms:
  uptime_sla_pct:
    value: "99.9"
    unit: percent
  response_time:
    value: 1
    unit: days
---
Preámbulo original.

## 1. Objeto {#objeto}

Alcance.

## 2. Niveles {#niveles}

Disponibilidad mensual.

## 4. Limitación de responsabilidad {#limitacion}

Texto padre.

### 4.1 Tope general {#tope-general}

Tope de 12 meses.

### 4.2 Exclusiones {#exclusiones}

Exclusión A.

### 4.3 Indemnidad {#indemnidad}

Indemnidad B.
`)
		ours := mustParseDoc(t, `---
doc_key: sla-cloud
title: SLA 2026
doc_type: sla
terms:
  uptime_sla_pct:
    value: "99.9"
    unit: percent
  response_time:
    value: 24
    unit: hours
---
Preámbulo revisado por legal.

## 1. Objeto {#objeto}

Alcance.

## 2. Niveles {#niveles}

Disponibilidad mensual.

## 7. Limitación de responsabilidad {#limitacion}

Texto padre.

### 7.1 Indemnidad {#indemnidad}

Indemnidad B.

### 7.2 Tope general {#tope-general}

Tope de 12 meses.

### 7.3 Exclusiones {#exclusiones}

Exclusión A.
`)
		theirs := mustParseDoc(t, `---
doc_key: sla-cloud
title: SLA Base
doc_type: sla
terms:
  uptime_sla_pct:
    value: "99.5"
    unit: percent
  response_time:
    value: 1
    unit: days
---
Preámbulo original.

## 1. Objeto {#objeto}

Alcance.

## 2. Niveles {#niveles}

Disponibilidad mensual.

## 4. Limitación de responsabilidad {#limitacion}

Texto padre.

### 4.1 Tope general {#tope-general}

Tope de 6 meses.

### 4.2 Exclusiones {#exclusiones}

Exclusión A.

### 4.3 Indemnidad {#indemnidad}

Indemnidad B.
`)

		res, err := ThreeWayMerge(base, ours, theirs)
		if err != nil {
			t.Fatalf("ThreeWayMerge falló: %v", err)
		}
		if res.HasConflicts() || res.ConflictError() != nil || res.Document == nil {
			t.Fatalf("esperaba merge limpio sin conflictos, obtuve: %+v", res.Conflicts)
		}
		doc := res.Document
		if doc.Meta.Title != "SLA 2026" {
			t.Fatalf("título inesperado: %q", doc.Meta.Title)
		}
		if doc.Preamble != "Preámbulo revisado por legal." {
			t.Fatalf("preámbulo inesperado: %q", doc.Preamble)
		}
		if doc.Meta.Terms["uptime_sla_pct"].Value != "99.5" {
			t.Fatalf("uptime_sla_pct inesperado: %+v", doc.Meta.Terms["uptime_sla_pct"])
		}
		tope := doc.Clauses[doc.ByID["tope-general"]]
		if !strings.Contains(tope.NormalizedBody, "6 meses") {
			t.Fatalf("tope-general debe conservar '6 meses', obtuve: %q", tope.NormalizedBody)
		}
		// Orden anidado bajo #limitacion tomado de ours: indemnidad, tope-general, exclusiones.
		var kids []string
		for _, c := range doc.Clauses {
			if c.ParentID == "limitacion" {
				kids = append(kids, c.ID)
			}
		}
		wantKids := []string{"indemnidad", "tope-general", "exclusiones"}
		if !reflect.DeepEqual(kids, wantKids) {
			t.Fatalf("orden anidado bajo limitacion = %v, esperaba %v", kids, wantKids)
		}

		// Reubicación de subárbol + ajuste de Level por delta relativo + edición ortogonal de contenido.
		bMove := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Contenedor {#contenedor}

C.

### 1.1 Sub {#sub}

S.

## 2. Raíz a mover {#mover}

M.

### 2.1 Hija {#hija}

H original.
`)
		oMove := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Contenedor {#contenedor}

C.

### 1.1 Sub {#sub}

S.

#### 1.1.1 Raíz a mover {#mover}

M.

##### 1.1.1.1 Hija {#hija}

H original.
`)
		tMove := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Contenedor {#contenedor}

C.

### 1.1 Sub {#sub}

S.

## 2. Raíz a mover {#mover}

M.

### 2.1 Hija {#hija}

H editada.
`)
		resMove, err := ThreeWayMerge(bMove, oMove, tMove)
		if err != nil {
			t.Fatalf("ThreeWayMerge move falló: %v", err)
		}
		if resMove.HasConflicts() {
			t.Fatalf("esperaba 0 conflictos al mover subárbol y editar hija: %+v", resMove.Conflicts)
		}
		movedNode := resMove.Document.Clauses[resMove.Document.ByID["mover"]]
		childNode := resMove.Document.Clauses[resMove.Document.ByID["hija"]]
		if movedNode.ParentID != "sub" || movedNode.Level != 4 {
			t.Fatalf("mover inesperado: %+v", movedNode)
		}
		if childNode.ParentID != "mover" || childNode.Level != 5 || childNode.NormalizedBody != "H editada." {
			t.Fatalf("hija inesperada tras delta relativo + edición: %+v", childNode)
		}

		// Inserciones concurrentes en huecos distintos (caso d).
		bIns := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. A {#a}

A.

## 2. B {#b}

B.
`)
		oIns := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 0. X {#x}

X.

## 1. A {#a}

A.

## 2. B {#b}

B.
`)
		tIns := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. A {#a}

A.

## 2. B {#b}

B.

## 3. Y {#y}

Y.
`)
		resIns, err := ThreeWayMerge(bIns, oIns, tIns)
		if err != nil {
			t.Fatal(err)
		}
		if resIns.HasConflicts() {
			t.Fatalf("inserciones en huecos distintos deben converger: %+v", resIns.Conflicts)
		}
		gotOrder := make([]string, len(resIns.Document.Clauses))
		for i, c := range resIns.Document.Clauses {
			gotOrder[i] = c.ID
		}
		if !reflect.DeepEqual(gotOrder, []string{"x", "a", "b", "y"}) {
			t.Fatalf("orden tras inserciones = %v, esperaba [x a b y]", gotOrder)
		}
	})
}

func TestRF5_ThreeWayMergeConflicts(t *testing.T) {
	t.Run("RF-5: ThreeWayMerge detecta conflictos de contenido/terminos/preambulo/orden, delete-parent vs edit-child, ciclos y profundidad mayor a 6", func(t *testing.T) {
		hasConflict := func(t *testing.T, res MergeResult, kind ConflictKind, target string) {
			t.Helper()
			if !res.HasConflicts() || res.Document != nil {
				t.Fatalf("esperaba conflicto (%s, %s), pero Document!=nil o sin conflictos", kind, target)
			}
			assertDomainErrCode(t, res.ConflictError(), ErrCodeMergeConflict)
			for _, c := range res.Conflicts {
				if c.Kind == kind && c.Target == target {
					return
				}
			}
			t.Fatalf("no se encontró conflicto (%s, %s) en: %+v", kind, target, res.Conflicts)
		}

		// 1. Metadata, term, preamble y clause_content divergentes.
		b := mustParseDoc(t, `---
doc_key: doc
title: Base
doc_type: sla
terms:
  uptime:
    value: "99.9"
    unit: percent
---
Pre base.

## 1. Uno {#uno}

Texto base.
`)
		o := mustParseDoc(t, `---
doc_key: doc
title: Ours
doc_type: sla
terms:
  uptime:
    value: "99.5"
    unit: percent
---
Pre ours.

## 1. Uno {#uno}

Texto ours.
`)
		th := mustParseDoc(t, `---
doc_key: doc
title: Theirs
doc_type: sla
terms:
  uptime:
    value: "99.8"
    unit: percent
---
Pre theirs.

## 1. Uno {#uno}

Texto theirs.
`)
		res, err := ThreeWayMerge(b, o, th)
		if err != nil {
			t.Fatal(err)
		}
		hasConflict(t, res, ConflictMetadata, "meta:title")
		hasConflict(t, res, ConflictTerm, "term:uptime")
		hasConflict(t, res, ConflictPreamble, "preambulo")
		hasConflict(t, res, ConflictClauseContent, "uno")

		// 2. Delete-parent vs edit/add child.
		bTree := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Padre {#padre}

P.

### 1.1 Hijo {#hijo}

H.
`)
		oDel := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
`)
		tEditChild := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Padre {#padre}

P.

### 1.1 Hijo {#hijo}

H editado.

### 1.2 Nuevo hijo {#nuevo-hijo}

N.
`)
		resDP, err := ThreeWayMerge(bTree, oDel, tEditChild)
		if err != nil {
			t.Fatal(err)
		}
		hasConflict(t, resDP, ConflictDeleteParentEditChild, "hijo")
		hasConflict(t, resDP, ConflictDeleteParentEditChild, "nuevo-hijo")

		// 3. Ciclo de parentesco (P -> Q -> P).
		bCyc := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. P {#p}

P.

## 2. Q {#q}

Q.
`)
		oCyc := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. P {#p}

P.

### 1.1 Q {#q}

Q.
`)
		tCyc := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Q {#q}

Q.

### 1.1 P {#p}

P.
`)
		resCyc, err := ThreeWayMerge(bCyc, oCyc, tCyc)
		if err != nil {
			t.Fatal(err)
		}
		hasConflict(t, resCyc, ConflictParentCycle, "p")

		// 4. Conflicto de orden en nivel anidado e inserción en el mismo hueco.
		bOrd := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Padre {#padre}

P.

### 1.1 A {#a}

A.

### 1.2 B {#b}

B.
`)
		oOrd := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Padre {#padre}

P.

### 1.1 X {#x}

X.

### 1.2 A {#a}

A.

### 1.3 B {#b}

B.
`)
		tOrd := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Padre {#padre}

P.

### 1.1 Y {#y}

Y.

### 1.2 A {#a}

A.

### 1.3 B {#b}

B.
`)
		resOrd, err := ThreeWayMerge(bOrd, oOrd, tOrd)
		if err != nil {
			t.Fatal(err)
		}
		hasConflict(t, resOrd, ConflictOrder, "order:padre")

		// 5. Parent move y level divergentes.
		bML := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. P1 {#p1}

P1.

## 2. P2 {#p2}

P2.

## 3. C {#c}

C.
`)
		oML := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. P1 {#p1}

P1.

### 1.1 C {#c}

C.

## 2. P2 {#p2}

P2.
`)
		tML := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. P1 {#p1}

P1.

## 2. P2 {#p2}

P2.

### 2.1 C {#c}

C.
`)
		resML, err := ThreeWayMerge(bML, oML, tML)
		if err != nil {
			t.Fatal(err)
		}
		hasConflict(t, resML, ConflictParentMove, "c")

		// 6. Profundidad > 6 al mover subárbol bajo padre más profundo.
		bDeep := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Destino {#destino}

D.

## 2. R1 {#r1}

R1.

### 2.1 R2 {#r2}

R2.

#### 2.1.1 R3 {#r3}

R3.

##### 2.1.1.1 R4 {#r4}

R4.
`)
		oDeep := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Destino {#destino}

D.

### 1.1 R1 {#r1}

R1.

#### 1.1.1 R2 {#r2}

R2.

##### 1.1.1.1 R3 {#r3}

R3.

###### 1.1.1.1.1 R4 {#r4}

R4.
`)
		tDeep := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Destino {#destino}

D.

## 2. R1 {#r1}

R1.

### 2.1 R2 {#r2}

R2.

#### 2.1.1 R3 {#r3}

R3.

##### 2.1.1.1 R4 {#r4}

R4.

###### 2.1.1.1.1 R5 {#r5}

R5.
`)
		_, err = ThreeWayMerge(bDeep, oDeep, tDeep)
		assertDomainErrCode(t, err, ErrCodeMaxHeadingDepthExceeded)

		// 7. Conflicto en meta:doc_type y edit vs. delete en terms y contenido de cláusula.
		bDelEdit := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
terms:
  uptime:
    value: "99.9"
    unit: percent
---
## 1. Uno {#uno}

Texto base.
`)
		oDelEdit := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: msa
terms:
  uptime:
    value: "99.5"
    unit: percent
---
## 1. Uno {#uno}

Texto ours.
`)
		tDelEdit := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: dpa
---
`)
		resDelEdit, err := ThreeWayMerge(bDelEdit, oDelEdit, tDelEdit)
		if err != nil {
			t.Fatal(err)
		}
		hasConflict(t, resDelEdit, ConflictMetadata, "meta:doc_type")
		hasConflict(t, resDelEdit, ConflictTerm, "term:uptime")
		hasConflict(t, resDelEdit, ConflictClauseContent, "uno")

		// 8. Cambio divergente de Level bajo el mismo padre.
		bSameParentLvl := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
# 1. Padre {#padre}

P.

## 1.1 Hija {#hija}

H.
`)
		oSameParentLvl := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
# 1. Padre {#padre}

P.

### 1.1 Hija {#hija}

H.
`)
		tSameParentLvl := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
# 1. Padre {#padre}

P.

#### 1.1 Hija {#hija}

H.
`)
		resSameParentLvl, err := ThreeWayMerge(bSameParentLvl, oSameParentLvl, tSameParentLvl)
		if err != nil {
			t.Fatal(err)
		}
		hasConflict(t, resSameParentLvl, ConflictLevel, "hija")

		// 9. delete-parent vs. edición de nieto transitivo y move-child (hacia afuera y hacia adentro).
		bTrans := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Destino {#destino}

D.

## 2. Padre {#padre}

P.

### 2.1 Hijo {#hijo}

H.

#### 2.1.1 Nieto {#nieto}

N original.

### 2.2 Movida {#movida}

M.
`)
		oTransDel := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Destino {#destino}

D.
`)
		tTransEditMove := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Destino {#destino}

D.

### 1.1 Movida {#movida}

M.

## 2. Padre {#padre}

P.

### 2.1 Hijo {#hijo}

H.

#### 2.1.1 Nieto {#nieto}

N editado.
`)
		resTrans, err := ThreeWayMerge(bTrans, oTransDel, tTransEditMove)
		if err != nil {
			t.Fatal(err)
		}
		hasConflict(t, resTrans, ConflictDeleteParentEditChild, "nieto")
		hasConflict(t, resTrans, ConflictDeleteParentEditChild, "movida")

		bMoveInto := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Padre {#padre}

P.

## 2. Suelta {#suelta}

S.
`)
		oMoveIntoDel := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 2. Suelta {#suelta}

S.
`)
		tMoveInto := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. Padre {#padre}

P.

### 1.1 Suelta {#suelta}

S.
`)
		resMoveInto, err := ThreeWayMerge(bMoveInto, oMoveIntoDel, tMoveInto)
		if err != nil {
			t.Fatal(err)
		}
		hasConflict(t, resMoveInto, ConflictDeleteParentEditChild, "suelta")

		// 10. Reordenamiento incompatible de hermanas sobrevivientes.
		bReord := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. A {#a}

A.

## 2. B {#b}

B.

## 3. C {#c}

C.
`)
		oReord := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. B {#b}

B.

## 2. A {#a}

A.

## 3. C {#c}

C.
`)
		tReord := mustParseDoc(t, `---
doc_key: doc
title: Doc
doc_type: sla
---
## 1. A {#a}

A.

## 2. C {#c}

C.

## 3. B {#b}

B.
`)
		resReord, err := ThreeWayMerge(bReord, oReord, tReord)
		if err != nil {
			t.Fatal(err)
		}
		hasConflict(t, resReord, ConflictOrder, "order:root")
	})
}

func TestRF6_RenderDocument(t *testing.T) {
	t.Run("RF-6: RenderDocument serializa Markdown canonico sin renumeracion silenciosa, cumple round-trip de HashDocV1 y valida profundidad maxima", func(t *testing.T) {
		src := `---
doc_key: sla-render
title: "SLA\n---\nInyección neutralizada"
doc_type: sla
terms:
  z_term:
    value: "99.90"
    unit: percent
  a_term:
    value: 1
    unit: years
---
Preámbulo con [referencia](#nivel-4).

## 7. Limitación {#limitacion}

Cuerpo principal.

#### 7.9 Salto a H4 {#nivel-4}

Detalle del salto.
`
		doc := mustParseDoc(t, src)
		rendered, err := RenderDocument(doc)
		if err != nil {
			t.Fatalf("RenderDocument falló: %v", err)
		}
		if bytes.HasPrefix(rendered, []byte{0xEF, 0xBB, 0xBF}) {
			t.Fatalf("RenderDocument no debe emitir BOM UTF-8")
		}
		if bytes.Contains(rendered, []byte("\r")) {
			t.Fatalf("RenderDocument no debe emitir CR")
		}
		outStr := string(rendered)
		if !strings.Contains(outStr, "## 7. Limitación {#limitacion}") || !strings.Contains(outStr, "#### 7.9 Salto a H4 {#nivel-4}") {
			t.Fatalf("RenderDocument debe preservar ordinales sin renumeración silenciosa:\n%s", outStr)
		}
		if strings.Index(outStr, "a_term:") > strings.Index(outStr, "z_term:") {
			t.Fatalf("RenderDocument debe ordenar las claves de terms:\n%s", outStr)
		}

		// Round-trip de HashDocV1 e idempotencia byte a byte.
		reparsed, err := clause.ParseDocument(rendered)
		if err != nil {
			t.Fatalf("reparse tras RenderDocument falló: %v\n%s", err, outStr)
		}
		h1, err := HashDocV1(doc)
		if err != nil {
			t.Fatal(err)
		}
		h2, err := HashDocV1(reparsed)
		if err != nil {
			t.Fatal(err)
		}
		if h1.DocTreeHash != h2.DocTreeHash {
			t.Fatalf("HashDocV1 difiere tras round-trip: %s vs %s", h1.DocTreeHash, h2.DocTreeHash)
		}
		rendered2, err := RenderDocument(reparsed)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(rendered, rendered2) {
			t.Fatalf("RenderDocument no es idempotente:\n--- 1 ---\n%s\n--- 2 ---\n%s", rendered, rendered2)
		}

		// Profundidad > 6 -> MAX_HEADING_DEPTH_EXCEEDED.
		tooDeep := &clause.Document{
			Meta: clause.Frontmatter{DocKey: "d", Title: "T", DocType: "sla"},
			Clauses: []clause.Clause{
				{ID: "c1", Level: 7, ParentID: "", RawHeading: "Demasiado profundo", NormalizedHeading: "Demasiado profundo"},
			},
		}
		_, err = RenderDocument(tooDeep)
		assertDomainErrCode(t, err, ErrCodeMaxHeadingDepthExceeded)

		// Violación de invariante jerárquica (ParentID != "" con Level <= parent.Level).
		badHier := &clause.Document{
			Meta: clause.Frontmatter{DocKey: "d", Title: "T", DocType: "sla"},
			Clauses: []clause.Clause{
				{ID: "p", Level: 3, ParentID: "", RawHeading: "Padre", NormalizedHeading: "Padre"},
				{ID: "h", Level: 3, ParentID: "p", RawHeading: "Hijo inválido", NormalizedHeading: "Hijo inválido"},
			},
		}
		_, err = RenderDocument(badHier)
		assertDomainErrCode(t, err, ErrCodeInvalidDocKey)

		// Level < 1 rechazado.
		badZero := &clause.Document{
			Meta: clause.Frontmatter{DocKey: "d", Title: "T", DocType: "sla"},
			Clauses: []clause.Clause{
				{ID: "p", Level: 0, ParentID: "", RawHeading: "Cero", NormalizedHeading: "Cero"},
			},
		}
		_, err = RenderDocument(badZero)
		assertDomainErrCode(t, err, ErrCodeInvalidDocKey)
	})
}
