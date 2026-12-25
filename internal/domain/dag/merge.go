package dag

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
)

// ConflictKind clasifica el tipo de conflicto detectado durante un 3-way merge.
type ConflictKind string

const (
	ConflictMetadata              ConflictKind = "metadata"
	ConflictTerm                  ConflictKind = "term"
	ConflictPreamble              ConflictKind = "preamble"
	ConflictClauseContent         ConflictKind = "clause_content"
	ConflictParentMove            ConflictKind = "parent_move"
	ConflictLevel                 ConflictKind = "level"
	ConflictParentCycle           ConflictKind = "parent_cycle"
	ConflictDeleteParentEditChild ConflictKind = "delete_parent_edit_child"
	ConflictOrder                 ConflictKind = "order"
	ConflictDocAddAdd             ConflictKind = "doc_add_add"
	ConflictDocDeleteModify       ConflictKind = "doc_delete_modify"
	ConflictRules                 ConflictKind = "rules_conflict"
)

// MergeConflict describe un choque explícito y determinístico en un 3-way merge.
type MergeConflict struct {
	Kind   ConflictKind
	Target string // "meta:title", "meta:doc_type", "term:<k>", "preambulo", "<clause_id>", "order:<parent|root>"
	Base   string
	Ours   string
	Theirs string
}

// MergeResult contiene el documento fusionado o la lista determinística de conflictos.
type MergeResult struct {
	Document  *clause.Document // nil si len(Conflicts) > 0
	Conflicts []MergeConflict
}

// HasConflicts informa si el resultado del merge contiene conflictos sin resolver.
func (r MergeResult) HasConflicts() bool {
	return len(r.Conflicts) > 0
}

// ConflictError devuelve nil si no hay conflictos, o *DomainError con código MERGE_CONFLICT.
func (r MergeResult) ConflictError() error {
	if !r.HasConflicts() {
		return nil
	}
	return newDomainError(
		ErrCodeMergeConflict,
		fmt.Sprintf("se detectaron %d conflicto(s) de fusión", len(r.Conflicts)),
		nil,
	)
}

func formatCanonicalTerm(t CanonicalTerm) string {
	return t.CanonicalValue + " " + t.CanonicalUnit
}

func hasAncestorInSet(doc *clause.Document, byID map[string]int, id string, targets map[string]bool) (string, bool) {
	visited := make(map[string]bool)
	cur := id
	for {
		idx, ok := byID[cur]
		if !ok {
			return "", false
		}
		parent := doc.Clauses[idx].ParentID
		if parent == "" || visited[parent] {
			return "", false
		}
		visited[parent] = true
		if targets[parent] {
			return parent, true
		}
		cur = parent
	}
}

func detectDeleteParentSide(
	base *clause.Document, baseByID map[string]int, baseHash DocHashResult,
	delByID map[string]int,
	otherSide *clause.Document, otherByID map[string]int, otherHash DocHashResult,
	delIsOurs bool,
	flagged map[string]bool,
	conflicts *[]MergeConflict,
) {
	deleted := make(map[string]bool)
	for id := range baseByID {
		if _, inDel := delByID[id]; !inDel {
			if _, inOther := otherByID[id]; inOther {
				deleted[id] = true
			}
		}
	}
	if len(deleted) == 0 {
		return
	}

	addConflict := func(target, baseVal, delDesc, otherDesc string) {
		if flagged[target] {
			return
		}
		flagged[target] = true
		c := MergeConflict{
			Kind:   ConflictDeleteParentEditChild,
			Target: target,
			Base:   baseVal,
		}
		if delIsOurs {
			c.Ours = delDesc
			c.Theirs = otherDesc
		} else {
			c.Ours = otherDesc
			c.Theirs = delDesc
		}
		*conflicts = append(*conflicts, c)
	}

	for _, oc := range otherSide.Clauses {
		id := oc.ID
		bi, inBase := baseByID[id]
		_, inDel := delByID[id]

		if anc, underDel := hasAncestorInSet(otherSide, otherByID, id, deleted); underDel {
			switch {
			case !inBase:
				addConflict(id, "", "deleted:"+anc, "added:"+anc)
			case oc.ParentID != base.Clauses[bi].ParentID:
				addConflict(id, base.Clauses[bi].ParentID, "deleted:"+anc, "moved:"+oc.ParentID)
			case !inDel:
				bc := base.Clauses[bi]
				if otherHash.ClauseHashes[id] != baseHash.ClauseHashes[id] || oc.Level != bc.Level {
					addConflict(id, bc.ParentID, "deleted:"+anc, "edited:"+anc)
				}
			}
			continue
		}

		if inBase && !inDel {
			bc := base.Clauses[bi]
			if anc, wasUnderDel := hasAncestorInSet(base, baseByID, id, deleted); wasUnderDel && oc.ParentID != bc.ParentID {
				addConflict(id, bc.ParentID, "deleted:"+anc, "moved:"+oc.ParentID)
			}
		}
	}
}

func clauseGap(doc *clause.Document, byID map[string]int, c clause.Clause) int {
	if c.ParentID == "" {
		return c.Level
	}
	if pi, ok := byID[c.ParentID]; ok {
		return c.Level - doc.Clauses[pi].Level
	}
	return c.Level
}

func equalStringSlice(a, b []string) bool {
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

func filterPresent(seq []string, set map[string]bool) []string {
	out := make([]string, 0, len(seq))
	for _, id := range seq {
		if set[id] {
			out = append(out, id)
		}
	}
	return out
}

func partitionByAnchors(seq, anchors []string) [][]string {
	anchorPos := make(map[string]int, len(anchors))
	for i, id := range anchors {
		anchorPos[id] = i
	}
	gaps := make([][]string, len(anchors)+1)
	curGap := 0
	for _, id := range seq {
		if pos, isAnchor := anchorPos[id]; isAnchor {
			curGap = pos + 1
			continue
		}
		gaps[curGap] = append(gaps[curGap], id)
	}
	return gaps
}

func mergeSiblingOrder(bSeq, oSeq, tSeq []string) ([]string, bool) {
	// (a) Ambos lados producen exactamente el mismo orden.
	if equalStringSlice(oSeq, tSeq) {
		return oSeq, true
	}
	// (b)/(c) Solo un lado modificó la secuencia respecto a base.
	oUnchanged := equalStringSlice(oSeq, bSeq)
	tUnchanged := equalStringSlice(tSeq, bSeq)
	if oUnchanged {
		return tSeq, true
	}
	if tUnchanged {
		return oSeq, true
	}

	// (d) Ninguno reordenó las hermanas sobrevivientes de base y las inserciones
	// caen en huecos distintos (o coinciden exactamente) respecto a las anclas de base.
	bSet := make(map[string]bool, len(bSeq))
	for _, id := range bSeq {
		bSet[id] = true
	}
	oAnchors := filterPresent(oSeq, bSet)
	tAnchors := filterPresent(tSeq, bSet)
	if !equalStringSlice(oAnchors, bSeq) || !equalStringSlice(tAnchors, bSeq) {
		return nil, false
	}

	oGaps := partitionByAnchors(oSeq, bSeq)
	tGaps := partitionByAnchors(tSeq, bSeq)

	merged := make([]string, 0, len(oSeq)+len(tSeq))
	for i := 0; i <= len(bSeq); i++ {
		og := oGaps[i]
		tg := tGaps[i]
		switch {
		case len(og) == 0:
			merged = append(merged, tg...)
		case len(tg) == 0:
			merged = append(merged, og...)
		case equalStringSlice(og, tg):
			merged = append(merged, og...)
		default:
			return nil, false
		}
		if i < len(bSeq) {
			merged = append(merged, bSeq[i])
		}
	}
	return merged, true
}

func sortConflicts(conflicts []MergeConflict) {
	sort.Slice(conflicts, func(i, j int) bool {
		a, b := conflicts[i], conflicts[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		if a.Base != b.Base {
			return a.Base < b.Base
		}
		if a.Ours != b.Ours {
			return a.Ours < b.Ours
		}
		return a.Theirs < b.Theirs
	})
}

func detectParentCycles(surviving []string, mergedParent map[string]string) []MergeConflict {
	const (
		stateUnvisited uint8 = 0
		stateVisiting  uint8 = 1
		stateVisited   uint8 = 2
	)
	state := make(map[string]uint8, len(surviving))
	seenCycleKey := make(map[string]bool)
	var conflicts []MergeConflict

	for _, start := range surviving {
		if state[start] != stateUnvisited {
			continue
		}
		path := make([]string, 0, 8)
		pathIdx := make(map[string]int)
		cur := start
		for cur != "" {
			if state[cur] == stateVisited {
				break
			}
			if state[cur] == stateVisiting {
				idx := pathIdx[cur]
				minID := path[idx]
				for _, node := range path[idx+1:] {
					if node < minID {
						minID = node
					}
				}
				if !seenCycleKey[minID] {
					seenCycleKey[minID] = true
					conflicts = append(conflicts, MergeConflict{
						Kind:   ConflictParentCycle,
						Target: minID,
						Ours:   mergedParent[minID],
						Theirs: mergedParent[minID],
					})
				}
				break
			}
			state[cur] = stateVisiting
			pathIdx[cur] = len(path)
			path = append(path, cur)
			p, ok := mergedParent[cur]
			if !ok {
				break
			}
			cur = p
		}
		for _, node := range path {
			state[node] = stateVisited
		}
	}
	return conflicts
}

// ThreeWayMerge fusiona estructuralmente ours y theirs respecto a base en todos los niveles
// del árbol (metadatos, términos exactos, preámbulo, contenido, parentesco, profundidad relativa
// y orden de hermanas). No muta las entradas y no intenta diff3 intra-cláusula.
func ThreeWayMerge(base, ours, theirs *clause.Document) (MergeResult, error) {
	baseHash, err := HashDocV1(base)
	if err != nil {
		return MergeResult{}, err
	}
	oursHash, err := HashDocV1(ours)
	if err != nil {
		return MergeResult{}, err
	}
	theirsHash, err := HashDocV1(theirs)
	if err != nil {
		return MergeResult{}, err
	}
	if base.Meta.DocKey != ours.Meta.DocKey || base.Meta.DocKey != theirs.Meta.DocKey {
		return MergeResult{}, newDomainError(
			ErrCodeInvalidDocKey,
			fmt.Sprintf("doc_key inconsistente en 3-way merge: base=%q ours=%q theirs=%q", base.Meta.DocKey, ours.Meta.DocKey, theirs.Meta.DocKey),
			nil,
		)
	}

	baseByID := indexDocClauses(base)
	oursByID := indexDocClauses(ours)
	theirsByID := indexDocClauses(theirs)

	var conflicts []MergeConflict

	// 1. Metadatos (title y doc_type).
	mergedMeta := clause.Frontmatter{
		DocKey: base.Meta.DocKey,
	}
	mergeMetaField := func(target, bVal, oVal, tVal string) string {
		oCh := bVal != oVal
		tCh := bVal != tVal
		switch {
		case oCh && tCh && oVal != tVal:
			conflicts = append(conflicts, MergeConflict{
				Kind:   ConflictMetadata,
				Target: target,
				Base:   bVal,
				Ours:   oVal,
				Theirs: tVal,
			})
			return ""
		case oCh:
			return oVal
		case tCh:
			return tVal
		default:
			return bVal
		}
	}
	mergedMeta.Title = mergeMetaField("meta:title", base.Meta.Title, ours.Meta.Title, theirs.Meta.Title)
	mergedMeta.DocType = mergeMetaField("meta:doc_type", base.Meta.DocType, ours.Meta.DocType, theirs.Meta.DocType)

	// 2. Términos exactos (sin falsos conflictos ante equivalencias canónicas).
	termKeySet := make(map[string]struct{}, len(baseHash.Terms)+len(oursHash.Terms)+len(theirsHash.Terms))
	for k := range baseHash.Terms {
		termKeySet[k] = struct{}{}
	}
	for k := range oursHash.Terms {
		termKeySet[k] = struct{}{}
	}
	for k := range theirsHash.Terms {
		termKeySet[k] = struct{}{}
	}
	termKeys := make([]string, 0, len(termKeySet))
	for k := range termKeySet {
		termKeys = append(termKeys, k)
	}
	sort.Strings(termKeys)

	mergedTerms := make(map[string]clause.RawTerm)
	for _, k := range termKeys {
		bt, bok := baseHash.Terms[k]
		ot, ook := oursHash.Terms[k]
		tt, tok := theirsHash.Terms[k]

		oCh := bok != ook || (bok && ook && !canonicalTermEqual(bt, ot))
		tCh := bok != tok || (bok && tok && !canonicalTermEqual(bt, tt))

		switch {
		case oCh && tCh && (ook != tok || (ook && tok && !canonicalTermEqual(ot, tt))):
			bStr, oStr, tStr := "", "", ""
			if bok {
				bStr = formatCanonicalTerm(bt)
			}
			if ook {
				oStr = formatCanonicalTerm(ot)
			}
			if tok {
				tStr = formatCanonicalTerm(tt)
			}
			conflicts = append(conflicts, MergeConflict{
				Kind:   ConflictTerm,
				Target: "term:" + k,
				Base:   bStr,
				Ours:   oStr,
				Theirs: tStr,
			})
		case oCh:
			if ook {
				mergedTerms[k] = ours.Meta.Terms[k]
			}
		case tCh:
			if tok {
				mergedTerms[k] = theirs.Meta.Terms[k]
			}
		default:
			if bok {
				mergedTerms[k] = base.Meta.Terms[k]
			}
		}
	}
	if len(mergedTerms) > 0 {
		mergedMeta.Terms = mergedTerms
	}

	// 3. Preámbulo (#preambulo).
	mergedPreamble := base.Preamble
	var mergedPreambleLinks []string
	if len(base.PreambleLinks) > 0 {
		mergedPreambleLinks = append([]string(nil), base.PreambleLinks...)
	}
	oPreCh := baseHash.PreambleHash != oursHash.PreambleHash
	tPreCh := baseHash.PreambleHash != theirsHash.PreambleHash
	switch {
	case oPreCh && tPreCh && oursHash.PreambleHash != theirsHash.PreambleHash:
		conflicts = append(conflicts, MergeConflict{
			Kind:   ConflictPreamble,
			Target: "preambulo",
			Base:   base.Preamble,
			Ours:   ours.Preamble,
			Theirs: theirs.Preamble,
		})
	case oPreCh:
		mergedPreamble = ours.Preamble
		if len(ours.PreambleLinks) > 0 {
			mergedPreambleLinks = append([]string(nil), ours.PreambleLinks...)
		} else {
			mergedPreambleLinks = nil
		}
	case tPreCh:
		mergedPreamble = theirs.Preamble
		if len(theirs.PreambleLinks) > 0 {
			mergedPreambleLinks = append([]string(nil), theirs.PreambleLinks...)
		} else {
			mergedPreambleLinks = nil
		}
	}

	// 4. Detección simétrica delete-parent vs. edit/add/move-child.
	deleteParentFlagged := make(map[string]bool)
	detectDeleteParentSide(base, baseByID, baseHash, oursByID, theirs, theirsByID, theirsHash, true, deleteParentFlagged, &conflicts)
	detectDeleteParentSide(base, baseByID, baseHash, theirsByID, ours, oursByID, oursHash, false, deleteParentFlagged, &conflicts)

	// 5. Presencia, contenido, RawHeading, ParentID y salto relativo de Level.
	idSet := make(map[string]struct{}, len(baseByID)+len(oursByID)+len(theirsByID))
	for id := range baseByID {
		idSet[id] = struct{}{}
	}
	for id := range oursByID {
		idSet[id] = struct{}{}
	}
	for id := range theirsByID {
		idSet[id] = struct{}{}
	}
	allIDs := make([]string, 0, len(idSet))
	for id := range idSet {
		allIDs = append(allIDs, id)
	}
	sort.Strings(allIDs)

	survivingClauses := make(map[string]clause.Clause, len(allIDs))
	mergedParent := make(map[string]string, len(allIDs))
	desiredGap := make(map[string]int, len(allIDs))
	var survivingIDs []string

	for _, id := range allIDs {
		bi, bok := baseByID[id]
		oi, ook := oursByID[id]
		ti, tok := theirsByID[id]

		var bc, oc, tc clause.Clause
		if bok {
			bc = base.Clauses[bi]
		}
		if ook {
			oc = ours.Clauses[oi]
		}
		if tok {
			tc = theirs.Clauses[ti]
		}

		if deleteParentFlagged[id] {
			continue
		}

		// Caso A: cláusula nueva (no existía en base).
		if !bok {
			switch {
			case ook && !tok:
				survivingClauses[id] = oc
				mergedParent[id] = oc.ParentID
				desiredGap[id] = clauseGap(ours, oursByID, oc)
				survivingIDs = append(survivingIDs, id)
			case !ook && tok:
				survivingClauses[id] = tc
				mergedParent[id] = tc.ParentID
				desiredGap[id] = clauseGap(theirs, theirsByID, tc)
				survivingIDs = append(survivingIDs, id)
			case ook && tok:
				hasErr := false
				if oursHash.ClauseHashes[id] != theirsHash.ClauseHashes[id] {
					conflicts = append(conflicts, MergeConflict{
						Kind:   ConflictClauseContent,
						Target: id,
						Ours:   oc.NormalizedBody,
						Theirs: tc.NormalizedBody,
					})
					hasErr = true
				}
				if oc.ParentID != tc.ParentID {
					conflicts = append(conflicts, MergeConflict{
						Kind:   ConflictParentMove,
						Target: id,
						Ours:   oc.ParentID,
						Theirs: tc.ParentID,
					})
					hasErr = true
				}
				oGap := clauseGap(ours, oursByID, oc)
				tGap := clauseGap(theirs, theirsByID, tc)
				if oGap != tGap {
					conflicts = append(conflicts, MergeConflict{
						Kind:   ConflictLevel,
						Target: id,
						Ours:   strconv.Itoa(oc.Level),
						Theirs: strconv.Itoa(tc.Level),
					})
					hasErr = true
				}
				if !hasErr {
					chosen := oc
					survivingClauses[id] = chosen
					mergedParent[id] = oc.ParentID
					desiredGap[id] = oGap
					survivingIDs = append(survivingIDs, id)
				}
			}
			continue
		}

		// Caso B: cláusula eliminada en ambos lados.
		if !ook && !tok {
			continue
		}

		// Caso C: eliminada en un lado y viva en el otro.
		if !ook || !tok {
			var liveDoc *clause.Document
			var liveByID map[string]int
			var liveC clause.Clause
			var liveHash string
			if ook {
				liveDoc, liveByID, liveC, liveHash = ours, oursByID, oc, oursHash.ClauseHashes[id]
			} else {
				liveDoc, liveByID, liveC, liveHash = theirs, theirsByID, tc, theirsHash.ClauseHashes[id]
			}

			bodyCh := baseHash.ClauseHashes[id] != liveHash
			parentCh := bc.ParentID != liveC.ParentID
			gapCh := clauseGap(base, baseByID, bc) != clauseGap(liveDoc, liveByID, liveC)

			if bodyCh {
				c := MergeConflict{
					Kind:   ConflictClauseContent,
					Target: id,
					Base:   bc.NormalizedBody,
				}
				if ook {
					c.Ours = oc.NormalizedBody
					c.Theirs = ""
				} else {
					c.Ours = ""
					c.Theirs = tc.NormalizedBody
				}
				conflicts = append(conflicts, c)
				continue
			}
			if parentCh {
				c := MergeConflict{
					Kind:   ConflictParentMove,
					Target: id,
					Base:   bc.ParentID,
				}
				if ook {
					c.Ours = oc.ParentID
					c.Theirs = ""
				} else {
					c.Ours = ""
					c.Theirs = tc.ParentID
				}
				conflicts = append(conflicts, c)
				continue
			}
			if gapCh {
				c := MergeConflict{
					Kind:   ConflictLevel,
					Target: id,
					Base:   strconv.Itoa(bc.Level),
				}
				if ook {
					c.Ours = strconv.Itoa(oc.Level)
					c.Theirs = ""
				} else {
					c.Ours = ""
					c.Theirs = strconv.Itoa(tc.Level)
				}
				conflicts = append(conflicts, c)
				continue
			}
			// Eliminación limpia sin cambios concurrentes.
			continue
		}

		// Caso D: sobreviviente en los tres árboles.
		oHashCh := baseHash.ClauseHashes[id] != oursHash.ClauseHashes[id]
		tHashCh := baseHash.ClauseHashes[id] != theirsHash.ClauseHashes[id]

		clauseErr := false
		if oHashCh && tHashCh && oursHash.ClauseHashes[id] != theirsHash.ClauseHashes[id] {
			conflicts = append(conflicts, MergeConflict{
				Kind:   ConflictClauseContent,
				Target: id,
				Base:   bc.NormalizedBody,
				Ours:   oc.NormalizedBody,
				Theirs: tc.NormalizedBody,
			})
			clauseErr = true
		}

		oParentCh := bc.ParentID != oc.ParentID
		tParentCh := bc.ParentID != tc.ParentID
		var newParent string
		switch {
		case oParentCh && tParentCh && oc.ParentID != tc.ParentID:
			conflicts = append(conflicts, MergeConflict{
				Kind:   ConflictParentMove,
				Target: id,
				Base:   bc.ParentID,
				Ours:   oc.ParentID,
				Theirs: tc.ParentID,
			})
			clauseErr = true
		case oParentCh:
			newParent = oc.ParentID
		case tParentCh:
			newParent = tc.ParentID
		default:
			newParent = bc.ParentID
		}

		bGap := clauseGap(base, baseByID, bc)
		oGap := clauseGap(ours, oursByID, oc)
		tGap := clauseGap(theirs, theirsByID, tc)
		oGapCh := oGap != bGap
		tGapCh := tGap != bGap

		var newGap int
		switch {
		case oParentCh && !tParentCh:
			if tGapCh && tGap != oGap {
				conflicts = append(conflicts, MergeConflict{
					Kind:   ConflictLevel,
					Target: id,
					Base:   strconv.Itoa(bc.Level),
					Ours:   strconv.Itoa(oc.Level),
					Theirs: strconv.Itoa(tc.Level),
				})
				clauseErr = true
			} else {
				newGap = oGap
			}
		case tParentCh && !oParentCh:
			if oGapCh && oGap != tGap {
				conflicts = append(conflicts, MergeConflict{
					Kind:   ConflictLevel,
					Target: id,
					Base:   strconv.Itoa(bc.Level),
					Ours:   strconv.Itoa(oc.Level),
					Theirs: strconv.Itoa(tc.Level),
				})
				clauseErr = true
			} else {
				newGap = tGap
			}
		case oParentCh && tParentCh:
			if oGap != tGap {
				conflicts = append(conflicts, MergeConflict{
					Kind:   ConflictLevel,
					Target: id,
					Base:   strconv.Itoa(bc.Level),
					Ours:   strconv.Itoa(oc.Level),
					Theirs: strconv.Itoa(tc.Level),
				})
				clauseErr = true
			} else {
				newGap = oGap
			}
		default:
			if oGapCh && tGapCh && oGap != tGap {
				conflicts = append(conflicts, MergeConflict{
					Kind:   ConflictLevel,
					Target: id,
					Base:   strconv.Itoa(bc.Level),
					Ours:   strconv.Itoa(oc.Level),
					Theirs: strconv.Itoa(tc.Level),
				})
				clauseErr = true
			} else if oGapCh {
				newGap = oGap
			} else if tGapCh {
				newGap = tGap
			} else {
				newGap = bGap
			}
		}

		if clauseErr {
			continue
		}

		// Selección determinística de contenido y RawHeading (sin renumeración silenciosa).
		var chosen clause.Clause
		switch {
		case oHashCh:
			chosen = oc
		case tHashCh:
			chosen = tc
		default:
			chosen = bc
			oHeadCh := bc.RawHeading != oc.RawHeading
			tHeadCh := bc.RawHeading != tc.RawHeading
			if oHeadCh {
				chosen.RawHeading = oc.RawHeading
			} else if tHeadCh {
				chosen.RawHeading = tc.RawHeading
			}
		}

		chosen.ParentID = newParent
		survivingClauses[id] = chosen
		mergedParent[id] = newParent
		desiredGap[id] = newGap
		survivingIDs = append(survivingIDs, id)
	}

	// 6. Detección de ciclos de parentesco.
	cycleConflicts := detectParentCycles(survivingIDs, mergedParent)
	conflicts = append(conflicts, cycleConflicts...)

	// 7. Fusión de orden de hermanas en TODOS los niveles (raíz y padres sobrevivientes).
	survivingSet := make(map[string]bool, len(survivingIDs))
	for _, id := range survivingIDs {
		survivingSet[id] = true
	}

	baseByParent := make(map[string][]string)
	oursByParent := make(map[string][]string)
	theirsByParent := make(map[string][]string)
	for _, c := range base.Clauses {
		if survivingSet[c.ID] && mergedParent[c.ID] == c.ParentID {
			baseByParent[c.ParentID] = append(baseByParent[c.ParentID], c.ID)
		}
	}
	for _, c := range ours.Clauses {
		if survivingSet[c.ID] && mergedParent[c.ID] == c.ParentID {
			oursByParent[c.ParentID] = append(oursByParent[c.ParentID], c.ID)
		}
	}
	for _, c := range theirs.Clauses {
		if survivingSet[c.ID] && mergedParent[c.ID] == c.ParentID {
			theirsByParent[c.ParentID] = append(theirsByParent[c.ParentID], c.ID)
		}
	}

	parents := make([]string, 0, len(survivingIDs)+1)
	parents = append(parents, "")
	parents = append(parents, survivingIDs...)

	mergedOrder := make(map[string][]string, len(parents))
	for _, pid := range parents {
		bSeq := baseByParent[pid]
		oSeq := oursByParent[pid]
		tSeq := theirsByParent[pid]
		if len(bSeq) == 0 && len(oSeq) == 0 && len(tSeq) == 0 {
			continue
		}
		order, ok := mergeSiblingOrder(bSeq, oSeq, tSeq)
		if !ok {
			target := "order:" + pid
			if pid == "" {
				target = "order:root"
			}
			conflicts = append(conflicts, MergeConflict{
				Kind:   ConflictOrder,
				Target: target,
				Base:   strings.Join(bSeq, ","),
				Ours:   strings.Join(oSeq, ","),
				Theirs: strings.Join(tSeq, ","),
			})
			continue
		}
		mergedOrder[pid] = order
	}

	if len(conflicts) > 0 {
		sortConflicts(conflicts)
		return MergeResult{Document: nil, Conflicts: conflicts}, nil
	}

	// 8. Propagación top-down de Level por delta relativo y validación de profundidad <= 6.
	mergedLevel := make(map[string]int, len(survivingIDs))
	var resolveLevel func(id string) (int, error)
	resolveLevel = func(id string) (int, error) {
		if lvl, ok := mergedLevel[id]; ok {
			return lvl, nil
		}
		gap := desiredGap[id]
		if gap < 1 {
			return 0, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("salto de nivel inválido (%d) en cláusula %q", gap, id), nil)
		}
		pid := mergedParent[id]
		lvl := gap
		if pid != "" {
			pLvl, err := resolveLevel(pid)
			if err != nil {
				return 0, err
			}
			lvl = pLvl + gap
		}
		if lvl > 6 {
			return 0, newDomainError(
				ErrCodeMaxHeadingDepthExceeded,
				fmt.Sprintf("reubicación de cláusula %q excede la profundidad máxima de encabezado (nivel %d > 6)", id, lvl),
				nil,
			)
		}
		mergedLevel[id] = lvl
		return lvl, nil
	}
	for _, id := range survivingIDs {
		if _, err := resolveLevel(id); err != nil {
			return MergeResult{}, err
		}
	}

	// Verificar invariante ATX entre hermanas: un hermano posterior no puede quedar más profundo
	// que el anterior (de lo contrario ParseDocument lo anidaría bajo el hermano previo).
	for _, pid := range parents {
		children := mergedOrder[pid]
		for i := 1; i < len(children); i++ {
			prevID := children[i-1]
			curID := children[i]
			if mergedLevel[curID] > mergedLevel[prevID] {
				conflicts = append(conflicts, MergeConflict{
					Kind:   ConflictLevel,
					Target: curID,
					Base:   strconv.Itoa(mergedLevel[prevID]),
					Ours:   strconv.Itoa(mergedLevel[curID]),
					Theirs: strconv.Itoa(mergedLevel[curID]),
				})
			}
		}
	}
	if len(conflicts) > 0 {
		sortConflicts(conflicts)
		return MergeResult{Document: nil, Conflicts: conflicts}, nil
	}

	// 9. Ensamblar *clause.Document final en pre-orden con Position 0-based por padre.
	mergedDoc := &clause.Document{
		Meta:          mergedMeta,
		Preamble:      mergedPreamble,
		PreambleLinks: mergedPreambleLinks,
		Clauses:       make([]clause.Clause, 0, len(survivingIDs)),
		ByID:          make(map[string]int, len(survivingIDs)),
	}

	var appendPreorder func(pid string)
	appendPreorder = func(pid string) {
		children := mergedOrder[pid]
		for pos, id := range children {
			c := survivingClauses[id]
			c.ParentID = pid
			c.Position = pos
			c.Level = mergedLevel[id]
			if len(c.Links) > 0 {
				c.Links = append([]string(nil), c.Links...)
			} else {
				c.Links = nil
			}
			mergedDoc.ByID[id] = len(mergedDoc.Clauses)
			mergedDoc.Clauses = append(mergedDoc.Clauses, c)
			appendPreorder(id)
		}
	}
	appendPreorder("")

	return MergeResult{Document: mergedDoc}, nil
}
