package dag

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"sort"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
)

// DocHashResult agrupa los hashes canónicos derivados de un documento individual.
type DocHashResult struct {
	DocTreeHash  string
	PreambleHash string
	ClauseHashes map[string]string
	Terms        map[string]CanonicalTerm
}

// TreeEntry representa una entrada (doc_key, doc_tree_hash) en el árbol del repositorio.
type TreeEntry struct {
	DocKey      string
	DocTreeHash string
}

// CommitPayload representa el contenido canónico firmable de una confirmación.
type CommitPayload struct {
	Version             string   // "v1"
	RepoTreeHash        string
	ParentHashes        []string
	AuthorID            string // UUID opaco (sin PII)
	TimestampRFC3339UTC string // RFC 3339 UTC con sufijo Z
	Message             string
	GateAttestationHash string // vacío fuera de commits de fusión
}

func writeUint64(h hash.Hash, v uint64) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], v)
	_, _ = h.Write(buf[:])
}

func writeNonNegInt(h hash.Hash, v int) {
	if v < 0 {
		writeUint64(h, 0)
		return
	}
	writeUint64(h, uint64(v))
}

func writeBytes(h hash.Hash, b []byte) {
	writeUint64(h, uint64(len(b)))
	_, _ = h.Write(b)
}

func writeField(h hash.Hash, s string) {
	writeBytes(h, []byte(s))
}

// HashPreambleV1 calcula el SHA-256 canónico del preámbulo con separación de dominio.
func HashPreambleV1(preamble string) string {
	h := sha256.New()
	writeField(h, "lexdag-preamble-v1")
	writeField(h, preamble)
	return hex.EncodeToString(h.Sum(nil))
}

// HashClauseV1 calcula el SHA-256 canónico de una cláusula excluyendo ordinales estructurales.
func HashClauseV1(clauseID, normalizedHeading, normalizedBody string) string {
	h := sha256.New()
	writeField(h, "lexdag-clause-v1")
	writeField(h, clauseID)
	writeField(h, normalizedHeading)
	writeField(h, normalizedBody)
	return hex.EncodeToString(h.Sum(nil))
}

// HashDocV1 calcula el árbol de hashes canónico v1 de un documento (incluyendo level y terms exactos).
func HashDocV1(doc *clause.Document) (DocHashResult, error) {
	if doc == nil {
		return DocHashResult{}, newDomainError(ErrCodeInvalidDocKey, "documento nulo", nil)
	}
	if !validIDRe.MatchString(doc.Meta.DocKey) {
		return DocHashResult{}, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("doc_key inválido %q", doc.Meta.DocKey), nil)
	}

	terms, err := NormalizeTerms(doc.Meta.Terms)
	if err != nil {
		return DocHashResult{}, err
	}

	preambleHash := ""
	if doc.Preamble != "" {
		preambleHash = HashPreambleV1(doc.Preamble)
	}

	clauseHashes := make(map[string]string, len(doc.Clauses))
	for _, c := range doc.Clauses {
		if c.ID == "" {
			return DocHashResult{}, newDomainError(ErrCodeInvalidDocKey, "clause_id vacío", nil)
		}
		if _, dup := clauseHashes[c.ID]; dup {
			return DocHashResult{}, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("clause_id duplicado %q", c.ID), nil)
		}
		if c.Level < 0 {
			return DocHashResult{}, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("cláusula %q tiene level negativo %d", c.ID, c.Level), nil)
		}
		if c.Position < 0 {
			return DocHashResult{}, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("cláusula %q tiene position negativa %d", c.ID, c.Position), nil)
		}
		clauseHashes[c.ID] = HashClauseV1(c.ID, c.NormalizedHeading, c.NormalizedBody)
	}

	h := sha256.New()
	writeField(h, "lexdag-doc-v1")
	writeField(h, doc.Meta.DocKey)
	writeField(h, doc.Meta.Title)
	writeField(h, doc.Meta.DocType)

	termKeys := make([]string, 0, len(terms))
	for k := range terms {
		termKeys = append(termKeys, k)
	}
	sort.Strings(termKeys)

	writeNonNegInt(h, len(termKeys))
	for _, k := range termKeys {
		t := terms[k]
		writeField(h, k)
		writeField(h, string(t.Dimension))
		writeField(h, t.Currency)
		writeField(h, t.CanonicalUnit)
		writeField(h, t.CanonicalValue)
	}

	writeField(h, preambleHash)

	writeNonNegInt(h, len(doc.Clauses))
	for _, c := range doc.Clauses {
		writeNonNegInt(h, c.Level)
		writeNonNegInt(h, c.Position)
		writeField(h, c.ParentID)
		writeField(h, clauseHashes[c.ID])
	}

	return DocHashResult{
		DocTreeHash:  hex.EncodeToString(h.Sum(nil)),
		PreambleHash: preambleHash,
		ClauseHashes: clauseHashes,
		Terms:        terms,
	}, nil
}

// HashTreeV1 calcula el hash canónico v1 del repositorio ordenando entradas por doc_key sin mutar la entrada.
func HashTreeV1(entries []TreeEntry, rulesHash string) (string, error) {
	sorted := make([]TreeEntry, len(entries))
	copy(sorted, entries)
	for _, e := range sorted {
		if !validIDRe.MatchString(e.DocKey) {
			return "", newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("doc_key inválido en árbol %q", e.DocKey), nil)
		}
	}
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].DocKey < sorted[j].DocKey
	})

	for i := 1; i < len(sorted); i++ {
		if sorted[i].DocKey == sorted[i-1].DocKey {
			return "", newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("doc_key duplicado en árbol %q", sorted[i].DocKey), nil)
		}
	}

	h := sha256.New()
	writeField(h, "lexdag-tree-v1")
	writeNonNegInt(h, len(sorted))
	for _, e := range sorted {
		writeField(h, e.DocKey)
		writeField(h, e.DocTreeHash)
	}
	writeField(h, rulesHash)
	return hex.EncodeToString(h.Sum(nil)), nil
}

func isValidRFC3339UTC(ts string) bool {
	if ts == "" || ts != strings.TrimSpace(ts) {
		return false
	}
	if !strings.Contains(ts, "T") || !strings.HasSuffix(ts, "Z") {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, ts)
	return err == nil
}

// HashCommitV1 calcula el hash canónico v1 de un CommitPayload ordenando padres sin mutar el slice de entrada.
func HashCommitV1(payload CommitPayload) (string, error) {
	if payload.Version != HashVersionV1 {
		return "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("versión de confirmación no soportada %q", payload.Version), nil)
	}
	if !isValidRFC3339UTC(payload.TimestampRFC3339UTC) {
		return "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("timestamp no está en formato RFC 3339 UTC ('Z'): %q", payload.TimestampRFC3339UTC), nil)
	}

	parents := make([]string, len(payload.ParentHashes))
	copy(parents, payload.ParentHashes)
	sort.Strings(parents)
	for i, p := range parents {
		if p == "" {
			return "", newDomainError(ErrCodeInvalidSignature, "parent_hash vacío no permitido", nil)
		}
		if i > 0 && p == parents[i-1] {
			return "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("parent_hash duplicado %q", p), nil)
		}
	}

	h := sha256.New()
	writeField(h, "lexdag-commit-v1")
	writeField(h, payload.RepoTreeHash)
	writeNonNegInt(h, len(parents))
	for _, p := range parents {
		writeField(h, p)
	}
	writeField(h, payload.AuthorID)
	writeField(h, payload.TimestampRFC3339UTC)
	writeField(h, payload.Message)
	writeField(h, payload.GateAttestationHash)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HashCommit despacha el cálculo de hash según la versión del payload (soporte permanente v*).
func HashCommit(payload CommitPayload) (string, error) {
	switch payload.Version {
	case HashVersionV1:
		return HashCommitV1(payload)
	default:
		return "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("versión de confirmación no soportada %q", payload.Version), nil)
	}
}
