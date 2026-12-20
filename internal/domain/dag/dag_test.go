package dag

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
)

func assertDomainErrCode(t *testing.T, err error, wantCode string) {
	t.Helper()
	if err == nil {
		t.Fatalf("se esperaba error con código %q, pero err fue nil", wantCode)
	}
	if !errors.Is(err, &DomainError{Code: wantCode}) {
		t.Fatalf("se esperaba código %q, obtenido: %v", wantCode, err)
	}
}

func TestRF1_ParseTermAndCompareTerms(t *testing.T) {
	t.Run("RF-1: ParseTerm y CompareTerms normalizan unidades exactas y rechazan incompatibles o invalidas", func(t *testing.T) {
		// Equivalencias exactas.
		eqCases := []struct {
			name string
			a, b clause.RawTerm
			unit string
			val  string
			dim  TermDimension
			cur  string
		}{
			{
				name: "24 hours == 1 days",
				a:    clause.RawTerm{Value: "24", Unit: "hours"},
				b:    clause.RawTerm{Value: "1", Unit: "days"},
				unit: "seconds", val: "86400", dim: DimDurationExact,
			},
			{
				name: "60 seconds == 1 minute",
				a:    clause.RawTerm{Value: "60", Unit: "seconds"},
				b:    clause.RawTerm{Value: "1", Unit: "minute"},
				unit: "seconds", val: "60", dim: DimDurationExact,
			},
			{
				name: "1 years == 12 months",
				a:    clause.RawTerm{Value: "1", Unit: "years"},
				b:    clause.RawTerm{Value: "12", Unit: "months"},
				unit: "months", val: "12", dim: DimDurationCalendar,
			},
			{
				name: "99.9 == 99.90 percent",
				a:    clause.RawTerm{Value: "99.9", Unit: "percent"},
				b:    clause.RawTerm{Value: "99.90", Unit: "PERCENT"},
				unit: "percent", val: "99.9", dim: DimPercent,
			},
			{
				name: "100.5 == 100.50 USD",
				a:    clause.RawTerm{Value: "100.5", Unit: "USD"},
				b:    clause.RawTerm{Value: "100.50", Unit: "usd"},
				unit: "USD:minor", val: "10050", dim: DimMoney, cur: "USD",
			},
			{
				name: "1500 JPY sin decimales",
				a:    clause.RawTerm{Value: "1500", Unit: "JPY"},
				b:    clause.RawTerm{Value: "1500.0", Unit: "jpy"},
				unit: "JPY:minor", val: "1500", dim: DimMoney, cur: "JPY",
			},
			{
				name: "negativo cero normalizado a 0",
				a:    clause.RawTerm{Value: "-0.00", Unit: "USD"},
				b:    clause.RawTerm{Value: "0", Unit: "USD"},
				unit: "USD:minor", val: "0", dim: DimMoney, cur: "USD",
			},
			{
				name: "precisión decimal exacta más allá de float64",
				a:    clause.RawTerm{Value: "0.100000000000000000001", Unit: "percent"},
				b:    clause.RawTerm{Value: "0.10000000000000000000100", Unit: "percent"},
				unit: "percent", val: "0.100000000000000000001", dim: DimPercent,
			},
		}

		for _, tc := range eqCases {
			t.Run(tc.name, func(t *testing.T) {
				ta, err := ParseTerm(tc.a)
				if err != nil {
					t.Fatalf("ParseTerm(a) falló: %v", err)
				}
				tb, err := ParseTerm(tc.b)
				if err != nil {
					t.Fatalf("ParseTerm(b) falló: %v", err)
				}
				if ta.Dimension != tc.dim || ta.CanonicalUnit != tc.unit || ta.CanonicalValue != tc.val || ta.Currency != tc.cur {
					t.Fatalf("término inesperado: %+v", ta)
				}
				if tb.Dimension != tc.dim || tb.CanonicalUnit != tc.unit || tb.CanonicalValue != tc.val || tb.Currency != tc.cur {
					t.Fatalf("término inesperado: %+v", tb)
				}
				cmp, err := CompareTerms(ta, tb)
				if err != nil {
					t.Fatalf("CompareTerms falló: %v", err)
				}
				if cmp != 0 {
					t.Fatalf("esperado 0, obtenido %d", cmp)
				}
			})
		}

		// Ordenamiento estricto sin float64.
		p1, err := ParseTerm(clause.RawTerm{Value: "0.10000000000000000001", Unit: "percent"})
		if err != nil {
			t.Fatal(err)
		}
		p2, err := ParseTerm(clause.RawTerm{Value: "0.10000000000000000002", Unit: "percent"})
		if err != nil {
			t.Fatal(err)
		}
		if cmp, err := CompareTerms(p1, p2); err != nil || cmp != -1 {
			t.Fatalf("esperado -1 sin error, obtenido (%d, %v)", cmp, err)
		}

		// Catálogo ISO-4217 v1 completo (12 monedas de 2 decimales + 2 de 0 decimales).
		for _, code := range []string{"USD", "EUR", "GBP", "CAD", "MXN", "COP", "BRL", "CLP", "PEN", "ARS", "CHF", "AUD"} {
			got, err := ParseTerm(clause.RawTerm{Value: "12.34", Unit: code})
			if err != nil || got.CanonicalValue != "1234" || got.CanonicalUnit != code+":minor" {
				t.Fatalf("moneda %s (2 dec) falló: %+v, err=%v", code, got, err)
			}
		}
		for _, code := range []string{"JPY", "KRW"} {
			got, err := ParseTerm(clause.RawTerm{Value: "100", Unit: code})
			if err != nil || got.CanonicalValue != "100" || got.CanonicalUnit != code+":minor" {
				t.Fatalf("moneda %s (0 dec) falló: %+v, err=%v", code, got, err)
			}
			_, err = ParseTerm(clause.RawTerm{Value: "100.5", Unit: code})
			assertDomainErrCode(t, err, ErrCodeUnsupportedTermUnit)
		}

		// Entradas inválidas.
		invalidTerms := []clause.RawTerm{
			{Value: "", Unit: "days"},
			{Value: "abc", Unit: "days"},
			{Value: "1e5", Unit: "days"},
			{Value: "NaN", Unit: "percent"},
			{Value: "Inf", Unit: "percent"},
			{Value: "1/2", Unit: "days"},
			{Value: "-1", Unit: "days"},
			{Value: "-1", Unit: "months"},
			{Value: "10.123", Unit: "USD"},
			{Value: "10", Unit: "weeks"},
			{Value: "10", Unit: "BTC"},
			{Value: "10", Unit: ""},
			{Value: clause.RawScalar(strings.Repeat("9", maxTermValueLen+1)), Unit: "days"},
		}
		for _, raw := range invalidTerms {
			_, err := ParseTerm(raw)
			assertDomainErrCode(t, err, ErrCodeUnsupportedTermUnit)
		}

		// Dimensiones y monedas incompatibles.
		daysTerm, _ := ParseTerm(clause.RawTerm{Value: "30", Unit: "days"})
		monthsTerm, _ := ParseTerm(clause.RawTerm{Value: "1", Unit: "months"})
		yearsTerm, _ := ParseTerm(clause.RawTerm{Value: "1", Unit: "years"})
		usdTerm, _ := ParseTerm(clause.RawTerm{Value: "100", Unit: "USD"})
		eurTerm, _ := ParseTerm(clause.RawTerm{Value: "100", Unit: "EUR"})
		pctTerm, _ := ParseTerm(clause.RawTerm{Value: "10", Unit: "percent"})

		for _, pair := range [][2]CanonicalTerm{
			{daysTerm, monthsTerm},
			{daysTerm, yearsTerm},
			{usdTerm, eurTerm},
			{pctTerm, daysTerm},
			{{}, daysTerm},
		} {
			_, err := CompareTerms(pair[0], pair[1])
			assertDomainErrCode(t, err, ErrCodeUnsupportedTermUnit)
		}

		// NormalizeTerms rechaza clave vacía.
		_, err = NormalizeTerms(map[string]clause.RawTerm{" ": {Value: "1", Unit: "days"}})
		assertDomainErrCode(t, err, ErrCodeUnsupportedTermUnit)
	})
}

func TestRF2_RulesParsingHashingAndEvaluation(t *testing.T) {
	t.Run("RF-2: ParseRules, HashRulesV1 y EvaluateRules validan YAML estricto, hashean determinísticamente y detectan violaciones", func(t *testing.T) {
		yamlA := []byte(`
version: 1
rules:
  - id: cap-sla-vs-csa
    left:
      doc_key: sla
      term: liability_cap
    op: "<="
    right:
      doc_key: csa
      term: liability_cap
    message: El tope del SLA no puede superar al CSA
  - id: notice-match
    left:
      doc_key: sla
      term: notice_period
    op: "="
    right:
      doc_key: csa
      term: notice_period
`)
		yamlB := []byte(`
version: 1
rules:
  - id: notice-match
    left:
      doc_key: sla
      term: notice_period
    op: "="
    right:
      doc_key: csa
      term: notice_period
  - id: cap-sla-vs-csa
    left:
      doc_key: sla
      term: liability_cap
    op: "<="
    right:
      doc_key: csa
      term: liability_cap
    message: El tope del SLA no puede superar al CSA
`)

		rsA, err := ParseRules(yamlA)
		if err != nil {
			t.Fatalf("ParseRules(A) falló: %v", err)
		}
		rsB, err := ParseRules(yamlB)
		if err != nil {
			t.Fatalf("ParseRules(B) falló: %v", err)
		}

		hA := HashRulesV1(rsA)
		hB := HashRulesV1(rsB)
		if len(hA) != 64 || hA != hB {
			t.Fatalf("HashRulesV1 debe ser hex de 64 chars e independiente del orden: %q vs %q", hA, hB)
		}
		if rsA.Rules[0].ID != "cap-sla-vs-csa" {
			t.Fatalf("HashRulesV1 mutó el slice original")
		}

		// Caso válido (0 hallazgos).
		docsOK := map[string]*clause.Document{
			"sla": {
				Meta: clause.Frontmatter{
					DocKey: "sla",
					Terms: map[string]clause.RawTerm{
						"liability_cap": {Value: "50000.00", Unit: "USD"},
						"notice_period": {Value: "24", Unit: "hours"},
					},
				},
			},
			"csa": {
				Meta: clause.Frontmatter{
					DocKey: "csa",
					Terms: map[string]clause.RawTerm{
						"liability_cap": {Value: "100000", Unit: "USD"},
						"notice_period": {Value: "1", Unit: "days"},
					},
				},
			},
		}
		if findings := EvaluateRules(rsA, docsOK); len(findings) != 0 {
			t.Fatalf("esperados 0 hallazgos, obtenidos: %+v", findings)
		}

		// Caso violación + unidad incompatible.
		docsFail := map[string]*clause.Document{
			"sla": {
				Meta: clause.Frontmatter{
					DocKey: "sla",
					Terms: map[string]clause.RawTerm{
						"liability_cap": {Value: "150000", Unit: "USD"},
						"notice_period": {Value: "30", Unit: "days"},
					},
				},
			},
			"csa": {
				Meta: clause.Frontmatter{
					DocKey: "csa",
					Terms: map[string]clause.RawTerm{
						"liability_cap": {Value: "100000", Unit: "USD"},
						"notice_period": {Value: "1", Unit: "months"},
					},
				},
			},
		}
		findings := EvaluateRules(rsA, docsFail)
		if len(findings) != 2 {
			t.Fatalf("esperados 2 hallazgos, obtenidos: %+v", findings)
		}
		if findings[0].RuleID != "cap-sla-vs-csa" || findings[0].Severity != "critical" || findings[0].Code != RuleFindingCodeViolation {
			t.Fatalf("hallazgo 0 inesperado: %+v", findings[0])
		}
		if findings[1].RuleID != "notice-match" || findings[1].Severity != "critical" || findings[1].Code != ErrCodeUnsupportedTermUnit {
			t.Fatalf("hallazgo 1 inesperado: %+v", findings[1])
		}

		// Documento ausente y término ausente.
		findingsMissing := EvaluateRules(rsA, map[string]*clause.Document{
			"sla": {Meta: clause.Frontmatter{DocKey: "sla"}},
		})
		if len(findingsMissing) != 2 {
			t.Fatalf("esperados 2 hallazgos por ausentes, obtenidos: %+v", findingsMissing)
		}
		for _, f := range findingsMissing {
			if f.Severity != "critical" || f.Code != RuleFindingCodeViolation {
				t.Fatalf("hallazgo ausente inesperado: %+v", f)
			}
		}

		// Operador ">=" (satisfecho y violado).
		rsGte, err := ParseRules([]byte(`
version: 1
rules:
  - id: uptime-min
    left:
      doc_key: sla
      term: uptime
    op: ">="
    right:
      doc_key: csa
      term: min_uptime
`))
		if err != nil {
			t.Fatalf("ParseRules(>=) falló: %v", err)
		}
		docsGteOK := map[string]*clause.Document{
			"sla": {Meta: clause.Frontmatter{DocKey: "sla", Terms: map[string]clause.RawTerm{"uptime": {Value: "99.95", Unit: "percent"}}}},
			"csa": {Meta: clause.Frontmatter{DocKey: "csa", Terms: map[string]clause.RawTerm{"min_uptime": {Value: "99.9", Unit: "percent"}}}},
		}
		if findings := EvaluateRules(rsGte, docsGteOK); len(findings) != 0 {
			t.Fatalf("operador >= satisfecho no debe producir hallazgos: %+v", findings)
		}
		docsGteFail := map[string]*clause.Document{
			"sla": {Meta: clause.Frontmatter{DocKey: "sla", Terms: map[string]clause.RawTerm{"uptime": {Value: "99.5", Unit: "percent"}}}},
			"csa": {Meta: clause.Frontmatter{DocKey: "csa", Terms: map[string]clause.RawTerm{"min_uptime": {Value: "99.9", Unit: "percent"}}}},
		}
		gteFindings := EvaluateRules(rsGte, docsGteFail)
		if len(gteFindings) != 1 || gteFindings[0].Severity != "critical" || gteFindings[0].Code != RuleFindingCodeViolation {
			t.Fatalf("operador >= violado inesperado: %+v", gteFindings)
		}

		// Documento izquierdo ausente y término derecho ausente.
		findingsLeftMissing := EvaluateRules(rsGte, map[string]*clause.Document{
			"csa": {Meta: clause.Frontmatter{DocKey: "csa", Terms: map[string]clause.RawTerm{"min_uptime": {Value: "99.9", Unit: "percent"}}}},
		})
		if len(findingsLeftMissing) != 1 || findingsLeftMissing[0].Severity != "critical" || findingsLeftMissing[0].Code != RuleFindingCodeViolation {
			t.Fatalf("hallazgo por leftDoc ausente inesperado: %+v", findingsLeftMissing)
		}
		findingsRightTermMissing := EvaluateRules(rsGte, map[string]*clause.Document{
			"sla": {Meta: clause.Frontmatter{DocKey: "sla", Terms: map[string]clause.RawTerm{"uptime": {Value: "99.9", Unit: "percent"}}}},
			"csa": {Meta: clause.Frontmatter{DocKey: "csa"}},
		})
		if len(findingsRightTermMissing) != 1 || findingsRightTermMissing[0].Severity != "critical" || findingsRightTermMissing[0].Code != RuleFindingCodeViolation {
			t.Fatalf("hallazgo por término derecho ausente inesperado: %+v", findingsRightTermMissing)
		}

		// Término izquierdo/derecho con unidad inválida en EvaluateRules emite UNSUPPORTED_TERM_UNIT.
		findingsBadLeft := EvaluateRules(rsGte, map[string]*clause.Document{
			"sla": {Meta: clause.Frontmatter{DocKey: "sla", Terms: map[string]clause.RawTerm{"uptime": {Value: "99.9", Unit: "bogus"}}}},
			"csa": {Meta: clause.Frontmatter{DocKey: "csa", Terms: map[string]clause.RawTerm{"min_uptime": {Value: "99.9", Unit: "percent"}}}},
		})
		if len(findingsBadLeft) != 1 || findingsBadLeft[0].Severity != "critical" || findingsBadLeft[0].Code != ErrCodeUnsupportedTermUnit {
			t.Fatalf("hallazgo por término izquierdo inválido inesperado: %+v", findingsBadLeft)
		}
		findingsBadRight := EvaluateRules(rsGte, map[string]*clause.Document{
			"sla": {Meta: clause.Frontmatter{DocKey: "sla", Terms: map[string]clause.RawTerm{"uptime": {Value: "99.9", Unit: "percent"}}}},
			"csa": {Meta: clause.Frontmatter{DocKey: "csa", Terms: map[string]clause.RawTerm{"min_uptime": {Value: "1e5", Unit: "percent"}}}},
		})
		if len(findingsBadRight) != 1 || findingsBadRight[0].Severity != "critical" || findingsBadRight[0].Code != ErrCodeUnsupportedTermUnit {
			t.Fatalf("hallazgo por término derecho inválido inesperado: %+v", findingsBadRight)
		}

		// Entradas inválidas en ParseRules.
		invalidRules := [][]byte{
			[]byte(""),
			[]byte(":::yaml roto"),
			[]byte("version: 2\nrules: []\n"),
			[]byte("version: 1\nunknown: true\nrules: []\n"),
			[]byte("version: 1\nrules:\n  - id: BadID\n    left: {doc_key: a, term: t}\n    op: \"=\"\n    right: {doc_key: b, term: t}\n"),
			[]byte("version: 1\nrules:\n  - id: dup\n    left: {doc_key: a, term: t}\n    op: \"=\"\n    right: {doc_key: b, term: t}\n  - id: dup\n    left: {doc_key: a, term: t}\n    op: \"=\"\n    right: {doc_key: b, term: t}\n"),
			[]byte("version: 1\nrules:\n  - id: bad-op\n    left: {doc_key: a, term: t}\n    op: \"!=\"\n    right: {doc_key: b, term: t}\n"),
			[]byte("version: 1\nrules:\n  - id: bad-doc\n    left: {doc_key: ../etc, term: t}\n    op: \"=\"\n    right: {doc_key: b, term: t}\n"),
			[]byte("version: 1\nrules: []\n---\nversion: 1\nrules: []\n"),
		}
		for i, raw := range invalidRules {
			_, err := ParseRules(raw)
			if err == nil || !errors.Is(err, &DomainError{Code: ErrCodeInvalidRulesFile}) {
				t.Fatalf("caso inválido #%d: esperado INVALID_RULES_FILE, obtenido %v", i, err)
			}
		}

		// DomainError.Unwrap expone la causa subyacente del YAML malformado.
		_, wrapErr := ParseRules([]byte(":::yaml roto"))
		if wrapErr == nil || !errors.Is(wrapErr, &DomainError{Code: ErrCodeInvalidRulesFile}) || errors.Unwrap(wrapErr) == nil {
			t.Fatalf("esperado error envuelto con Unwrap() no nulo, obtenido %v", wrapErr)
		}
	})
}

func TestRF3_DocAndClauseHashingV1(t *testing.T) {
	t.Run("RF-3: HashPreambleV1, HashClauseV1 y HashDocV1 excluyen ordinales, incluyen level y normalizan terms", func(t *testing.T) {
		doc1, err := clause.ParseDocument([]byte(`---
doc_key: sla-principal
title: Acuerdo de Nivel de Servicio
doc_type: sla
terms:
  retention:
    value: 1
    unit: years
  uptime:
    value: "99.9"
    unit: percent
---
Preámbulo oficial.

## 4. Limitación {#limitacion}

Cuerpo de la cláusula.

### 4.1 30 días de aviso {#aviso}

Detalle de aviso.
`))
		if err != nil {
			t.Fatalf("ParseDocument(doc1) falló: %v", err)
		}

		// Misma estructura lógica: distinto ordinal y distinto orden/forma equivalente de terms.
		doc2, err := clause.ParseDocument([]byte(`---
doc_key: sla-principal
title: Acuerdo de Nivel de Servicio
doc_type: sla
terms:
  uptime:
    value: "99.90"
    unit: percent
  retention:
    value: 12
    unit: months
---
Preámbulo oficial.

## 7. Limitación {#limitacion}

Cuerpo de la cláusula.

### 7.1 30 días de aviso {#aviso}

Detalle de aviso.
`))
		if err != nil {
			t.Fatalf("ParseDocument(doc2) falló: %v", err)
		}

		res1, err := HashDocV1(doc1)
		if err != nil {
			t.Fatalf("HashDocV1(doc1) falló: %v", err)
		}
		res2, err := HashDocV1(doc2)
		if err != nil {
			t.Fatalf("HashDocV1(doc2) falló: %v", err)
		}

		if res1.PreambleHash == "" || res1.PreambleHash != HashPreambleV1(doc1.Preamble) {
			t.Fatalf("PreambleHash inesperado: %q", res1.PreambleHash)
		}
		if res1.ClauseHashes["limitacion"] != res2.ClauseHashes["limitacion"] {
			t.Fatalf("renumerar ordinal no debería cambiar clause_hash")
		}
		if res1.DocTreeHash != res2.DocTreeHash {
			t.Fatalf("doc_tree_hash debe coincidir ante renumeración y terms equivalentes")
		}

		// Cambiar Level cambia doc_tree_hash.
		docLevel := *doc1
		docLevel.Clauses = append([]clause.Clause(nil), doc1.Clauses...)
		docLevel.Clauses[1].Level = 4
		resLevel, err := HashDocV1(&docLevel)
		if err != nil {
			t.Fatal(err)
		}
		if resLevel.DocTreeHash == res1.DocTreeHash {
			t.Fatalf("cambiar Level debe cambiar DocTreeHash")
		}

		// Cambiar Position cambia doc_tree_hash.
		docPos := *doc1
		docPos.Clauses = append([]clause.Clause(nil), doc1.Clauses...)
		docPos.Clauses[0].Position = 1
		resPos, err := HashDocV1(&docPos)
		if err != nil {
			t.Fatal(err)
		}
		if resPos.DocTreeHash == res1.DocTreeHash {
			t.Fatalf("cambiar Position debe cambiar DocTreeHash")
		}

		// Cambiar ParentID cambia doc_tree_hash.
		docParent := *doc1
		docParent.Clauses = append([]clause.Clause(nil), doc1.Clauses...)
		docParent.Clauses[1].ParentID = ""
		resParent, err := HashDocV1(&docParent)
		if err != nil {
			t.Fatal(err)
		}
		if resParent.DocTreeHash == res1.DocTreeHash {
			t.Fatalf("cambiar ParentID debe cambiar DocTreeHash")
		}

		// Cambiar cardinal del título ("30 días" → "60 días") cambia doc_tree_hash y clause_hash.
		docCard, err := clause.ParseDocument([]byte(`---
doc_key: sla-principal
title: Acuerdo de Nivel de Servicio
doc_type: sla
terms:
  retention:
    value: 1
    unit: years
  uptime:
    value: "99.9"
    unit: percent
---
Preámbulo oficial.

## 4. Limitación {#limitacion}

Cuerpo de la cláusula.

### 4.1 60 días de aviso {#aviso}

Detalle de aviso.
`))
		if err != nil {
			t.Fatal(err)
		}
		resCard, err := HashDocV1(docCard)
		if err != nil {
			t.Fatal(err)
		}
		if resCard.ClauseHashes["aviso"] == res1.ClauseHashes["aviso"] || resCard.DocTreeHash == res1.DocTreeHash {
			t.Fatalf("cambiar cardinal del título debe cambiar clause_hash y doc_tree_hash")
		}

		// Cambiar preámbulo cambia doc_tree_hash; preámbulo vacío produce PreambleHash == "".
		docNoPreamble, err := clause.ParseDocument([]byte(`---
doc_key: sla-principal
title: Acuerdo de Nivel de Servicio
doc_type: sla
---
## 1. Limitación {#limitacion}

Cuerpo de la cláusula.
`))
		if err != nil {
			t.Fatal(err)
		}
		resNoPreamble, err := HashDocV1(docNoPreamble)
		if err != nil {
			t.Fatal(err)
		}
		if resNoPreamble.PreambleHash != "" {
			t.Fatalf("preámbulo vacío debe dar PreambleHash vacio, obtenido %q", resNoPreamble.PreambleHash)
		}

		// Término inválido en HashDocV1 propaga UNSUPPORTED_TERM_UNIT con causa envuelta.
		docBadTerm := *doc1
		docBadTerm.Meta.Terms = map[string]clause.RawTerm{"x": {Value: "10", Unit: "lightyears"}}
		_, err = HashDocV1(&docBadTerm)
		assertDomainErrCode(t, err, ErrCodeUnsupportedTermUnit)
		if errors.Unwrap(err) == nil {
			t.Fatalf("esperado error envuelto desde NormalizeTerms con Unwrap() no nulo")
		}

		// Documento nil o doc_key inválido.
		_, err = HashDocV1(nil)
		assertDomainErrCode(t, err, ErrCodeInvalidDocKey)

		// Validaciones defensivas ante *clause.Document sintético.
		syntheticBase := func(clauses []clause.Clause) *clause.Document {
			return &clause.Document{
				Meta:    clause.Frontmatter{DocKey: "sla-sintetico"},
				Clauses: clauses,
			}
		}
		for _, tc := range []struct {
			name    string
			clauses []clause.Clause
		}{
			{name: "clause_id vacío", clauses: []clause.Clause{{ID: "", Level: 2, Position: 0}}},
			{name: "clause_id duplicado", clauses: []clause.Clause{{ID: "dup", Level: 2, Position: 0}, {ID: "dup", Level: 2, Position: 1}}},
			{name: "level negativo", clauses: []clause.Clause{{ID: "c1", Level: -1, Position: 0}}},
			{name: "position negativa", clauses: []clause.Clause{{ID: "c1", Level: 2, Position: -1}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := HashDocV1(syntheticBase(tc.clauses))
				assertDomainErrCode(t, err, ErrCodeInvalidDocKey)
			})
		}
	})
}

func TestRF4_TreeAndCommitHashingV1(t *testing.T) {
	t.Run("RF-4: HashTreeV1 y HashCommit ordenan entradas y padres determinísticamente y validan formato UTC", func(t *testing.T) {
		entriesA := []TreeEntry{
			{DocKey: "sla", DocTreeHash: strings.Repeat("a", 64)},
			{DocKey: "csa", DocTreeHash: strings.Repeat("b", 64)},
		}
		entriesB := []TreeEntry{
			{DocKey: "csa", DocTreeHash: strings.Repeat("b", 64)},
			{DocKey: "sla", DocTreeHash: strings.Repeat("a", 64)},
		}
		origEntries := append([]TreeEntry(nil), entriesA...)

		treeA, err := HashTreeV1(entriesA, strings.Repeat("r", 64))
		if err != nil {
			t.Fatal(err)
		}
		treeB, err := HashTreeV1(entriesB, strings.Repeat("r", 64))
		if err != nil {
			t.Fatal(err)
		}
		if len(treeA) != 64 || treeA != treeB {
			t.Fatalf("HashTreeV1 debe ser independiente del orden y hex de 64 chars: %q vs %q", treeA, treeB)
		}
		if !reflect.DeepEqual(entriesA, origEntries) {
			t.Fatalf("HashTreeV1 mutó entriesA")
		}

		// Duplicados e inválidos en árbol.
		_, err = HashTreeV1([]TreeEntry{{DocKey: "sla"}, {DocKey: "sla"}}, "")
		assertDomainErrCode(t, err, ErrCodeInvalidDocKey)
		_, err = HashTreeV1([]TreeEntry{{DocKey: "INVALID"}}, "")
		assertDomainErrCode(t, err, ErrCodeInvalidDocKey)

		// HashCommit independiente del orden de ParentHashes y sin mutar entrada.
		p1 := []string{strings.Repeat("2", 64), strings.Repeat("1", 64)}
		p2 := []string{strings.Repeat("1", 64), strings.Repeat("2", 64)}
		origP1 := append([]string(nil), p1...)

		c1, err := HashCommit(CommitPayload{
			Version:             HashVersionV1,
			RepoTreeHash:        treeA,
			ParentHashes:        p1,
			AuthorID:            "00000000-0000-0000-0000-000000000001",
			TimestampRFC3339UTC: "2026-12-20T15:30:00Z",
			Message:             "Fusión de SLA",
			GateAttestationHash: strings.Repeat("g", 64),
		})
		if err != nil {
			t.Fatal(err)
		}
		c2, err := HashCommit(CommitPayload{
			Version:             HashVersionV1,
			RepoTreeHash:        treeA,
			ParentHashes:        p2,
			AuthorID:            "00000000-0000-0000-0000-000000000001",
			TimestampRFC3339UTC: "2026-12-20T15:30:00Z",
			Message:             "Fusión de SLA",
			GateAttestationHash: strings.Repeat("g", 64),
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(c1) != 64 || c1 != c2 {
			t.Fatalf("HashCommit debe ser independiente del orden de padres: %q vs %q", c1, c2)
		}
		if !reflect.DeepEqual(p1, origP1) {
			t.Fatalf("HashCommit mutó ParentHashes")
		}

		// Validaciones estrictas.
		badPayloads := []CommitPayload{
			{Version: "v2", TimestampRFC3339UTC: "2026-12-20T15:30:00Z"},
			{Version: "v1", TimestampRFC3339UTC: "2026-12-20T15:30:00+00:00"},
			{Version: "v1", TimestampRFC3339UTC: "2026-12-20 15:30:00Z"},
			{Version: "v1", TimestampRFC3339UTC: "2026-12-20T15:30:00z"},
			{Version: "v1", TimestampRFC3339UTC: "no-es-fecha"},
			{Version: "v1", TimestampRFC3339UTC: "2026-12-20T15:30:00Z", ParentHashes: []string{"abc", "abc"}},
			{Version: "v1", TimestampRFC3339UTC: "2026-12-20T15:30:00Z", ParentHashes: []string{""}},
		}
		for i, bp := range badPayloads {
			_, err := HashCommit(bp)
			if err == nil || !errors.Is(err, &DomainError{Code: ErrCodeInvalidSignature}) {
				t.Fatalf("payload inválido #%d: esperado INVALID_SIGNATURE, obtenido %v", i, err)
			}
		}
	})
}

func TestRF5_KeyGenerationAndSigning(t *testing.T) {
	t.Run("RF-5: GenerateKeyPair, KeyID y SignCommit generan identificadores y firmas Ed25519 con separacion de dominio", func(t *testing.T) {
		kp, err := GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair falló: %v", err)
		}
		if len(kp.PublicKey) != ed25519.PublicKeySize || len(kp.PrivateKey) != ed25519.PrivateKeySize {
			t.Fatalf("tamaños de clave inesperados")
		}
		if len(kp.KeyID) != 64 {
			t.Fatalf("KeyID debe tener 64 chars hex: %q", kp.KeyID)
		}

		// Verificar separación de dominio exacta de KeyID.
		h := sha256.New()
		var lb [8]byte
		binary.BigEndian.PutUint64(lb[:], uint64(len("lexdag-key-v1")))
		h.Write(lb[:])
		h.Write([]byte("lexdag-key-v1"))
		binary.BigEndian.PutUint64(lb[:], uint64(len(kp.PublicKey)))
		h.Write(lb[:])
		h.Write(kp.PublicKey)
		if want := hex.EncodeToString(h.Sum(nil)); want != kp.KeyID {
			t.Fatalf("KeyID no usa separación lexdag-key-v1: got %q, want %q", kp.KeyID, want)
		}

		payload := CommitPayload{
			Version:             HashVersionV1,
			RepoTreeHash:        strings.Repeat("a", 64),
			ParentHashes:        []string{strings.Repeat("b", 64)},
			AuthorID:            "00000000-0000-0000-0000-000000000002",
			TimestampRFC3339UTC: "2026-12-20T16:00:00Z",
			Message:             "Confirmación inicial",
		}
		sc, err := SignCommit(payload, kp.PrivateKey)
		if err != nil {
			t.Fatalf("SignCommit falló: %v", err)
		}
		if sc.KeyID != kp.KeyID || len(sc.CommitHash) != 64 || len(sc.SignatureHex) != ed25519.SignatureSize*2 {
			t.Fatalf("SignedCommit inválido: %+v", sc)
		}
		// La firma NO debe ser válida sobre el commitHash crudo sin prefijo lexdag-sig-v1.
		sigBytes, err := hex.DecodeString(sc.SignatureHex)
		if err != nil {
			t.Fatal(err)
		}
		if ed25519.Verify(kp.PublicKey, []byte(sc.CommitHash), sigBytes) {
			t.Fatalf("la firma no debe validar sin la separación de dominio lexdag-sig-v1")
		}
		if !ed25519.Verify(kp.PublicKey, commitSignMessage(sc.CommitHash), sigBytes) {
			t.Fatalf("la firma debe validar sobre lexdag-sig-v1 + CommitHash")
		}

		// Clave privada de longitud inválida.
		_, err = SignCommit(payload, ed25519.PrivateKey{1, 2, 3})
		assertDomainErrCode(t, err, ErrCodeInvalidSignature)
		_, err = KeyID(ed25519.PublicKey{1, 2, 3})
		assertDomainErrCode(t, err, ErrCodeInvalidSignature)
	})
}

func TestRF6_VerifyCommitAndAntiBackdating(t *testing.T) {
	t.Run("RF-6: VerifyCommit despacha por version, detecta manipulacion y aplica politica anti-backdating con revoked_at", func(t *testing.T) {
		kp, err := GenerateKeyPair(nil)
		if err != nil {
			t.Fatal(err)
		}
		otherKP, err := GenerateKeyPair(nil)
		if err != nil {
			t.Fatal(err)
		}

		payload := CommitPayload{
			Version:             HashVersionV1,
			RepoTreeHash:        strings.Repeat("c", 64),
			ParentHashes:        []string{strings.Repeat("d", 64)},
			AuthorID:            "00000000-0000-0000-0000-000000000003",
			TimestampRFC3339UTC: "2020-01-01T00:00:00Z", // backdating deliberado en cliente
			Message:             "Cambio crítico",
		}
		sc, err := SignCommit(payload, kp.PrivateKey)
		if err != nil {
			t.Fatal(err)
		}
		activeKey := KeyRecord{KeyID: kp.KeyID, PublicKey: kp.PublicKey}

		// Caso válido en modo en vivo.
		if err := VerifyCommit(sc, activeKey, VerifyOptions{Mode: VerifyModeLive}); err != nil {
			t.Fatalf("verificación válida falló: %v", err)
		}

		// Manipulación de campos.
		badMsg := sc
		badMsg.Payload.Message = "Manipulado"
		assertDomainErrCode(t, VerifyCommit(badMsg, activeKey, VerifyOptions{Mode: VerifyModeLive}), ErrCodeInvalidSignature)

		badHash := sc
		badHash.CommitHash = strings.Repeat("0", 64)
		assertDomainErrCode(t, VerifyCommit(badHash, activeKey, VerifyOptions{Mode: VerifyModeLive}), ErrCodeInvalidSignature)

		badKeyID := sc
		badKeyID.KeyID = otherKP.KeyID
		assertDomainErrCode(t, VerifyCommit(badKeyID, activeKey, VerifyOptions{Mode: VerifyModeLive}), ErrCodeInvalidSignature)

		badSig := sc
		badSig.SignatureHex = strings.ToUpper(sc.SignatureHex)
		assertDomainErrCode(t, VerifyCommit(badSig, activeKey, VerifyOptions{Mode: VerifyModeLive}), ErrCodeInvalidSignature)

		badVer := sc
		badVer.Payload.Version = "v99"
		assertDomainErrCode(t, VerifyCommit(badVer, activeKey, VerifyOptions{Mode: VerifyModeLive}), ErrCodeInvalidSignature)

		wrongKey := KeyRecord{KeyID: otherKP.KeyID, PublicKey: otherKP.PublicKey}
		assertDomainErrCode(t, VerifyCommit(sc, wrongKey, VerifyOptions{Mode: VerifyModeLive}), ErrCodeInvalidSignature)

		// Clave revocada y protección anti-backdating.
		revokedAt := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		revokedKey := KeyRecord{
			KeyID:     kp.KeyID,
			PublicKey: kp.PublicKey,
			RevokedAt: &revokedAt,
		}

		// Modo Live rechaza siempre aunque el timestamp del cliente sea anterior.
		assertDomainErrCode(t, VerifyCommit(sc, revokedKey, VerifyOptions{Mode: VerifyModeLive}), ErrCodeInvalidSignature)

		// Modo Historical sin ServerReceivedAt falla cerrado.
		assertDomainErrCode(t, VerifyCommit(sc, revokedKey, VerifyOptions{Mode: VerifyModeHistorical}), ErrCodeInvalidSignature)

		// Modo Historical con ServerReceivedAt en zero-value falla cerrado.
		zeroTime := time.Time{}
		assertDomainErrCode(t, VerifyCommit(sc, revokedKey, VerifyOptions{Mode: VerifyModeHistorical, ServerReceivedAt: &zeroTime}), ErrCodeInvalidSignature)

		// Modo Historical con RevokedAt en zero-value falla cerrado.
		zeroRevokedKey := KeyRecord{
			KeyID:     kp.KeyID,
			PublicKey: kp.PublicKey,
			RevokedAt: &zeroTime,
		}
		beforeTime := revokedAt.Add(-time.Second)
		assertDomainErrCode(t, VerifyCommit(sc, zeroRevokedKey, VerifyOptions{Mode: VerifyModeHistorical, ServerReceivedAt: &beforeTime}), ErrCodeInvalidSignature)

		// Modo de verificación desconocido falla cerrado.
		assertDomainErrCode(t, VerifyCommit(sc, activeKey, VerifyOptions{Mode: VerifyMode(99)}), ErrCodeInvalidSignature)

		// Modo Historical con ServerReceivedAt == RevokedAt falla cerrado (< estricto).
		equalTime := revokedAt
		assertDomainErrCode(t, VerifyCommit(sc, revokedKey, VerifyOptions{Mode: VerifyModeHistorical, ServerReceivedAt: &equalTime}), ErrCodeInvalidSignature)

		// Modo Historical con ServerReceivedAt > RevokedAt falla cerrado (ignora timestamp cliente 2020).
		afterTime := revokedAt.Add(time.Second)
		assertDomainErrCode(t, VerifyCommit(sc, revokedKey, VerifyOptions{Mode: VerifyModeHistorical, ServerReceivedAt: &afterTime}), ErrCodeInvalidSignature)

		// Modo Historical con ServerReceivedAt < RevokedAt aprueba.
		if err := VerifyCommit(sc, revokedKey, VerifyOptions{Mode: VerifyModeHistorical, ServerReceivedAt: &beforeTime}); err != nil {
			t.Fatalf("verificación histórica previa a revocación debe aprobar: %v", err)
		}
	})
}
