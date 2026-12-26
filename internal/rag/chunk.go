package rag

import (
	"sort"
	"strings"
	"unicode"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
)

const (
	DefaultMaxChunkRunes     = 1600
	DefaultChunkOverlapRunes = 200
)

// ClauseChunk representa un fragmento determinístico indexable de una cláusula canónica.
type ClauseChunk struct {
	DocKey     string
	ClauseID   string
	ClauseHash string
	Heading    string
	ChunkIndex int32
	ChunkText  string
}

type clauseRef struct {
	DocKey   string
	ClauseID string
	Heading  string
}

// ChunkClause segmenta una cláusula de forma determinística respetando límites de párrafo/espacio
// y preservando el encabezado normalizado en cada fragmento.
func ChunkClause(docKey string, c clause.Clause, clauseHash string) []ClauseChunk {
	heading := strings.TrimSpace(c.NormalizedHeading)
	body := strings.TrimSpace(c.NormalizedBody)

	if body == "" {
		return []ClauseChunk{{
			DocKey:     docKey,
			ClauseID:   c.ID,
			ClauseHash: clauseHash,
			Heading:    heading,
			ChunkIndex: 0,
			ChunkText:  heading,
		}}
	}

	prefix := ""
	if heading != "" {
		prefix = heading + "\n\n"
	}
	fullText := prefix + body
	if len([]rune(fullText)) <= DefaultMaxChunkRunes {
		return []ClauseChunk{{
			DocKey:     docKey,
			ClauseID:   c.ID,
			ClauseHash: clauseHash,
			Heading:    heading,
			ChunkIndex: 0,
			ChunkText:  fullText,
		}}
	}

	prefixLen := len([]rune(prefix))
	maxBodyRunes := DefaultMaxChunkRunes - prefixLen
	if maxBodyRunes < 1 {
		// Defensa ante encabezados extremos mayores que DefaultMaxChunkRunes.
		maxBodyRunes = DefaultChunkOverlapRunes + 1
	}

	overlap := DefaultChunkOverlapRunes
	if overlap >= maxBodyRunes {
		overlap = maxBodyRunes / 4
		if overlap < 0 {
			overlap = 0
		}
	}

	bodyRunes := []rune(body)
	var chunks []ClauseChunk
	start := 0
	var idx int32

	for start < len(bodyRunes) {
		end := start + maxBodyRunes
		if end >= len(bodyRunes) {
			frag := strings.TrimSpace(string(bodyRunes[start:]))
			if frag != "" {
				chunks = append(chunks, ClauseChunk{
					DocKey:     docKey,
					ClauseID:   c.ID,
					ClauseHash: clauseHash,
					Heading:    heading,
					ChunkIndex: idx,
					ChunkText:  prefix + frag,
				})
			}
			break
		}

		cut := findChunkBreak(bodyRunes, start, end)
		frag := strings.TrimSpace(string(bodyRunes[start:cut]))
		if frag != "" {
			chunks = append(chunks, ClauseChunk{
				DocKey:     docKey,
				ClauseID:   c.ID,
				ClauseHash: clauseHash,
				Heading:    heading,
				ChunkIndex: idx,
				ChunkText:  prefix + frag,
			})
			idx++
		}

		nextStart := cut - overlap
		if nextStart <= start {
			nextStart = cut
		}
		if nextStart <= start {
			nextStart = start + 1
		}
		// Evita comenzar el siguiente chunk justo en espacios sueltos si queda dentro del rango.
		for nextStart < len(bodyRunes) && unicode.IsSpace(bodyRunes[nextStart]) && nextStart < cut {
			nextStart++
		}
		start = nextStart
	}

	if len(chunks) == 0 {
		return []ClauseChunk{{
			DocKey:     docKey,
			ClauseID:   c.ID,
			ClauseHash: clauseHash,
			Heading:    heading,
			ChunkIndex: 0,
			ChunkText:  prefix + strings.TrimSpace(body),
		}}
	}
	return chunks
}

func findChunkBreak(r []rune, start, end int) int {
	minCut := start + (end-start)/3
	// 1. Preferir corte en frontera de párrafo ("\n\n").
	for i := end - 1; i > minCut; i-- {
		if r[i] == '\n' && r[i-1] == '\n' {
			return i - 1
		}
	}
	// 2. Respaldo: último espacio dentro de la ventana.
	for i := end - 1; i > minCut; i-- {
		if unicode.IsSpace(r[i]) {
			return i
		}
	}
	// 3. Corte duro determinístico si no hay espacios.
	return end
}

type snapshotIndexData struct {
	chunks       []ClauseChunk
	hashToRefs   map[string][]clauseRef
	activeHashes []string
	firstChunk   map[string]string // docKey+"\x00"+clauseID -> ChunkText de chunk_index=0
}

func buildSnapshotIndexData(docs map[string]*clause.Document) snapshotIndexData {
	data := snapshotIndexData{
		hashToRefs: make(map[string][]clauseRef),
		firstChunk: make(map[string]string),
	}
	docKeys := make([]string, 0, len(docs))
	for k := range docs {
		docKeys = append(docKeys, k)
	}
	sort.Strings(docKeys)

	hashSeen := make(map[string]bool)
	for _, docKey := range docKeys {
		doc := docs[docKey]
		if doc == nil {
			continue
		}
		for _, c := range doc.Clauses {
			hash := dag.HashClauseV1(c.ID, c.NormalizedHeading, c.NormalizedBody)
			chunks := ChunkClause(docKey, c, hash)
			data.chunks = append(data.chunks, chunks...)
			if len(chunks) > 0 {
				data.firstChunk[clauseCompositeKey(docKey, c.ID)] = chunks[0].ChunkText
			}
			data.hashToRefs[hash] = append(data.hashToRefs[hash], clauseRef{
				DocKey:   docKey,
				ClauseID: c.ID,
				Heading:  strings.TrimSpace(c.NormalizedHeading),
			})
			if !hashSeen[hash] {
				hashSeen[hash] = true
				data.activeHashes = append(data.activeHashes, hash)
			}
		}
	}
	sort.Strings(data.activeHashes)
	for h, refs := range data.hashToRefs {
		sort.Slice(refs, func(i, j int) bool {
			if refs[i].DocKey != refs[j].DocKey {
				return refs[i].DocKey < refs[j].DocKey
			}
			return refs[i].ClauseID < refs[j].ClauseID
		})
		data.hashToRefs[h] = refs
	}
	return data
}

func clauseCompositeKey(docKey, clauseID string) string {
	return docKey + "\x00" + clauseID
}
