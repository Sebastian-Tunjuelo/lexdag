package rag

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"golang.org/x/text/unicode/norm"
)

const (
	FindingCodeContradiction = "RAG_CONTRADICTION"
	minExcerptMatchRunes     = 12
	maxMessageExplanation    = 500
)

// ValidationReport resume hallazgos validados, descartados como alucinación y deduplicados.
type ValidationReport struct {
	Validated             []pr.CheckFinding
	DiscardedHallucinated int
	DeduplicatedPairs     int
}

// NormalizeForExcerptMatch normaliza texto contractual y extractos LLM para verificación estricta en servidor:
// NFC, minúsculas, retiro de comillas envolventes y colapso de espacios/saltos de línea.
func NormalizeForExcerptMatch(s string) string {
	n := strings.ToLower(norm.NFC.String(s))
	n = trimOuterQuotesAndSpace(n)
	var sb strings.Builder
	sb.Grow(len(n))
	inSpace := false
	for _, r := range n {
		if unicode.IsSpace(r) {
			if !inSpace && sb.Len() > 0 {
				sb.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		sb.WriteRune(r)
		inSpace = false
	}
	return strings.TrimSpace(sb.String())
}

func trimOuterQuotesAndSpace(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		if unicode.IsSpace(r) {
			return true
		}
		switch r {
		case '"', '\'', '«', '»', '“', '”', '‘', '’':
			return true
		default:
			return false
		}
	})
}

type canonicalPairKey struct {
	docA string
	idA  string
	docB string
	idB  string
}

// ValidateAndNormalizeFindings valida cada hallazgo crudo del LLM contra el árbol post-merge,
// descartando IDs inexistentes, extractos alucinados y autorreferencias, deduplicando pares simétricos
// y forzando siempre severity = "warning" conforme a D-13.
func ValidateAndNormalizeFindings(mergedDocs map[string]*clause.Document, raw []ai.RawContradiction) ValidationReport {
	report := ValidationReport{
		Validated: []pr.CheckFinding{},
	}
	if len(raw) == 0 || len(mergedDocs) == 0 {
		report.DiscardedHallucinated = len(raw)
		return report
	}

	clauseTextNorm := make(map[string]string)
	for docKey, doc := range mergedDocs {
		if doc == nil {
			continue
		}
		for _, c := range doc.Clauses {
			full := strings.TrimSpace(c.NormalizedHeading) + " " + strings.TrimSpace(c.NormalizedBody)
			clauseTextNorm[clauseCompositeKey(docKey, c.ID)] = NormalizeForExcerptMatch(full)
		}
	}

	seen := make(map[canonicalPairKey]bool)
	for _, item := range raw {
		srcDoc := strings.TrimSpace(item.SourceDocKey)
		srcID := strings.TrimSpace(item.SourceClauseID)
		relDoc := strings.TrimSpace(item.RelatedDocKey)
		relID := strings.TrimSpace(item.RelatedClauseID)

		if srcDoc == "" || srcID == "" || relDoc == "" || relID == "" {
			report.DiscardedHallucinated++
			continue
		}
		if srcDoc == relDoc && srcID == relID {
			report.DiscardedHallucinated++
			continue
		}

		srcFull, okSrc := clauseTextNorm[clauseCompositeKey(srcDoc, srcID)]
		relFull, okRel := clauseTextNorm[clauseCompositeKey(relDoc, relID)]
		if !okSrc || !okRel {
			report.DiscardedHallucinated++
			continue
		}

		srcExcerpt := strings.TrimSpace(item.SourceExcerpt)
		relExcerpt := strings.TrimSpace(item.RelatedExcerpt)
		if !isValidExcerpt(srcFull, srcExcerpt) || !isValidExcerpt(relFull, relExcerpt) {
			report.DiscardedHallucinated++
			continue
		}

		// Canonicación del par para colapsar duplicados simétricos (A,B) == (B,A).
		docA, idA, exA := srcDoc, srcID, srcExcerpt
		docB, idB, exB := relDoc, relID, relExcerpt
		if docB < docA || (docB == docA && idB < idA) {
			docA, docB = docB, docA
			idA, idB = idB, idA
			exA, exB = exB, exA
		}

		pk := canonicalPairKey{docA: docA, idA: idA, docB: docB, idB: idB}
		if seen[pk] {
			report.DeduplicatedPairs++
			continue
		}
		seen[pk] = true

		explanation := truncateRunes(strings.TrimSpace(item.Explanation), maxMessageExplanation)
		if explanation == "" {
			explanation = "incompatibilidad detectada entre las disposiciones citadas"
		}
		msg := fmt.Sprintf("Posible contradicción entre %s#%s y %s#%s: %s", docA, idA, docB, idB, explanation)

		report.Validated = append(report.Validated, pr.CheckFinding{
			Code:            FindingCodeContradiction,
			Severity:        "warning", // D-13: severidad forzada; nunca "critical" automático
			DocKey:          docA,
			ClauseID:        idA,
			RelatedDocKey:   docB,
			RelatedClauseID: idB,
			SourceExcerpt:   exA,
			RelatedExcerpt:  exB,
			Message:         msg,
		})
	}

	sort.Slice(report.Validated, func(i, j int) bool {
		a, b := report.Validated[i], report.Validated[j]
		if a.DocKey != b.DocKey {
			return a.DocKey < b.DocKey
		}
		if a.ClauseID != b.ClauseID {
			return a.ClauseID < b.ClauseID
		}
		if a.RelatedDocKey != b.RelatedDocKey {
			return a.RelatedDocKey < b.RelatedDocKey
		}
		return a.RelatedClauseID < b.RelatedClauseID
	})

	return report
}

func isValidExcerpt(normClauseText, rawExcerpt string) bool {
	normExcerpt := NormalizeForExcerptMatch(rawExcerpt)
	if normExcerpt == "" || normClauseText == "" {
		return false
	}
	if len([]rune(normExcerpt)) < minExcerptMatchRunes {
		return normExcerpt == normClauseText
	}
	return strings.Contains(normClauseText, normExcerpt)
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return string(r[:max])
	}
	return string(r[:max-1]) + "…"
}
