package dag

import (
	"fmt"
	"sort"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
)

// ClauseChange registra las banderas ortogonales de cambio de una cláusula individual.
type ClauseChange struct {
	ID           string
	Added        bool
	Removed      bool
	Modified     bool // clause_hash (HashClauseV1) cambió
	Moved        bool // ParentID cambió o quedó fuera de la LIS de hermanas
	LevelChanged bool // OldLevel != NewLevel en cláusula sobreviviente
	OldPos       int
	NewPos       int
	OldParent    string
	NewParent    string
	OldLevel     int
	NewLevel     int
}

// TermChange describe la adición, eliminación o cambio canónico de un término de portada.
type TermChange struct {
	Key string
	Old *CanonicalTerm // nil si fue añadido
	New *CanonicalTerm // nil si fue eliminado
}

// DocDiff resume todas las diferencias estructurales entre dos versiones de un documento.
type DocDiff struct {
	DocKey          string
	MetadataChanged bool
	OldTitle        string
	NewTitle        string
	OldDocType      string
	NewDocType      string
	PreambleChanged bool
	OldPreambleHash string
	NewPreambleHash string
	TermChanges     []TermChange
	Clauses         map[string]ClauseChange
}

// RepoDiff resume los cambios entre dos instantáneas de repositorio contractual y sus reglas.
type RepoDiff struct {
	AddedDocs    []string
	RemovedDocs  []string
	ModifiedDocs map[string]DocDiff
	RulesChanged bool
	OldRulesHash string
	NewRulesHash string
}

func canonicalTermEqual(a, b CanonicalTerm) bool {
	if a.Dimension != b.Dimension || a.Currency != b.Currency || a.CanonicalUnit != b.CanonicalUnit {
		return false
	}
	if a.exact != nil && b.exact != nil {
		return a.exact.Cmp(b.exact) == 0
	}
	return a.CanonicalValue == b.CanonicalValue
}

func indexDocClauses(doc *clause.Document) map[string]int {
	idx := make(map[string]int, len(doc.Clauses))
	for i, c := range doc.Clauses {
		idx[c.ID] = i
	}
	return idx
}

// lisIDs calcula la subsecuencia creciente más larga (LIS) mediante patience sorting
// en O(k log k) tiempo y O(k) memoria, devolviendo el conjunto de IDs pertenecientes a la LIS.
// Como los clause_id son únicos por documento, LCS(bSame, tSame) se reduce exactamente a LIS.
func lisIDs(bSame, tSame []string, inLIS map[string]bool) {
	k := len(bSame)
	if k == 0 || len(tSame) == 0 {
		return
	}
	posInBase := make(map[string]int, k)
	for i, id := range bSame {
		posInBase[id] = i
	}

	seq := make([]int, len(tSame))
	for i, id := range tSame {
		seq[i] = posInBase[id]
	}

	tails := make([]int, 0, len(seq)) // índices en seq del menor final para cada longitud
	prev := make([]int, len(seq))     // predecesor en seq para reconstruir la LIS

	for i, val := range seq {
		j := sort.Search(len(tails), func(idx int) bool {
			return seq[tails[idx]] >= val
		})
		if j > 0 {
			prev[i] = tails[j-1]
		} else {
			prev[i] = -1
		}
		if j == len(tails) {
			tails = append(tails, i)
		} else {
			tails[j] = i
		}
	}

	for cur := tails[len(tails)-1]; cur >= 0; cur = prev[cur] {
		inLIS[tSame[cur]] = true
	}
}

func diffDocWithHashes(base, target *clause.Document, baseHash, targetHash DocHashResult, baseByID, targetByID map[string]int) DocDiff {
	diff := DocDiff{
		DocKey:          base.Meta.DocKey,
		MetadataChanged: base.Meta.Title != target.Meta.Title || base.Meta.DocType != target.Meta.DocType,
		OldTitle:        base.Meta.Title,
		NewTitle:        target.Meta.Title,
		OldDocType:      base.Meta.DocType,
		NewDocType:      target.Meta.DocType,
		PreambleChanged: baseHash.PreambleHash != targetHash.PreambleHash,
		OldPreambleHash: baseHash.PreambleHash,
		NewPreambleHash: targetHash.PreambleHash,
		Clauses:         make(map[string]ClauseChange),
	}

	// Comparación determinística de términos canónicos exactos ordenados por clave.
	termKeySet := make(map[string]struct{}, len(baseHash.Terms)+len(targetHash.Terms))
	for k := range baseHash.Terms {
		termKeySet[k] = struct{}{}
	}
	for k := range targetHash.Terms {
		termKeySet[k] = struct{}{}
	}
	termKeys := make([]string, 0, len(termKeySet))
	for k := range termKeySet {
		termKeys = append(termKeys, k)
	}
	sort.Strings(termKeys)

	for _, k := range termKeys {
		bt, bok := baseHash.Terms[k]
		tt, tok := targetHash.Terms[k]
		switch {
		case !bok && tok:
			newCopy := tt
			diff.TermChanges = append(diff.TermChanges, TermChange{
				Key: k,
				New: &newCopy,
			})
		case bok && !tok:
			oldCopy := bt
			diff.TermChanges = append(diff.TermChanges, TermChange{
				Key: k,
				Old: &oldCopy,
			})
		case bok && tok && !canonicalTermEqual(bt, tt):
			oldCopy := bt
			newCopy := tt
			diff.TermChanges = append(diff.TermChanges, TermChange{
				Key: k,
				Old: &oldCopy,
				New: &newCopy,
			})
		}
	}

	// Agrupar hermanas sobrevivientes cuyo ParentID no cambió.
	bSameByParent := make(map[string][]string)
	tSameByParent := make(map[string][]string)
	for _, bc := range base.Clauses {
		if ti, ok := targetByID[bc.ID]; ok && target.Clauses[ti].ParentID == bc.ParentID {
			bSameByParent[bc.ParentID] = append(bSameByParent[bc.ParentID], bc.ID)
		}
	}
	for _, tc := range target.Clauses {
		if bi, ok := baseByID[tc.ID]; ok && base.Clauses[bi].ParentID == tc.ParentID {
			tSameByParent[tc.ParentID] = append(tSameByParent[tc.ParentID], tc.ID)
		}
	}

	// Calcular LIS determinística por cada padre con hermanas sobrevivientes.
	inLIS := make(map[string]bool, len(base.Clauses))
	for parent, bSame := range bSameByParent {
		tSame := tSameByParent[parent]
		lisIDs(bSame, tSame, inLIS)
	}

	for _, bc := range base.Clauses {
		ti, ok := targetByID[bc.ID]
		if !ok {
			diff.Clauses[bc.ID] = ClauseChange{
				ID:        bc.ID,
				Removed:   true,
				OldPos:    bc.Position,
				OldParent: bc.ParentID,
				OldLevel:  bc.Level,
			}
			continue
		}
		tc := target.Clauses[ti]
		modified := baseHash.ClauseHashes[bc.ID] != targetHash.ClauseHashes[tc.ID]
		moved := bc.ParentID != tc.ParentID || !inLIS[bc.ID]
		levelChanged := bc.Level != tc.Level
		if modified || moved || levelChanged {
			diff.Clauses[bc.ID] = ClauseChange{
				ID:           bc.ID,
				Modified:     modified,
				Moved:        moved,
				LevelChanged: levelChanged,
				OldPos:       bc.Position,
				NewPos:       tc.Position,
				OldParent:    bc.ParentID,
				NewParent:    tc.ParentID,
				OldLevel:     bc.Level,
				NewLevel:     tc.Level,
			}
		}
	}

	for _, tc := range target.Clauses {
		if _, ok := baseByID[tc.ID]; !ok {
			diff.Clauses[tc.ID] = ClauseChange{
				ID:        tc.ID,
				Added:     true,
				NewPos:    tc.Position,
				NewParent: tc.ParentID,
				NewLevel:  tc.Level,
			}
		}
	}

	return diff
}

func hasDocChanges(d DocDiff) bool {
	return d.MetadataChanged || d.PreambleChanged || len(d.TermChanges) > 0 || len(d.Clauses) > 0
}

// DiffDocuments calcula el diff estructural ortogonal entre dos versiones del mismo documento
// usando LIS (patience sorting) en O(n log n) tiempo y O(n) memoria sin mutar las entradas.
func DiffDocuments(base, target *clause.Document) (DocDiff, error) {
	baseHash, err := HashDocV1(base)
	if err != nil {
		return DocDiff{}, err
	}
	targetHash, err := HashDocV1(target)
	if err != nil {
		return DocDiff{}, err
	}
	if base.Meta.DocKey != target.Meta.DocKey {
		return DocDiff{}, newDomainError(
			ErrCodeInvalidDocKey,
			fmt.Sprintf("doc_key distinto en diff: %q vs %q", base.Meta.DocKey, target.Meta.DocKey),
			nil,
		)
	}

	baseByID := indexDocClauses(base)
	targetByID := indexDocClauses(target)
	return diffDocWithHashes(base, target, baseHash, targetHash, baseByID, targetByID), nil
}

// DiffTrees compara dos instantáneas de repositorio contractual (indexadas por doc_key)
// junto con sus conjuntos opcionales de reglas interdocumento (.lexdag/rules.yaml).
func DiffTrees(baseDocs, targetDocs map[string]*clause.Document, baseRules, targetRules *RuleSet) (RepoDiff, error) {
	res := RepoDiff{
		ModifiedDocs: make(map[string]DocDiff),
	}

	keySet := make(map[string]struct{}, len(baseDocs)+len(targetDocs))
	for k := range baseDocs {
		keySet[k] = struct{}{}
	}
	for k := range targetDocs {
		keySet[k] = struct{}{}
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		if !validIDRe.MatchString(k) {
			return RepoDiff{}, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("doc_key inválido en árbol %q", k), nil)
		}
		bDoc, inBase := baseDocs[k]
		tDoc, inTarget := targetDocs[k]

		if inBase {
			if bDoc == nil {
				return RepoDiff{}, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("documento base nulo para %q", k), nil)
			}
			if bDoc.Meta.DocKey != k {
				return RepoDiff{}, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("doc_key base no coincide con clave %q: %q", k, bDoc.Meta.DocKey), nil)
			}
		}
		if inTarget {
			if tDoc == nil {
				return RepoDiff{}, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("documento objetivo nulo para %q", k), nil)
			}
			if tDoc.Meta.DocKey != k {
				return RepoDiff{}, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("doc_key objetivo no coincide con clave %q: %q", k, tDoc.Meta.DocKey), nil)
			}
		}

		switch {
		case !inBase && inTarget:
			if _, err := HashDocV1(tDoc); err != nil {
				return RepoDiff{}, err
			}
			res.AddedDocs = append(res.AddedDocs, k)
		case inBase && !inTarget:
			if _, err := HashDocV1(bDoc); err != nil {
				return RepoDiff{}, err
			}
			res.RemovedDocs = append(res.RemovedDocs, k)
		default:
			d, err := DiffDocuments(bDoc, tDoc)
			if err != nil {
				return RepoDiff{}, err
			}
			if hasDocChanges(d) {
				res.ModifiedDocs[k] = d
			}
		}
	}

	if baseRules != nil {
		res.OldRulesHash = HashRulesV1(*baseRules)
	}
	if targetRules != nil {
		res.NewRulesHash = HashRulesV1(*targetRules)
	}
	res.RulesChanged = res.OldRulesHash != res.NewRulesHash

	return res, nil
}
