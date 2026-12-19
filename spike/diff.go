// AVISO: Prototipo desechable de Fase 0 (NO copiar a internal/domain/ sin revisar ADR-0002 y SPEC-04).
// Partes superadas por diseño vigente:
//   - lcsStrings es DP O(m*n); producción usa LIS con patience sorting en O(n log n) tiempo / O(n) memoria.
//   - ThreeWayMerge aquí solo fusiona orden en raíz (""); producción fusiona orden en todos los niveles,
//     detecta delete-parent vs edit/add-child, incluye PreambleChanged/RulesChanged y serializa vía RenderDocument.
package spike

import (
	"fmt"
	"sort"
)

// ClauseChange holds orthogonal change flags for a single clause.
type ClauseChange struct {
	ID       string
	Added    bool
	Removed  bool
	Modified bool // clause_hash changed (heading without ordinal or body changed)
	Moved    bool // parent changed or outside sibling LCS
	OldPos   int
	NewPos   int
	OldParent string
	NewParent string
}

// TermChange records a change to a normalized frontmatter term.
type TermChange struct {
	Key string
	Old string
	New string
}

// DocDiff summarizes all structural differences between two versions of a document.
type DocDiff struct {
	MetadataChanged bool
	TermChanges     []TermChange
	Clauses         map[string]ClauseChange
}

// DiffDocuments computes a structural diff with orthogonal Moved (via LCS) and Modified flags.
func DiffDocuments(base, target *Document) DocDiff {
	diff := DocDiff{
		MetadataChanged: base.Meta.Title != target.Meta.Title || base.Meta.DocType != target.Meta.DocType,
		Clauses:         make(map[string]ClauseChange),
	}

	// Compare normalized terms.
	allTermKeys := make(map[string]struct{})
	for k := range base.Meta.Terms {
		allTermKeys[k] = struct{}{}
	}
	for k := range target.Meta.Terms {
		allTermKeys[k] = struct{}{}
	}
	sortedKeys := make([]string, 0, len(allTermKeys))
	for k := range allTermKeys {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)
	for _, k := range sortedKeys {
		oldStr, newStr := "", ""
		if tv, ok := base.Meta.Terms[k]; ok {
			if nt, err := NormalizeTerm(tv); err == nil {
				oldStr = nt.Canonical
			}
		}
		if tv, ok := target.Meta.Terms[k]; ok {
			if nt, err := NormalizeTerm(tv); err == nil {
				newStr = nt.Canonical
			}
		}
		if oldStr != newStr {
			diff.TermChanges = append(diff.TermChanges, TermChange{Key: k, Old: oldStr, New: newStr})
		}
	}

	// Group sibling sequences by parent for common clauses.
	baseSiblings := make(map[string][]string)
	targetSiblings := make(map[string][]string)
	for _, c := range base.Clauses {
		if _, exists := target.ByID[c.ID]; exists {
			baseSiblings[c.ParentID] = append(baseSiblings[c.ParentID], c.ID)
		}
	}
	for _, c := range target.Clauses {
		if _, exists := base.ByID[c.ID]; exists {
			targetSiblings[c.ParentID] = append(targetSiblings[c.ParentID], c.ID)
		}
	}

	// Compute LCS per parent across surviving siblings whose parent did not change.
	// Clauses NOT in the LCS are marked Moved (avoids false Moved after an insert at index 0).
	inLCS := make(map[string]bool)
	for parent, bSeq := range baseSiblings {
		tSeq, ok := targetSiblings[parent]
		if !ok {
			continue
		}
		// Filter both to IDs that kept the same parent.
		bSame := make([]string, 0, len(bSeq))
		for _, id := range bSeq {
			if target.Clauses[target.ByID[id]].ParentID == parent {
				bSame = append(bSame, id)
			}
		}
		tSame := make([]string, 0, len(tSeq))
		for _, id := range tSeq {
			if base.Clauses[base.ByID[id]].ParentID == parent {
				tSame = append(tSame, id)
			}
		}
		for _, id := range lcsStrings(bSame, tSame) {
			inLCS[id] = true
		}
	}

	for _, c := range base.Clauses {
		ti, ok := target.ByID[c.ID]
		if !ok {
			diff.Clauses[c.ID] = ClauseChange{ID: c.ID, Removed: true, OldPos: c.Position, OldParent: c.ParentID}
			continue
		}
		tc := target.Clauses[ti]
		modified := c.ClauseHash != tc.ClauseHash
		moved := c.ParentID != tc.ParentID || !inLCS[c.ID]
		if modified || moved {
			diff.Clauses[c.ID] = ClauseChange{
				ID:        c.ID,
				Modified:  modified,
				Moved:     moved,
				OldPos:    c.Position,
				NewPos:    tc.Position,
				OldParent: c.ParentID,
				NewParent: tc.ParentID,
			}
		}
	}
	for _, tc := range target.Clauses {
		if _, ok := base.ByID[tc.ID]; !ok {
			diff.Clauses[tc.ID] = ClauseChange{ID: tc.ID, Added: true, NewPos: tc.Position, NewParent: tc.ParentID}
		}
	}
	return diff
}

func lcsStrings(a, b []string) []string {
	m, n := len(a), len(b)
	if m == 0 || n == 0 {
		return nil
	}
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = 1 + dp[i+1][j+1]
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < m && j < n {
		if a[i] == b[j] {
			out = append(out, a[i])
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			i++
		} else {
			j++
		}
	}
	return out
}

// MergeConflict describes a concurrent edit conflict on a clause or term.
type MergeConflict struct {
	Target string // clause ID or "term:<key>"
	Base   string
	Ours   string
	Theirs string
}

// MergeResult holds the merged document representation or conflicts.
type MergeResult struct {
	Clauses   map[string]Clause
	Order     map[string][]string // parentID -> merged sibling ID order
	Terms     map[string]TermValue
	Conflicts []MergeConflict
}

// ThreeWayMerge merges ours and theirs against base at clause and term granularity.
func ThreeWayMerge(base, ours, theirs *Document) MergeResult {
	res := MergeResult{
		Clauses: make(map[string]Clause),
		Order:   make(map[string][]string),
		Terms:   make(map[string]TermValue),
	}

	// Merge terms.
	termKeys := make(map[string]struct{})
	for k := range base.Meta.Terms {
		termKeys[k] = struct{}{}
	}
	for k := range ours.Meta.Terms {
		termKeys[k] = struct{}{}
	}
	for k := range theirs.Meta.Terms {
		termKeys[k] = struct{}{}
	}
	for k := range termKeys {
		bt, bok := base.Meta.Terms[k]
		ot, ook := ours.Meta.Terms[k]
		tt, tok := theirs.Meta.Terms[k]
		bNorm, _ := NormalizeTerm(bt)
		oNorm, _ := NormalizeTerm(ot)
		tNorm, _ := NormalizeTerm(tt)
		oChanged := bok != ook || bNorm.Canonical != oNorm.Canonical
		tChanged := bok != tok || bNorm.Canonical != tNorm.Canonical
		switch {
		case oChanged && tChanged && (ook != tok || oNorm.Canonical != tNorm.Canonical):
			res.Conflicts = append(res.Conflicts, MergeConflict{Target: "term:" + k, Base: bNorm.Canonical, Ours: oNorm.Canonical, Theirs: tNorm.Canonical})
		case oChanged:
			if ook {
				res.Terms[k] = ot
			}
		case tChanged:
			if tok {
				res.Terms[k] = tt
			}
		default:
			if bok {
				res.Terms[k] = bt
			}
		}
	}

	// Collect all clause IDs.
	clauseIDs := make(map[string]struct{})
	for id := range base.ByID {
		clauseIDs[id] = struct{}{}
	}
	for id := range ours.ByID {
		clauseIDs[id] = struct{}{}
	}
	for id := range theirs.ByID {
		clauseIDs[id] = struct{}{}
	}

	for id := range clauseIDs {
		bi, bok := base.ByID[id]
		oi, ook := ours.ByID[id]
		ti, tok := theirs.ByID[id]

		var bc, oc, tc Clause
		if bok {
			bc = base.Clauses[bi]
		}
		if ook {
			oc = ours.Clauses[oi]
		}
		if tok {
			tc = theirs.Clauses[ti]
		}

		oHashChanged := bok != ook || bc.ClauseHash != oc.ClauseHash
		tHashChanged := bok != tok || bc.ClauseHash != tc.ClauseHash

		if oHashChanged && tHashChanged && (ook != tok || oc.ClauseHash != tc.ClauseHash) {
			res.Conflicts = append(res.Conflicts, MergeConflict{
				Target: id,
				Base:   bc.NormalizedBody,
				Ours:   oc.NormalizedBody,
				Theirs: tc.NormalizedBody,
			})
			continue
		}

		// Take surviving content from whichever branch modified it.
		var chosen Clause
		switch {
		case oHashChanged && !ook:
			continue // deleted by ours
		case tHashChanged && !tok:
			continue // deleted by theirs
		case oHashChanged:
			chosen = oc
		case tHashChanged:
			chosen = tc
		default:
			chosen = bc
		}

		// Take parent move from whichever branch changed parent (orthogonal to content!).
		oParentChanged := bok && ook && bc.ParentID != oc.ParentID
		tParentChanged := bok && tok && bc.ParentID != tc.ParentID
		if oParentChanged && tParentChanged && oc.ParentID != tc.ParentID {
			res.Conflicts = append(res.Conflicts, MergeConflict{Target: id + ":parent", Base: bc.ParentID, Ours: oc.ParentID, Theirs: tc.ParentID})
			continue
		} else if oParentChanged {
			chosen.ParentID = oc.ParentID
		} else if tParentChanged {
			chosen.ParentID = tc.ParentID
		}

		res.Clauses[id] = chosen
	}

	// Choose sibling order from whichever branch reordered siblings relative to base.
	bTop := siblingIDs(base, "")
	oTop := siblingIDs(ours, "")
	tTop := siblingIDs(theirs, "")
	switch {
	case !equalSlice(bTop, oTop) && !equalSlice(bTop, tTop) && !equalSlice(oTop, tTop):
		res.Conflicts = append(res.Conflicts, MergeConflict{Target: "order:root"})
	case !equalSlice(bTop, oTop):
		res.Order[""] = oTop
	default:
		res.Order[""] = tTop
	}

	return res
}

func siblingIDs(doc *Document, parent string) []string {
	var ids []string
	for _, c := range doc.Clauses {
		if c.ParentID == parent {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

func equalSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TermRule represents a deterministic cross-document term rule.
type TermRule struct {
	LeftDoc   string
	LeftTerm  string
	Op        string // "=", ">=", "<="
	RightDoc  string
	RightTerm string
}

// EvaluateTermRule checks a cross-document rule on normalized terms.
// Returns (true, "") on pass or (false, reason) on violation.
func EvaluateTermRule(docs map[string]*Document, rule TermRule) (bool, string) {
	ld, ok := docs[rule.LeftDoc]
	if !ok {
		return false, fmt.Sprintf("missing doc %q", rule.LeftDoc)
	}
	rd, ok := docs[rule.RightDoc]
	if !ok {
		return false, fmt.Sprintf("missing doc %q", rule.RightDoc)
	}
	ltv, ok := ld.Meta.Terms[rule.LeftTerm]
	if !ok {
		return false, fmt.Sprintf("missing term %s.%s", rule.LeftDoc, rule.LeftTerm)
	}
	rtv, ok := rd.Meta.Terms[rule.RightTerm]
	if !ok {
		return false, fmt.Sprintf("missing term %s.%s", rule.RightDoc, rule.RightTerm)
	}
	ln, err := NormalizeTerm(ltv)
	if err != nil {
		return false, err.Error()
	}
	rn, err := NormalizeTerm(rtv)
	if err != nil {
		return false, err.Error()
	}
	if ln.BaseUnit != rn.BaseUnit {
		return false, fmt.Sprintf("incompatible units: %s vs %s", ln.BaseUnit, rn.BaseUnit)
	}
	cmp := ln.Value.Cmp(rn.Value)
	var pass bool
	switch rule.Op {
	case "=":
		pass = cmp == 0
	case ">=":
		pass = cmp >= 0
	case "<=":
		pass = cmp <= 0
	default:
		return false, fmt.Sprintf("unsupported op %q", rule.Op)
	}
	if !pass {
		return false, fmt.Sprintf("violation: %s.%s (%s) %s %s.%s (%s)",
			rule.LeftDoc, rule.LeftTerm, ln.Canonical,
			rule.Op,
			rule.RightDoc, rule.RightTerm, rn.Canonical)
	}
	return true, ""
}
