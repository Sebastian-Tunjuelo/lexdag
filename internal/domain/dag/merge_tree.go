package dag

import (
	"fmt"
	"sort"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"gopkg.in/yaml.v3"
)

// TreeConflict describe un conflicto explícito durante el 3-way merge de un árbol completo de repositorio.
type TreeConflict struct {
	DocKey string       `json:"doc_key"` // "" si el conflicto es sobre .lexdag/rules.yaml
	Kind   ConflictKind `json:"kind"`
	Target string       `json:"target"`
	Base   string       `json:"base"`
	Ours   string       `json:"ours"`
	Theirs string       `json:"theirs"`
}

// TreeMergeResult contiene el árbol fusionado renderizado o la lista determinística de conflictos.
type TreeMergeResult struct {
	Documents    map[string]*clause.Document // nil si len(Conflicts) > 0
	RawMarkdown  map[string]string           // salida de RenderDocument por doc_key
	Rules        *RuleSet
	RulesYAML    string
	HasRules     bool
	RepoTreeHash string
	Conflicts    []TreeConflict
}

// HasConflicts informa si el resultado del merge contiene conflictos sin resolver.
func (r TreeMergeResult) HasConflicts() bool {
	return len(r.Conflicts) > 0
}

// ConflictError devuelve nil si no hay conflictos, o *DomainError con código MERGE_CONFLICT.
func (r TreeMergeResult) ConflictError() error {
	if !r.HasConflicts() {
		return nil
	}
	return newDomainError(
		ErrCodeMergeConflict,
		fmt.Sprintf("se detectaron %d conflicto(s) de fusión en el árbol del repositorio", len(r.Conflicts)),
		nil,
	)
}

func sortTreeConflicts(conflicts []TreeConflict) {
	sort.Slice(conflicts, func(i, j int) bool {
		a, b := conflicts[i], conflicts[j]
		if a.DocKey != b.DocKey {
			return a.DocKey < b.DocKey
		}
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

func validateTreeDocEntry(side, key string, doc *clause.Document) error {
	if doc == nil {
		return newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("documento %s nulo para %q", side, key), nil)
	}
	if doc.Meta.DocKey != key {
		return newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("doc_key %s no coincide con clave %q: %q", side, key, doc.Meta.DocKey), nil)
	}
	return nil
}

func renderAndCloneDoc(doc *clause.Document) (*clause.Document, string, string, error) {
	rendered, err := RenderDocument(doc)
	if err != nil {
		return nil, "", "", err
	}
	norm := clause.Normalize(rendered)
	cloned, err := clause.ParseDocument(norm)
	if err != nil {
		return nil, "", "", err
	}
	hashRes, err := HashDocV1(cloned)
	if err != nil {
		return nil, "", "", err
	}
	return cloned, string(norm), hashRes.DocTreeHash, nil
}

func cloneRuleSet(rs *RuleSet) *RuleSet {
	if rs == nil {
		return nil
	}
	rulesCopy := make([]Rule, len(rs.Rules))
	copy(rulesCopy, rs.Rules)
	return &RuleSet{
		Version: rs.Version,
		Rules:   rulesCopy,
	}
}

func normalizeOrMarshalRules(rs *RuleSet, rawYAML string) (string, error) {
	if rs == nil {
		return "", nil
	}
	if rawYAML != "" {
		return string(clause.Normalize([]byte(rawYAML))), nil
	}
	b, err := yaml.Marshal(rs)
	if err != nil {
		return "", newDomainError(ErrCodeInvalidRulesFile, "no se pudo serializar el conjunto de reglas fusionado", err)
	}
	return string(clause.Normalize(b)), nil
}

// ThreeWayMergeTrees fusiona determinísticamente tres instantáneas de repositorio completas
// (documentos por doc_key y archivo opcional .lexdag/rules.yaml) sin mutar las entradas.
// Si existen conflictos, devuelve Documents == nil.
func ThreeWayMergeTrees(
	baseDocs, oursDocs, theirsDocs map[string]*clause.Document,
	baseRules, oursRules, theirsRules *RuleSet,
	baseRulesYAML, oursRulesYAML, theirsRulesYAML string,
) (TreeMergeResult, error) {
	return threeWayMergeTrees(
		baseDocs, oursDocs, theirsDocs,
		baseRules, oursRules, theirsRules,
		baseRulesYAML, oursRulesYAML, theirsRulesYAML,
		false,
	)
}

// ThreeWayMergeTreesForResolution ejecuta el mismo análisis 3-way determinístico que
// ThreeWayMergeTrees pero conserva en Documents/RawMarkdown/Rules/RulesYAML/HasRules
// todos los documentos y reglas NO conflictivos ya fusionados, junto con Conflicts[]
// ordenados, para permitir que el servicio de resolución aplique encima únicamente
// las resoluciones explícitas del usuario.
func ThreeWayMergeTreesForResolution(
	baseDocs, oursDocs, theirsDocs map[string]*clause.Document,
	baseRules, oursRules, theirsRules *RuleSet,
	baseRulesYAML, oursRulesYAML, theirsRulesYAML string,
) (TreeMergeResult, error) {
	return threeWayMergeTrees(
		baseDocs, oursDocs, theirsDocs,
		baseRules, oursRules, theirsRules,
		baseRulesYAML, oursRulesYAML, theirsRulesYAML,
		true,
	)
}

func threeWayMergeTrees(
	baseDocs, oursDocs, theirsDocs map[string]*clause.Document,
	baseRules, oursRules, theirsRules *RuleSet,
	baseRulesYAML, oursRulesYAML, theirsRulesYAML string,
	preserveNonConflicting bool,
) (TreeMergeResult, error) {
	keySet := make(map[string]struct{}, len(baseDocs)+len(oursDocs)+len(theirsDocs))
	for k := range baseDocs {
		keySet[k] = struct{}{}
	}
	for k := range oursDocs {
		keySet[k] = struct{}{}
	}
	for k := range theirsDocs {
		keySet[k] = struct{}{}
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	mergedDocs := make(map[string]*clause.Document, len(keys))
	mergedRaw := make(map[string]string, len(keys))
	entries := make([]TreeEntry, 0, len(keys))
	var conflicts []TreeConflict

	for _, k := range keys {
		if !validIDRe.MatchString(k) {
			return TreeMergeResult{}, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("doc_key inválido en árbol %q", k), nil)
		}
		bDoc, inBase := baseDocs[k]
		oDoc, inOurs := oursDocs[k]
		tDoc, inTheirs := theirsDocs[k]

		if inBase {
			if err := validateTreeDocEntry("base", k, bDoc); err != nil {
				return TreeMergeResult{}, err
			}
		}
		if inOurs {
			if err := validateTreeDocEntry("ours", k, oDoc); err != nil {
				return TreeMergeResult{}, err
			}
		}
		if inTheirs {
			if err := validateTreeDocEntry("theirs", k, tDoc); err != nil {
				return TreeMergeResult{}, err
			}
		}

		switch {
		case !inBase && inOurs && !inTheirs:
			if _, err := HashDocV1(oDoc); err != nil {
				return TreeMergeResult{}, err
			}
			cloned, rawMD, treeHash, err := renderAndCloneDoc(oDoc)
			if err != nil {
				return TreeMergeResult{}, err
			}
			mergedDocs[k] = cloned
			mergedRaw[k] = rawMD
			entries = append(entries, TreeEntry{DocKey: k, DocTreeHash: treeHash})

		case !inBase && !inOurs && inTheirs:
			if _, err := HashDocV1(tDoc); err != nil {
				return TreeMergeResult{}, err
			}
			cloned, rawMD, treeHash, err := renderAndCloneDoc(tDoc)
			if err != nil {
				return TreeMergeResult{}, err
			}
			mergedDocs[k] = cloned
			mergedRaw[k] = rawMD
			entries = append(entries, TreeEntry{DocKey: k, DocTreeHash: treeHash})

		case !inBase && inOurs && inTheirs:
			oHash, err := HashDocV1(oDoc)
			if err != nil {
				return TreeMergeResult{}, err
			}
			tHash, err := HashDocV1(tDoc)
			if err != nil {
				return TreeMergeResult{}, err
			}
			if oHash.DocTreeHash == tHash.DocTreeHash {
				cloned, rawMD, treeHash, err := renderAndCloneDoc(oDoc)
				if err != nil {
					return TreeMergeResult{}, err
				}
				mergedDocs[k] = cloned
				mergedRaw[k] = rawMD
				entries = append(entries, TreeEntry{DocKey: k, DocTreeHash: treeHash})
			} else {
				oMD, err := RenderDocument(oDoc)
				if err != nil {
					return TreeMergeResult{}, err
				}
				tMD, err := RenderDocument(tDoc)
				if err != nil {
					return TreeMergeResult{}, err
				}
				conflicts = append(conflicts, TreeConflict{
					DocKey: k,
					Kind:   ConflictDocAddAdd,
					Target: "doc:" + k,
					Base:   "",
					Ours:   string(oMD),
					Theirs: string(tMD),
				})
			}

		case inBase && !inOurs && !inTheirs:
			if _, err := HashDocV1(bDoc); err != nil {
				return TreeMergeResult{}, err
			}

		case inBase && inOurs && !inTheirs:
			bHash, err := HashDocV1(bDoc)
			if err != nil {
				return TreeMergeResult{}, err
			}
			oHash, err := HashDocV1(oDoc)
			if err != nil {
				return TreeMergeResult{}, err
			}
			if bHash.DocTreeHash != oHash.DocTreeHash {
				bMD, err := RenderDocument(bDoc)
				if err != nil {
					return TreeMergeResult{}, err
				}
				oMD, err := RenderDocument(oDoc)
				if err != nil {
					return TreeMergeResult{}, err
				}
				conflicts = append(conflicts, TreeConflict{
					DocKey: k,
					Kind:   ConflictDocDeleteModify,
					Target: "doc:" + k,
					Base:   string(bMD),
					Ours:   string(oMD),
					Theirs: "",
				})
			}

		case inBase && !inOurs && inTheirs:
			bHash, err := HashDocV1(bDoc)
			if err != nil {
				return TreeMergeResult{}, err
			}
			tHash, err := HashDocV1(tDoc)
			if err != nil {
				return TreeMergeResult{}, err
			}
			if bHash.DocTreeHash != tHash.DocTreeHash {
				bMD, err := RenderDocument(bDoc)
				if err != nil {
					return TreeMergeResult{}, err
				}
				tMD, err := RenderDocument(tDoc)
				if err != nil {
					return TreeMergeResult{}, err
				}
				conflicts = append(conflicts, TreeConflict{
					DocKey: k,
					Kind:   ConflictDocDeleteModify,
					Target: "doc:" + k,
					Base:   string(bMD),
					Ours:   "",
					Theirs: string(tMD),
				})
			}

		case inBase && inOurs && inTheirs:
			res, err := ThreeWayMerge(bDoc, oDoc, tDoc)
			if err != nil {
				return TreeMergeResult{}, err
			}
			if res.HasConflicts() {
				for _, c := range res.Conflicts {
					conflicts = append(conflicts, TreeConflict{
						DocKey: k,
						Kind:   c.Kind,
						Target: c.Target,
						Base:   c.Base,
						Ours:   c.Ours,
						Theirs: c.Theirs,
					})
				}
				continue
			}
			cloned, rawMD, treeHash, err := renderAndCloneDoc(res.Document)
			if err != nil {
				return TreeMergeResult{}, err
			}
			mergedDocs[k] = cloned
			mergedRaw[k] = rawMD
			entries = append(entries, TreeEntry{DocKey: k, DocTreeHash: treeHash})
		}
	}

	// Fusión 3-way de .lexdag/rules.yaml.
	hasBaseRules := baseRules != nil
	hasOursRules := oursRules != nil
	hasTheirsRules := theirsRules != nil

	baseRulesHash := ""
	if hasBaseRules {
		baseRulesHash = HashRulesV1(*baseRules)
	}
	oursRulesHash := ""
	if hasOursRules {
		oursRulesHash = HashRulesV1(*oursRules)
	}
	theirsRulesHash := ""
	if hasTheirsRules {
		theirsRulesHash = HashRulesV1(*theirsRules)
	}

	oRulesCh := hasBaseRules != hasOursRules || (hasBaseRules && hasOursRules && baseRulesHash != oursRulesHash)
	tRulesCh := hasBaseRules != hasTheirsRules || (hasBaseRules && hasTheirsRules && baseRulesHash != theirsRulesHash)

	var (
		mergedRules     *RuleSet
		mergedRulesYAML string
		mergedRulesHash string
		hasMergedRules  bool
	)

	switch {
	case oRulesCh && tRulesCh && (hasOursRules != hasTheirsRules || (hasOursRules && hasTheirsRules && oursRulesHash != theirsRulesHash)):
		bNorm, err := normalizeOrMarshalRules(baseRules, baseRulesYAML)
		if err != nil {
			return TreeMergeResult{}, err
		}
		oNorm, err := normalizeOrMarshalRules(oursRules, oursRulesYAML)
		if err != nil {
			return TreeMergeResult{}, err
		}
		tNorm, err := normalizeOrMarshalRules(theirsRules, theirsRulesYAML)
		if err != nil {
			return TreeMergeResult{}, err
		}
		conflicts = append(conflicts, TreeConflict{
			DocKey: "",
			Kind:   ConflictRules,
			Target: "rules:.lexdag/rules.yaml",
			Base:   bNorm,
			Ours:   oNorm,
			Theirs: tNorm,
		})
	case oRulesCh:
		if hasOursRules {
			mergedRules = cloneRuleSet(oursRules)
			var err error
			mergedRulesYAML, err = normalizeOrMarshalRules(mergedRules, oursRulesYAML)
			if err != nil {
				return TreeMergeResult{}, err
			}
			mergedRulesHash = oursRulesHash
			hasMergedRules = true
		}
	case tRulesCh:
		if hasTheirsRules {
			mergedRules = cloneRuleSet(theirsRules)
			var err error
			mergedRulesYAML, err = normalizeOrMarshalRules(mergedRules, theirsRulesYAML)
			if err != nil {
				return TreeMergeResult{}, err
			}
			mergedRulesHash = theirsRulesHash
			hasMergedRules = true
		}
	default:
		if hasBaseRules {
			mergedRules = cloneRuleSet(baseRules)
			var err error
			mergedRulesYAML, err = normalizeOrMarshalRules(mergedRules, baseRulesYAML)
			if err != nil {
				return TreeMergeResult{}, err
			}
			mergedRulesHash = baseRulesHash
			hasMergedRules = true
		}
	}

	if len(conflicts) > 0 {
		sortTreeConflicts(conflicts)
		if !preserveNonConflicting {
			return TreeMergeResult{
				Conflicts: conflicts,
			}, nil
		}
		return TreeMergeResult{
			Documents:   mergedDocs,
			RawMarkdown: mergedRaw,
			Rules:       mergedRules,
			RulesYAML:   mergedRulesYAML,
			HasRules:    hasMergedRules,
			Conflicts:   conflicts,
		}, nil
	}

	repoTreeHash, err := HashTreeV1(entries, mergedRulesHash)
	if err != nil {
		return TreeMergeResult{}, err
	}

	return TreeMergeResult{
		Documents:    mergedDocs,
		RawMarkdown:  mergedRaw,
		Rules:        mergedRules,
		RulesYAML:    mergedRulesYAML,
		HasRules:     hasMergedRules,
		RepoTreeHash: repoTreeHash,
	}, nil
}
