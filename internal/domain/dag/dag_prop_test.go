package dag

import (
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"pgregory.net/rapid"
)

func TestRF7_RapidPropertiesAndFuzz(t *testing.T) {
	t.Run("RF-7: Propiedades rapid de hashing/unidades/firmas y fuzzing de ParseTerm y ParseRules sin panicos", func(t *testing.T) {
		// 1. Invarianza de orden en HashTreeV1, HashCommit y HashRulesV1.
		rapid.Check(t, func(rt *rapid.T) {
			n := rapid.IntRange(0, 6).Draw(rt, "n")
			entries := make([]TreeEntry, n)
			parents := make([]string, n)
			rules := make([]Rule, n)
			for i := range n {
				entries[i] = TreeEntry{
					DocKey:      fmt.Sprintf("doc-%d", i),
					DocTreeHash: fmt.Sprintf("%064x", i),
				}
				parents[i] = fmt.Sprintf("%064x", i+100)
				rules[i] = Rule{
					ID:    fmt.Sprintf("rule-%d", i),
					Left:  RuleRef{DocKey: fmt.Sprintf("doc-%d", i), Term: "t"},
					Op:    "=",
					Right: RuleRef{DocKey: fmt.Sprintf("doc-%d", i), Term: "t"},
				}
			}

			perm := rapid.Permutation(entries).Draw(rt, "entries_perm")
			h1, err := HashTreeV1(entries, "rules-x")
			if err != nil {
				rt.Fatal(err)
			}
			h2, err := HashTreeV1(perm, "rules-x")
			if err != nil {
				rt.Fatal(err)
			}
			if h1 != h2 {
				rt.Fatalf("HashTreeV1 depende del orden: %s vs %s", h1, h2)
			}

			pPerm := rapid.Permutation(parents).Draw(rt, "parents_perm")
			c1, err := HashCommit(CommitPayload{
				Version:             HashVersionV1,
				RepoTreeHash:        h1,
				ParentHashes:        parents,
				AuthorID:            "00000000-0000-0000-0000-000000000099",
				TimestampRFC3339UTC: "2026-12-20T12:00:00Z",
				Message:             "prop",
			})
			if err != nil {
				rt.Fatal(err)
			}
			c2, err := HashCommit(CommitPayload{
				Version:             HashVersionV1,
				RepoTreeHash:        h1,
				ParentHashes:        pPerm,
				AuthorID:            "00000000-0000-0000-0000-000000000099",
				TimestampRFC3339UTC: "2026-12-20T12:00:00Z",
				Message:             "prop",
			})
			if err != nil {
				rt.Fatal(err)
			}
			if c1 != c2 {
				rt.Fatalf("HashCommit depende del orden de padres")
			}

			rPerm := rapid.Permutation(rules).Draw(rt, "rules_perm")
			if HashRulesV1(RuleSet{Version: 1, Rules: rules}) != HashRulesV1(RuleSet{Version: 1, Rules: rPerm}) {
				rt.Fatalf("HashRulesV1 depende del orden")
			}
		})

		// 2. No colisión ante fronteras de prefijo de longitud ("ab","c") vs ("a","bc").
		if HashClauseV1("ab", "c", "x") == HashClauseV1("a", "bc", "x") {
			t.Fatalf("colisión detectada en HashClauseV1 por falta de prefijos de longitud")
		}
		if HashClauseV1("id", "ab", "c") == HashClauseV1("id", "a", "bc") {
			t.Fatalf("colisión detectada en HashClauseV1 entre heading y body")
		}

		// 3. Propiedades algebraicas de unidades exactas y separación de dimensiones.
		rapid.Check(t, func(rt *rapid.T) {
			days := rapid.Int64Range(0, 10000).Draw(rt, "days")
			tDays, err := ParseTerm(clause.RawTerm{Value: clause.RawScalar(fmt.Sprintf("%d", days)), Unit: "days"})
			if err != nil {
				rt.Fatal(err)
			}
			tHours, err := ParseTerm(clause.RawTerm{Value: clause.RawScalar(fmt.Sprintf("%d", days*24)), Unit: "hours"})
			if err != nil {
				rt.Fatal(err)
			}
			if cmp, err := CompareTerms(tDays, tHours); err != nil || cmp != 0 {
				rt.Fatalf("days vs hours falló: cmp=%d err=%v", cmp, err)
			}

			years := rapid.Int64Range(0, 200).Draw(rt, "years")
			tYears, err := ParseTerm(clause.RawTerm{Value: clause.RawScalar(fmt.Sprintf("%d", years)), Unit: "years"})
			if err != nil {
				rt.Fatal(err)
			}
			tMonths, err := ParseTerm(clause.RawTerm{Value: clause.RawScalar(fmt.Sprintf("%d", years*12)), Unit: "months"})
			if err != nil {
				rt.Fatal(err)
			}
			if cmp, err := CompareTerms(tYears, tMonths); err != nil || cmp != 0 {
				rt.Fatalf("years vs months falló: cmp=%d err=%v", cmp, err)
			}

			// Nunca mezclar duration_exact con duration_calendar.
			if _, err := CompareTerms(tDays, tMonths); err == nil {
				rt.Fatalf("no debe permitir comparar days vs months")
			}

			// Invarianza de orden de terms en HashDocV1.
			docA := &clause.Document{
				Meta: clause.Frontmatter{
					DocKey:  "prop-sla",
					Title:   "SLA",
					DocType: "sla",
					Terms: map[string]clause.RawTerm{
						"d": {Value: clause.RawScalar(fmt.Sprintf("%d", days)), Unit: "days"},
						"y": {Value: clause.RawScalar(fmt.Sprintf("%d", years)), Unit: "years"},
					},
				},
			}
			docB := &clause.Document{
				Meta: clause.Frontmatter{
					DocKey:  "prop-sla",
					Title:   "SLA",
					DocType: "sla",
					Terms: map[string]clause.RawTerm{
						"y": {Value: clause.RawScalar(fmt.Sprintf("%d", years*12)), Unit: "months"},
						"d": {Value: clause.RawScalar(fmt.Sprintf("%d", days*24)), Unit: "hours"},
					},
				},
			}
			ha, err := HashDocV1(docA)
			if err != nil {
				rt.Fatal(err)
			}
			hb, err := HashDocV1(docB)
			if err != nil {
				rt.Fatal(err)
			}
			if ha.DocTreeHash != hb.DocTreeHash {
				rt.Fatalf("HashDocV1 difiere para términos equivalentes")
			}
		})

		// 4. Round-trip SignCommit / VerifyCommit y rechazo ante flip de 1 bit.
		rapid.Check(t, func(rt *rapid.T) {
			msg := rapid.String().Draw(rt, "msg")
			bitIdx := rapid.IntRange(0, ed25519.SignatureSize*8-1).Draw(rt, "bit_idx")

			kp, err := GenerateKeyPair(nil)
			if err != nil {
				rt.Fatal(err)
			}
			sc, err := SignCommit(CommitPayload{
				Version:             HashVersionV1,
				RepoTreeHash:        "treehash",
				AuthorID:            "00000000-0000-0000-0000-000000000001",
				TimestampRFC3339UTC: "2026-12-20T12:00:00Z",
				Message:             msg,
			}, kp.PrivateKey)
			if err != nil {
				rt.Fatal(err)
			}
			rec := KeyRecord{KeyID: kp.KeyID, PublicKey: kp.PublicKey}
			if err := VerifyCommit(sc, rec, VerifyOptions{Mode: VerifyModeLive}); err != nil {
				rt.Fatalf("round-trip falló: %v", err)
			}

			sigBytes, err := hex.DecodeString(sc.SignatureHex)
			if err != nil {
				rt.Fatal(err)
			}
			sigBytes[bitIdx/8] ^= 1 << uint(bitIdx%8)
			tampered := sc
			tampered.SignatureHex = hex.EncodeToString(sigBytes)
			if err := VerifyCommit(tampered, rec, VerifyOptions{Mode: VerifyModeLive}); err == nil {
				rt.Fatalf("VerifyCommit aceptó firma con 1 bit manipulado")
			}
		})
	})
}

func FuzzParseTerm(f *testing.F) {
	seeds := [][2]string{
		{"24", "hours"},
		{"99.90", "percent"},
		{"100.5", "USD"},
		{"1000", "JPY"},
		{"1e5", "days"},
		{"-1", "months"},
		{"NaN", "percent"},
		{"", ""},
	}
	for _, s := range seeds {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(_ *testing.T, val, unit string) {
		_, _ = ParseTerm(clause.RawTerm{Value: clause.RawScalar(val), Unit: unit})
	})
}

func FuzzParseRules(f *testing.F) {
	seeds := [][]byte{
		[]byte("version: 1\nrules: []\n"),
		[]byte("version: 1\nrules:\n  - id: r1\n    left: {doc_key: sla, term: cap}\n    op: \"<=\"\n    right: {doc_key: csa, term: cap}\n"),
		[]byte("version: 2\n"),
		[]byte("---\n---\n"),
		[]byte{0xEF, 0xBB, 0xBF, 0xFF, 0xFE},
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(_ *testing.T, raw []byte) {
		rs, err := ParseRules(raw)
		if err == nil {
			_ = HashRulesV1(rs)
			_ = EvaluateRules(rs, nil)
		}
	})
}
