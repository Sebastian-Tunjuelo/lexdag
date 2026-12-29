package repo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
)

const (
	preambleClauseID    = "preambulo"
	defaultBlameLimit   = 50
	maxBlameLimit       = 100
	blameModeDocument   = "document"
	blameModeClause     = "clause"
	blameEventAdded     = "added"
	blameEventModified  = "modified"
	blameEventMoved     = "moved"
	blameEventLevelChg  = "level_changed"
	blameEventRemoved   = "removed"
)

// BlameFilter controla el modo y límite del cálculo de atribución/historial de un documento.
type BlameFilter struct {
	ClauseID string // vacío = resumen del documento; "preambulo" o clause_id = historial de cláusula
	Limit    int    // 1..100 (por defecto 50 en modo historial)
}

// ClauseBlameEntry describe la atribución más reciente o un evento histórico de una cláusula o preámbulo.
type ClauseBlameEntry struct {
	ClauseID          string    `json:"clause_id"` // "preambulo" o ID de cláusula
	RawHeading        string    `json:"raw_heading,omitempty"`
	Level             int       `json:"level,omitempty"`
	ParentID          string    `json:"parent_id,omitempty"`
	Position          int       `json:"position,omitempty"`
	ClauseHash        string    `json:"clause_hash"` // preamble_hash cuando ClauseID == "preambulo"
	Event             string    `json:"event"`       // "added" | "modified" | "moved" | "level_changed" | "removed"
	CommitHash        string    `json:"commit_hash"`
	AuthorID          uuid.UUID `json:"author_id"`
	AuthoredAtRFC3339 string    `json:"authored_at_rfc3339"`
	ServerReceivedAt  time.Time `json:"server_received_at"`
	Message           string    `json:"message"`
	SignerType        string    `json:"signer_type"`
	SignerKeyID       string    `json:"signer_key_id"`
}

// DocumentBlameReport contiene el resultado de atribución por cláusula o historial estructural.
type DocumentBlameReport struct {
	RepoID         uuid.UUID          `json:"repo_id"`
	Branch         string             `json:"branch"`
	HeadCommitHash string             `json:"head_commit_hash"`
	DocKey         string             `json:"doc_key"`
	Mode           string             `json:"mode"` // "document" | "clause"
	ClauseID       string             `json:"clause_id,omitempty"`
	Entries        []ClauseBlameEntry `json:"entries"`
}

type decodedBlameDoc struct {
	preambleHash string
	clauses      []ClauseSnapshot
	clauseByID   map[string]ClauseSnapshot
}

type blameTargetState struct {
	exists     bool
	hash       string
	rawHeading string
	level      int
	parentID   string
	position   int
}

func signerKeyIDFromMeta(m db.ListCommitsMetaByRepoRow) string {
	if m.SignerType == "user" && m.UserKeyID != nil {
		return *m.UserKeyID
	}
	if m.ServerKeyID != nil {
		return *m.ServerKeyID
	}
	return ""
}

func commitComesBefore(a, b db.ListCommitsMetaByRepoRow) bool {
	ta := a.ServerReceivedAt.Time
	tb := b.ServerReceivedAt.Time
	if !ta.Equal(tb) {
		return ta.After(tb)
	}
	return a.CommitHash < b.CommitHash
}

func collectReachableAncestors(headHash string, metaByHash map[string]db.ListCommitsMetaByRepoRow) ([]string, error) {
	const (
		unvisited uint8 = 0
		visiting  uint8 = 1
		visited   uint8 = 2
	)
	if _, ok := metaByHash[headHash]; !ok {
		return nil, newError(http.StatusUnprocessableEntity, dag.ErrCodeInvalidCommitGraph, "confirmación HEAD ausente en el grafo del repositorio")
	}

	type frame struct {
		hash    string
		parents []string
		nextIdx int
	}

	colors := make(map[string]uint8)
	reachable := make([]string, 0)

	colors[headHash] = visiting
	reachable = append(reachable, headHash)
	stack := []frame{{hash: headHash, parents: metaByHash[headHash].ParentHashes}}

	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.nextIdx >= len(top.parents) {
			colors[top.hash] = visited
			stack = stack[:len(stack)-1]
			continue
		}
		p := top.parents[top.nextIdx]
		top.nextIdx++
		switch colors[p] {
		case visiting:
			return nil, newError(http.StatusUnprocessableEntity, dag.ErrCodeInvalidCommitGraph, fmt.Sprintf("ciclo detectado en el grafo de confirmaciones (%s -> %s)", top.hash, p))
		case visited:
			continue
		default:
			pMeta, ok := metaByHash[p]
			if !ok {
				return nil, newError(http.StatusUnprocessableEntity, dag.ErrCodeInvalidCommitGraph, fmt.Sprintf("confirmación padre ausente en el grafo: %s", p))
			}
			colors[p] = visiting
			reachable = append(reachable, p)
			stack = append(stack, frame{hash: p, parents: pMeta.ParentHashes})
		}
	}
	return reachable, nil
}

func targetStateInDoc(doc *decodedBlameDoc, clauseID string) blameTargetState {
	if doc == nil {
		return blameTargetState{}
	}
	if clauseID == preambleClauseID {
		if doc.preambleHash == "" {
			return blameTargetState{}
		}
		return blameTargetState{
			exists: true,
			hash:   doc.preambleHash,
		}
	}
	c, ok := doc.clauseByID[clauseID]
	if !ok {
		return blameTargetState{}
	}
	return blameTargetState{
		exists:     true,
		hash:       c.ClauseHash,
		rawHeading: c.RawHeading,
		level:      c.Level,
		parentID:   c.ParentID,
		position:   c.Position,
	}
}

func statesEqualForHistory(a, b blameTargetState, isPreamble bool) bool {
	if a.exists != b.exists {
		return false
	}
	if !a.exists {
		return true
	}
	if a.hash != b.hash {
		return false
	}
	if isPreamble {
		return true
	}
	return a.level == b.level && a.parentID == b.parentID && a.position == b.position
}

func classifyTransition(prev, cur blameTargetState, isPreamble bool) (string, bool) {
	if !prev.exists && cur.exists {
		return blameEventAdded, true
	}
	if prev.exists && !cur.exists {
		return blameEventRemoved, true
	}
	if !prev.exists && !cur.exists {
		return "", false
	}
	if cur.hash != prev.hash {
		return blameEventModified, true
	}
	if isPreamble {
		return "", false
	}
	if cur.level != prev.level {
		return blameEventLevelChg, true
	}
	if cur.parentID != prev.parentID || cur.position != prev.position {
		return blameEventMoved, true
	}
	return "", false
}

func makeBlameEntry(clauseID, event string, state blameTargetState, meta db.ListCommitsMetaByRepoRow) ClauseBlameEntry {
	entry := ClauseBlameEntry{
		ClauseID:          clauseID,
		ClauseHash:        state.hash,
		Event:             event,
		CommitHash:        meta.CommitHash,
		AuthorID:          meta.AuthorID,
		AuthoredAtRFC3339: meta.AuthoredAtRfc3339,
		ServerReceivedAt:  meta.ServerReceivedAt.Time.UTC(),
		Message:           meta.Message,
		SignerType:        meta.SignerType,
		SignerKeyID:       signerKeyIDFromMeta(meta),
	}
	if event != blameEventRemoved && clauseID != preambleClauseID {
		entry.RawHeading = state.rawHeading
		entry.Level = state.level
		entry.ParentID = state.parentID
		entry.Position = state.position
	}
	if event == blameEventRemoved {
		entry.ClauseHash = ""
	}
	return entry
}

// GetDocumentBlame calcula la atribución más reciente por cláusula (o el historial estructural
// de una cláusula/#preambulo) sobre la rama indicada, ignorando renumeraciones ordinales puras.
func (s *Service) GetDocumentBlame(
	ctx context.Context,
	orgCtx auth.OrgContext,
	repoID uuid.UUID,
	branch, docKey string,
	filter BlameFilter,
) (DocumentBlameReport, error) {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return DocumentBlameReport{}, errNotFound("rama no encontrada")
	}
	docKey = strings.TrimSpace(docKey)
	if !docKeyRe.MatchString(docKey) {
		return DocumentBlameReport{}, errNotFound("documento no encontrado")
	}

	limit := filter.Limit
	if limit == 0 {
		limit = defaultBlameLimit
	}
	if limit < 1 || limit > maxBlameLimit {
		return DocumentBlameReport{}, errValidation(fmt.Sprintf("limit debe estar entre 1 y %d", maxBlameLimit))
	}

	clauseID := strings.TrimPrefix(strings.TrimSpace(filter.ClauseID), "#")
	if clauseID != "" && clauseID != preambleClauseID && !docKeyRe.MatchString(clauseID) {
		return DocumentBlameReport{}, errValidation(fmt.Sprintf("clause_id inválido: %q", filter.ClauseID))
	}

	var (
		br       db.Branch
		metaRows []db.ListCommitsMetaByRepoRow
		docRows  []db.ListCommitDocumentsByDocKeyRow
	)

	// Transacción de solo lectura mínima: sin json.Unmarshal ni cálculo de blame con TX abierta.
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		var txErr error
		br, txErr = q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           branch,
		})
		if txErr != nil {
			return postgres.MapError(txErr)
		}

		metaRows, txErr = q.ListCommitsMetaByRepo(ctx, db.ListCommitsMetaByRepoParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
		})
		if txErr != nil {
			return txErr
		}

		docRows, txErr = q.ListCommitDocumentsByDocKey(ctx, db.ListCommitDocumentsByDocKeyParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			DocKey:         docKey,
		})
		return txErr
	})
	if err != nil {
		return DocumentBlameReport{}, err
	}

	metaByHash := make(map[string]db.ListCommitsMetaByRepoRow, len(metaRows))
	for _, m := range metaRows {
		metaByHash[m.CommitHash] = m
	}

	reachable, graphErr := collectReachableAncestors(br.HeadCommitHash, metaByHash)
	if graphErr != nil {
		return DocumentBlameReport{}, graphErr
	}
	reachableSet := make(map[string]struct{}, len(reachable))
	for _, h := range reachable {
		reachableSet[h] = struct{}{}
	}

	docsByCommit := make(map[string]*decodedBlameDoc, len(docRows))
	for _, dr := range docRows {
		if _, ok := reachableSet[dr.CommitHash]; !ok {
			continue
		}
		var clauses []ClauseSnapshot
		if err := json.Unmarshal(dr.ClausesJson, &clauses); err != nil {
			return DocumentBlameReport{}, fmt.Errorf("repo: error al decodificar clauses_json para blame: %w", err)
		}
		byID := make(map[string]ClauseSnapshot, len(clauses))
		for _, c := range clauses {
			byID[c.ID] = c
		}
		docsByCommit[dr.CommitHash] = &decodedBlameDoc{
			preambleHash: dr.PreambleHash,
			clauses:      clauses,
			clauseByID:   byID,
		}
	}

	if clauseID == "" {
		headDoc, ok := docsByCommit[br.HeadCommitHash]
		if !ok {
			return DocumentBlameReport{}, errNotFound("documento no encontrado en HEAD de la rama")
		}

		entries := make([]ClauseBlameEntry, 0, len(headDoc.clauses)+1)
		computeOrigin := func(targetID string, headState blameTargetState) ClauseBlameEntry {
			visited := map[string]bool{br.HeadCommitHash: true}
			queue := []string{br.HeadCommitHash}
			var candidates []db.ListCommitsMetaByRepoRow

			for len(queue) > 0 {
				u := queue[0]
				queue = queue[1:]
				uMeta := metaByHash[u]

				hasSameHashParent := false
				for _, p := range uMeta.ParentHashes {
					pState := targetStateInDoc(docsByCommit[p], targetID)
					if pState.exists && pState.hash == headState.hash {
						hasSameHashParent = true
						if !visited[p] {
							visited[p] = true
							queue = append(queue, p)
						}
					}
				}
				if !hasSameHashParent {
					candidates = append(candidates, uMeta)
				}
			}

			sort.Slice(candidates, func(i, j int) bool {
				return commitComesBefore(candidates[i], candidates[j])
			})
			origin := candidates[0]

			event := blameEventAdded
			for _, p := range origin.ParentHashes {
				if targetStateInDoc(docsByCommit[p], targetID).exists {
					event = blameEventModified
					break
				}
			}
			return makeBlameEntry(targetID, event, headState, origin)
		}

		if headDoc.preambleHash != "" {
			entries = append(entries, computeOrigin(preambleClauseID, blameTargetState{
				exists: true,
				hash:   headDoc.preambleHash,
			}))
		}
		for _, c := range headDoc.clauses {
			entries = append(entries, computeOrigin(c.ID, blameTargetState{
				exists:     true,
				hash:       c.ClauseHash,
				rawHeading: c.RawHeading,
				level:      c.Level,
				parentID:   c.ParentID,
				position:   c.Position,
			}))
		}

		return DocumentBlameReport{
			RepoID:         repoID,
			Branch:         br.Name,
			HeadCommitHash: br.HeadCommitHash,
			DocKey:         docKey,
			Mode:           blameModeDocument,
			Entries:        entries,
		}, nil
	}

	if len(docsByCommit) == 0 {
		return DocumentBlameReport{}, errNotFound("documento no encontrado en el historial de la rama")
	}

	isPreamble := clauseID == preambleClauseID
	everExisted := false
	for _, h := range reachable {
		if targetStateInDoc(docsByCommit[h], clauseID).exists {
			everExisted = true
			break
		}
	}
	if !everExisted {
		return DocumentBlameReport{}, errNotFound("cláusula o preámbulo no encontrado en el historial del documento")
	}

	ordered := make([]db.ListCommitsMetaByRepoRow, 0, len(reachable))
	for _, h := range reachable {
		ordered = append(ordered, metaByHash[h])
	}
	sort.Slice(ordered, func(i, j int) bool {
		return commitComesBefore(ordered[i], ordered[j])
	})

	entries := make([]ClauseBlameEntry, 0, limit)
	for _, m := range ordered {
		if len(entries) >= limit {
			break
		}
		cur := targetStateInDoc(docsByCommit[m.CommitHash], clauseID)
		switch len(m.ParentHashes) {
		case 0:
			if cur.exists {
				entries = append(entries, makeBlameEntry(clauseID, blameEventAdded, cur, m))
			}
		case 1:
			prev := targetStateInDoc(docsByCommit[m.ParentHashes[0]], clauseID)
			if event, changed := classifyTransition(prev, cur, isPreamble); changed {
				entries = append(entries, makeBlameEntry(clauseID, event, cur, m))
			}
		default:
			inherited := false
			for _, p := range m.ParentHashes {
				pState := targetStateInDoc(docsByCommit[p], clauseID)
				if statesEqualForHistory(pState, cur, isPreamble) {
					inherited = true
					break
				}
			}
			if inherited {
				continue
			}
			prev := targetStateInDoc(docsByCommit[m.ParentHashes[0]], clauseID)
			if event, changed := classifyTransition(prev, cur, isPreamble); changed {
				entries = append(entries, makeBlameEntry(clauseID, event, cur, m))
			}
		}
	}

	return DocumentBlameReport{
		RepoID:         repoID,
		Branch:         br.Name,
		HeadCommitHash: br.HeadCommitHash,
		DocKey:         docKey,
		Mode:           blameModeClause,
		ClauseID:       clauseID,
		Entries:        entries,
	}, nil
}
