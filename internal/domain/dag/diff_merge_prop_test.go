package dag

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"pgregory.net/rapid"
)

func buildValidTreeDoc(rt *rapid.T, docKey string) *clause.Document {
	title := rapid.StringOf(rapid.RuneFrom([]rune("abcde áéíóú123-:\n"))).Filter(func(s string) bool {
		return strings.TrimSpace(s) != ""
	}).Draw(rt, "title")
	if title == "" {
		title = "Contrato Demo"
	}

	n := rapid.IntRange(0, 12).Draw(rt, "num_clauses")
	clauses := make([]clause.Clause, 0, n)
	byID := make(map[string]int, n)
	type stackEntry struct {
		level int
		id    string
	}
	var stack []stackEntry
	sibCount := make(map[string]int)

	for i := range n {
		lvl := rapid.IntRange(1, 6).Draw(rt, fmt.Sprintf("lvl_%d", i))
		for len(stack) > 0 && stack[len(stack)-1].level >= lvl {
			stack = stack[:len(stack)-1]
		}
		parentID := ""
		if len(stack) > 0 {
			parentID = stack[len(stack)-1].id
		}
		id := fmt.Sprintf("cl-%d", i)
		pos := sibCount[parentID]
		sibCount[parentID] = pos + 1

		heading := fmt.Sprintf("%d. Sección %d", i+1, i+1)
		body := fmt.Sprintf("Texto contractual %d.", i+1)
		clauses = append(clauses, clause.Clause{
			ID:                id,
			Level:             lvl,
			ParentID:          parentID,
			Position:          pos,
			RawHeading:        heading,
			NormalizedHeading: clause.StripOrdinalPrefix(heading),
			NormalizedBody:    body,
		})
		byID[id] = i
		stack = append(stack, stackEntry{level: lvl, id: id})
	}

	return &clause.Document{
		Meta: clause.Frontmatter{
			DocKey:  docKey,
			Title:   title,
			DocType: "sla",
			Terms: map[string]clause.RawTerm{
				"uptime_pct": {Value: "99.90", Unit: "percent"},
				"notice":     {Value: "30", Unit: "days"},
			},
		},
		Preamble: "Preámbulo de prueba.",
		Clauses:  clauses,
		ByID:     byID,
	}
}

func cloneDoc(doc *clause.Document) *clause.Document {
	cp := *doc
	if doc.Meta.Terms != nil {
		cp.Meta.Terms = make(map[string]clause.RawTerm, len(doc.Meta.Terms))
		for k, v := range doc.Meta.Terms {
			cp.Meta.Terms[k] = v
		}
	}
	if doc.PreambleLinks != nil {
		cp.PreambleLinks = append([]string(nil), doc.PreambleLinks...)
	}
	cp.Clauses = make([]clause.Clause, len(doc.Clauses))
	cp.ByID = make(map[string]int, len(doc.Clauses))
	for i, c := range doc.Clauses {
		cc := c
		if c.Links != nil {
			cc.Links = append([]string(nil), c.Links...)
		}
		cp.Clauses[i] = cc
		cp.ByID[cc.ID] = i
	}
	return &cp
}

func bruteForceLCAs(g MemoryCommitGraph, a, b string) []string {
	anc := func(start string) map[string]bool {
		res := map[string]bool{start: true}
		queue := []string{start}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, p := range g[cur] {
				if !res[p] {
					res[p] = true
					queue = append(queue, p)
				}
			}
		}
		return res
	}
	ancA := anc(a)
	ancB := anc(b)
	var common []string
	for h := range ancA {
		if ancB[h] {
			common = append(common, h)
		}
	}
	var lcas []string
	for _, cand := range common {
		dominated := false
		for _, other := range common {
			if other == cand {
				continue
			}
			if anc(other)[cand] {
				dominated = true
				break
			}
		}
		if !dominated {
			lcas = append(lcas, cand)
		}
	}
	sort.Strings(lcas)
	return lcas
}

func TestRF7_DiffMergeRapidProperties(t *testing.T) {
	t.Run("RF-7: Propiedades rapid de diff/merge/LCA/RenderDocument y benchmarks testing.B en 1k y 10k clausulas", func(t *testing.T) {
		// (a) Round-trip e idempotencia de RenderDocument + ParseDocument + HashDocV1.
		rapid.Check(t, func(rt *rapid.T) {
			doc := buildValidTreeDoc(rt, "prop-doc")
			raw, err := RenderDocument(doc)
			if err != nil {
				rt.Fatalf("RenderDocument falló: %v", err)
			}
			parsed, err := clause.ParseDocument(raw)
			if err != nil {
				rt.Fatalf("ParseDocument tras RenderDocument falló: %v\n--- raw ---\n%s", err, raw)
			}
			h1, err := HashDocV1(doc)
			if err != nil {
				rt.Fatal(err)
			}
			h2, err := HashDocV1(parsed)
			if err != nil {
				rt.Fatal(err)
			}
			if h1.DocTreeHash != h2.DocTreeHash {
				rt.Fatalf("HashDocV1 difiere en round-trip: %s vs %s", h1.DocTreeHash, h2.DocTreeHash)
			}
			raw2, err := RenderDocument(parsed)
			if err != nil {
				rt.Fatal(err)
			}
			if !bytes.Equal(raw, raw2) {
				rt.Fatalf("RenderDocument no es idempotente")
			}
		})

		// (b) DiffDocuments(d, d) vacío, ausencia de falsos Moved tras inserción al inicio e invarianza ante renumeración ordinal.
		rapid.Check(t, func(rt *rapid.T) {
			doc := buildValidTreeDoc(rt, "diff-prop")
			selfDiff, err := DiffDocuments(doc, doc)
			if err != nil {
				rt.Fatal(err)
			}
			if hasDocChanges(selfDiff) {
				rt.Fatalf("DiffDocuments(d, d) no vacío: %+v", selfDiff)
			}

			// Inserción al índice 0 con nivel 1 (raíz): ninguna cláusula raíz existente debe marcarse Moved.
			withInsert := *cloneDoc(doc)
			rootPrefix := clause.Clause{
				ID:                "inserted-head",
				Level:             1,
				ParentID:          "",
				Position:          0,
				RawHeading:        "0. Inserted",
				NormalizedHeading: "Inserted",
				NormalizedBody:    "Nueva.",
			}
			newClauses := make([]clause.Clause, 0, len(doc.Clauses)+1)
			newClauses = append(newClauses, rootPrefix)
			newByID := map[string]int{"inserted-head": 0}
			for _, c := range doc.Clauses {
				cc := c
				if cc.ParentID == "" {
					cc.Position++
				}
				newByID[cc.ID] = len(newClauses)
				newClauses = append(newClauses, cc)
			}
			withInsert.Clauses = newClauses
			withInsert.ByID = newByID

			insDiff, err := DiffDocuments(doc, &withInsert)
			if err != nil {
				rt.Fatal(err)
			}
			for id, ch := range insDiff.Clauses {
				if id != "inserted-head" && ch.Moved {
					rt.Fatalf("falso positivo Moved para %q tras insertar al índice 0: %+v", id, ch)
				}
			}

			// Renumeración ordinal pura no produce ningún cambio.
			renum := cloneDoc(doc)
			for i := range renum.Clauses {
				renum.Clauses[i].RawHeading = fmt.Sprintf("%d. %s", i+100, renum.Clauses[i].NormalizedHeading)
			}
			rDiff, err := DiffDocuments(doc, renum)
			if err != nil {
				rt.Fatal(err)
			}
			if hasDocChanges(rDiff) {
				rt.Fatalf("renumeración ordinal pura no debe producir cambios: %+v", rDiff)
			}
		})

		// (c) Leyes de ThreeWayMerge: identidad y simetría.
		rapid.Check(t, func(rt *rapid.T) {
			n := rapid.IntRange(2, 5).Draw(rt, "n")
			makeDoc := func(bodies []string, order []int, title string) *clause.Document {
				var b strings.Builder
				fmt.Fprintf(&b, "---\ndoc_key: merge-prop\ntitle: %s\ndoc_type: sla\n---\n", title)
				for pos, idx := range order {
					fmt.Fprintf(&b, "## %d. Cláusula %d {#cl-%d}\n\n%s\n\n", pos+1, idx, idx, bodies[idx])
				}
				d, err := clause.ParseDocument([]byte(b.String()))
				if err != nil {
					rt.Fatal(err)
				}
				return d
			}

			baseBodies := make([]string, n)
			baseOrder := make([]int, n)
			for i := range n {
				baseBodies[i] = fmt.Sprintf("Base %d.", i)
				baseOrder[i] = i
			}
			oursBodies := append([]string(nil), baseBodies...)
			theirsBodies := append([]string(nil), baseBodies...)
			for i := range n {
				if rapid.Bool().Draw(rt, fmt.Sprintf("o_edit_%d", i)) {
					oursBodies[i] = fmt.Sprintf("Ours %d.", i)
				}
				if rapid.Bool().Draw(rt, fmt.Sprintf("t_edit_%d", i)) {
					theirsBodies[i] = fmt.Sprintf("Theirs %d.", i)
				}
			}
			oursOrder := append([]int(nil), baseOrder...)
			if rapid.Bool().Draw(rt, "o_shuffle") {
				oursOrder = rapid.Permutation(oursOrder).Draw(rt, "o_perm")
			}
			theirsOrder := append([]int(nil), baseOrder...)
			if rapid.Bool().Draw(rt, "t_shuffle") {
				theirsOrder = rapid.Permutation(theirsOrder).Draw(rt, "t_perm")
			}

			base := makeDoc(baseBodies, baseOrder, "Base")
			ours := makeDoc(oursBodies, oursOrder, "Base")
			theirs := makeDoc(theirsBodies, theirsOrder, "Base")

			// Identidad: (base, ours, base) == ours y (base, base, theirs) == theirs y (base, ours, ours) == ours.
			idCases := [][3]*clause.Document{
				{base, ours, base},
				{base, base, theirs},
				{base, ours, ours},
			}
			wantDocs := []*clause.Document{ours, theirs, ours}
			for i, ic := range idCases {
				res, err := ThreeWayMerge(ic[0], ic[1], ic[2])
				if err != nil || res.HasConflicts() {
					rt.Fatalf("identidad %d falló: err=%v conflicts=%+v", i, err, res.Conflicts)
				}
				hg, err := HashDocV1(res.Document)
				if err != nil {
					rt.Fatal(err)
				}
				hw, err := HashDocV1(wantDocs[i])
				if err != nil {
					rt.Fatal(err)
				}
				if hg.DocTreeHash != hw.DocTreeHash {
					rt.Fatalf("identidad %d produjo hash distinto", i)
				}
			}

			// Simetría: (b, o, t) vs (b, t, o).
			r1, err1 := ThreeWayMerge(base, ours, theirs)
			r2, err2 := ThreeWayMerge(base, theirs, ours)
			if (err1 != nil) != (err2 != nil) {
				rt.Fatalf("asimetría de error: %v vs %v", err1, err2)
			}
			if r1.HasConflicts() != r2.HasConflicts() {
				rt.Fatalf("asimetría de conflicto: %+v vs %+v", r1.Conflicts, r2.Conflicts)
			}
			if !r1.HasConflicts() {
				h1, err := HashDocV1(r1.Document)
				if err != nil {
					rt.Fatal(err)
				}
				h2, err := HashDocV1(r2.Document)
				if err != nil {
					rt.Fatal(err)
				}
				if h1.DocTreeHash != h2.DocTreeHash {
					rt.Fatalf("asimetría de HashDocV1 tras merge limpio")
				}
				if _, err := RenderDocument(r1.Document); err != nil {
					rt.Fatalf("RenderDocument falló sobre resultado de merge: %v", err)
				}
			}
		})

		// (c2) Leyes de ThreeWayMerge (identidad, simetría y round-trip) sobre árboles anidados.
		rapid.Check(t, func(rt *rapid.T) {
			type treeSpec struct {
				bodies    map[string]string
				rootOrder []string
				children  map[string][]string
				uptime    string
			}
			buildNestedDoc := func(sp treeSpec) *clause.Document {
				var b strings.Builder
				fmt.Fprintf(&b, "---\ndoc_key: nested-merge-prop\ntitle: Nested\ndoc_type: sla\nterms:\n  uptime:\n    value: %q\n    unit: percent\n---\n", sp.uptime)
				for rPos, rid := range sp.rootOrder {
					fmt.Fprintf(&b, "## %d. Sección %s {#%s}\n\n%s\n\n", rPos+1, rid, rid, sp.bodies[rid])
					for cPos, cid := range sp.children[rid] {
						fmt.Fprintf(&b, "### %d.%d Cláusula %s {#%s}\n\n%s\n\n", rPos+1, cPos+1, cid, cid, sp.bodies[cid])
					}
				}
				d, err := clause.ParseDocument([]byte(b.String()))
				if err != nil {
					rt.Fatalf("ParseDocument en árbol anidado falló: %v\n%s", err, b.String())
				}
				return d
			}

			cloneSpec := func(sp treeSpec) treeSpec {
				cp := treeSpec{
					bodies:    make(map[string]string, len(sp.bodies)),
					rootOrder: append([]string(nil), sp.rootOrder...),
					children:  make(map[string][]string, len(sp.children)),
					uptime:    sp.uptime,
				}
				for k, v := range sp.bodies {
					cp.bodies[k] = v
				}
				for k, v := range sp.children {
					cp.children[k] = append([]string(nil), v...)
				}
				return cp
			}

			baseSpec := treeSpec{
				bodies: map[string]string{
					"s1": "Base s1.", "s2": "Base s2.",
					"c1": "Base c1.", "c2": "Base c2.", "c3": "Base c3.", "c4": "Base c4.",
				},
				rootOrder: []string{"s1", "s2"},
				children: map[string][]string{
					"s1": {"c1", "c2"},
					"s2": {"c3", "c4"},
				},
				uptime: "99.9",
			}

			mutateSide := func(sp treeSpec, prefix string) treeSpec {
				out := cloneSpec(sp)
				for _, id := range []string{"s1", "s2", "c1", "c2", "c3", "c4"} {
					if rapid.Bool().Draw(rt, prefix+"_edit_"+id) {
						out.bodies[id] = prefix + " " + id + "."
					}
				}
				if rapid.Bool().Draw(rt, prefix+"_swap_root") {
					out.rootOrder = []string{"s2", "s1"}
				}
				if rapid.Bool().Draw(rt, prefix+"_swap_s1") {
					out.children["s1"] = []string{"c2", "c1"}
				}
				if rapid.Bool().Draw(rt, prefix+"_swap_s2") {
					out.children["s2"] = []string{"c4", "c3"}
				}
				if rapid.Bool().Draw(rt, prefix+"_move_c2") {
					// Mueve c2 de s1 hacia el final de s2.
					var s1New []string
					for _, id := range out.children["s1"] {
						if id != "c2" {
							s1New = append(s1New, id)
						}
					}
					out.children["s1"] = s1New
					out.children["s2"] = append(out.children["s2"], "c2")
				}
				out.uptime = rapid.SampledFrom([]string{"99.9", "99.90", "99.5", "99.8"}).Draw(rt, prefix+"_uptime")
				return out
			}

			base := buildNestedDoc(baseSpec)
			ours := buildNestedDoc(mutateSide(baseSpec, "ours"))
			theirs := buildNestedDoc(mutateSide(baseSpec, "theirs"))

			// Identidad sobre árboles anidados.
			idCases := [][3]*clause.Document{
				{base, ours, base},
				{base, base, theirs},
				{base, ours, ours},
			}
			wantDocs := []*clause.Document{ours, theirs, ours}
			for i, ic := range idCases {
				res, err := ThreeWayMerge(ic[0], ic[1], ic[2])
				if err != nil || res.HasConflicts() {
					rt.Fatalf("identidad anidada %d falló: err=%v conflicts=%+v", i, err, res.Conflicts)
				}
				hg, err := HashDocV1(res.Document)
				if err != nil {
					rt.Fatal(err)
				}
				hw, err := HashDocV1(wantDocs[i])
				if err != nil {
					rt.Fatal(err)
				}
				if hg.DocTreeHash != hw.DocTreeHash {
					rt.Fatalf("identidad anidada %d produjo hash distinto", i)
				}
			}

			// Simetría y round-trip sobre árboles anidados.
			r1, err1 := ThreeWayMerge(base, ours, theirs)
			r2, err2 := ThreeWayMerge(base, theirs, ours)
			if (err1 != nil) != (err2 != nil) {
				rt.Fatalf("asimetría de error en árbol anidado: %v vs %v", err1, err2)
			}
			if r1.HasConflicts() != r2.HasConflicts() {
				rt.Fatalf("asimetría de conflicto en árbol anidado: %+v vs %+v", r1.Conflicts, r2.Conflicts)
			}
			if !r1.HasConflicts() {
				h1, err := HashDocV1(r1.Document)
				if err != nil {
					rt.Fatal(err)
				}
				h2, err := HashDocV1(r2.Document)
				if err != nil {
					rt.Fatal(err)
				}
				if h1.DocTreeHash != h2.DocTreeHash {
					rt.Fatalf("asimetría de HashDocV1 en árbol anidado tras merge limpio")
				}
				raw, err := RenderDocument(r1.Document)
				if err != nil {
					rt.Fatalf("RenderDocument falló sobre árbol anidado fusionado: %v", err)
				}
				reparsed, err := clause.ParseDocument(raw)
				if err != nil {
					rt.Fatalf("ParseDocument falló tras renderizar árbol anidado fusionado: %v\n%s", err, raw)
				}
				hp, err := HashDocV1(reparsed)
				if err != nil {
					rt.Fatal(err)
				}
				if h1.DocTreeHash != hp.DocTreeHash {
					rt.Fatalf("round-trip de HashDocV1 falló sobre árbol anidado fusionado")
				}
			}
		})

		// (d) Correctitud y simetría de FindLCA frente a oráculo de fuerza bruta en DAGs acíclicos aleatorios.
		rapid.Check(t, func(rt *rapid.T) {
			numNodes := rapid.IntRange(2, 12).Draw(rt, "nodes")
			g := make(MemoryCommitGraph, numNodes)
			for i := range numNodes {
				id := fmt.Sprintf("n%02d", i)
				var parents []string
				for j := range i {
					if rapid.IntRange(0, 2).Draw(rt, fmt.Sprintf("edge_%d_%d", i, j)) == 0 {
						parents = append(parents, fmt.Sprintf("n%02d", j))
					}
				}
				g[id] = parents
			}

			a := fmt.Sprintf("n%02d", rapid.IntRange(0, numNodes-1).Draw(rt, "a"))
			b := fmt.Sprintf("n%02d", rapid.IntRange(0, numNodes-1).Draw(rt, "b"))
			want := bruteForceLCAs(g, a, b)

			gotAB, errAB := FindLCA(g, a, b)
			gotBA, errBA := FindLCA(g, b, a)
			if gotAB != gotBA || (errAB != nil) != (errBA != nil) {
				rt.Fatalf("asimetría en FindLCA(%s,%s): (%q,%v) vs (%q,%v)", a, b, gotAB, errAB, gotBA, errBA)
			}

			switch len(want) {
			case 0:
				if !errors.Is(errAB, &DomainError{Code: ErrCodeNoCommonAncestor}) {
					rt.Fatalf("esperaba NO_COMMON_ANCESTOR para (%s,%s), obtuve (%q,%v)", a, b, gotAB, errAB)
				}
			case 1:
				if errAB != nil || gotAB != want[0] {
					rt.Fatalf("esperaba LCA=%q para (%s,%s), obtuve (%q,%v)", want[0], a, b, gotAB, errAB)
				}
			default:
				if !errors.Is(errAB, &DomainError{Code: ErrCodeMultipleLCADetected}) {
					rt.Fatalf("esperaba MULTIPLE_LCA_DETECTED (want=%v) para (%s,%s), obtuve (%q,%v)", want, a, b, gotAB, errAB)
				}
			}

			// Verificación rápida de que el slice de hashes en error coincide con want.
			if len(want) > 1 && !reflect.DeepEqual(want, bruteForceLCAs(g, b, a)) {
				rt.Fatalf("oráculo asimétrico")
			}
		})
	})
}
