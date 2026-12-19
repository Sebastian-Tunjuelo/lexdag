// AVISO: Prototipo desechable de Fase 0 (NO copiar a internal/domain/ sin revisar ADR-0001 y SPEC-03).
// Partes superadas por diseño vigente:
//   - HashDocV1 debe incluir `level` junto a `(position, parent_clause_id, clause_hash)` y usar unidades exactas en terms.
package spike

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
)

func writeField(h hash.Hash, s string) {
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(s)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write([]byte(s))
}

func writeInt(h hash.Hash, v int) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(v))
	_, _ = h.Write(buf[:])
}

// HashPreambleV1 hashes the canonical preamble text with domain separation.
func HashPreambleV1(preamble string) string {
	h := sha256.New()
	writeField(h, "lexdag-preamble-v1")
	writeField(h, preamble)
	return hex.EncodeToString(h.Sum(nil))
}

// HashClauseV1 computes the canonical clause hash with length-prefixed domain separation.
// Ordinal section numbering is intentionally excluded from normalizedHeading so moving
// "## 4. Title" to "## 7. Title" preserves clause identity and hash.
func HashClauseV1(id, normalizedHeading, normalizedBody string) string {
	h := sha256.New()
	writeField(h, "lexdag-clause-v1")
	writeField(h, id)
	writeField(h, normalizedHeading)
	writeField(h, normalizedBody)
	return hex.EncodeToString(h.Sum(nil))
}

// HashDocV1 computes the canonical document tree hash.
func HashDocV1(doc *Document) string {
	h := sha256.New()
	writeField(h, "lexdag-doc-v1")
	writeField(h, doc.Meta.DocKey)
	writeField(h, doc.Meta.Title)
	writeField(h, doc.Meta.DocType)

	terms := CanonicalTerms(doc.Meta.Terms)
	writeInt(h, len(terms))
	for _, kv := range terms {
		writeField(h, kv[0])
		writeField(h, kv[1])
	}

	writeField(h, doc.PreambleHash)

	writeInt(h, len(doc.Clauses))
	for _, c := range doc.Clauses {
		writeInt(h, c.Position)
		writeField(h, c.ParentID)
		writeField(h, c.ClauseHash)
	}
	return hex.EncodeToString(h.Sum(nil))
}
