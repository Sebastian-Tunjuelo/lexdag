package dag

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

const (
	testAuditOrgA  = "11111111-1111-4111-8111-111111111111"
	testAuditUserA = "22222222-2222-4222-8222-222222222222"
	testAuditTokA  = "33333333-3333-4333-8333-333333333333"
)

func testAuditID(seq int64) string {
	return fmt.Sprintf("aaaaaaaa-aaaa-4aaa-8aaa-%012d", seq)
}

func assertInvalidSignature(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("esperaba error INVALID_SIGNATURE, obtuve nil")
	}
	var de *DomainError
	if !errors.As(err, &de) || de.Code != ErrCodeInvalidSignature {
		t.Fatalf("esperaba código %s, obtuve: %v", ErrCodeInvalidSignature, err)
	}
}

func TestRF4_AuditSignVerifyAndKeyRotation(t *testing.T) {
	t.Run("RF-4: firma, verificacion historica tras rotacion de server_keys y deteccion de alteracion", func(t *testing.T) {
		kp1, err := GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair kp1: %v", err)
		}
		kp2, err := GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair kp2: %v", err)
		}

		t1 := time.Date(2026, 12, 20, 12, 0, 0, 123999, time.FixedZone("COT", -5*3600))
		revokedAt := t1.UTC().Add(5 * time.Minute)
		t2 := revokedAt.Add(2 * time.Minute)

		e1, err := SignAuditEntry(AuditPayload{
			Version:      AuditVersionV1,
			ID:           testAuditID(1),
			OrgID:        testAuditOrgA,
			Seq:          1,
			ActorType:    "user",
			ActorID:      testAuditUserA,
			Action:       "pr.approve",
			ResourceType: "pull_request",
			ResourceID:   "pr-1",
			MetadataJSON: []byte(`{ "z": 1.0, "a": "ok" }`),
			CreatedAt:    t1,
			PrevHash:     "",
		}, kp1.PrivateKey)
		if err != nil {
			t.Fatalf("SignAuditEntry e1: %v", err)
		}
		if string(e1.Payload.MetadataJSON) != `{"a":"ok","z":1}` {
			t.Fatalf("metadata no canonicalizada: %s", string(e1.Payload.MetadataJSON))
		}
		if e1.Payload.CreatedAt.Nanosecond() != 123000 {
			t.Fatalf("created_at no truncado a microsegundos: %v", e1.Payload.CreatedAt)
		}

		e2, err := SignAuditEntry(AuditPayload{
			Version:      AuditVersionV1,
			ID:           testAuditID(2),
			OrgID:        testAuditOrgA,
			Seq:          2,
			ActorType:    "pat_personal",
			ActorID:      testAuditUserA,
			TokenID:      testAuditTokA,
			Action:       "commit.create",
			ResourceType: "branch",
			ResourceID:   "feature/sla",
			MetadataJSON: []byte(`{"ratio":1.50,"zero":-0.0}`),
			CreatedAt:    t2,
			PrevHash:     e1.EntryHash,
		}, kp2.PrivateKey)
		if err != nil {
			t.Fatalf("SignAuditEntry e2: %v", err)
		}

		keys := map[string]KeyRecord{
			kp1.KeyID: {KeyID: kp1.KeyID, PublicKey: kp1.PublicKey, RevokedAt: &revokedAt},
			kp2.KeyID: {KeyID: kp2.KeyID, PublicKey: kp2.PublicKey, RevokedAt: nil},
		}

		if err := VerifyAuditChain([]SignedAuditEntry{e1, e2}, keys); err != nil {
			t.Fatalf("cadena válida tras rotación falló: %v", err)
		}

		// En modo vivo, la clave revocada debe ser rechazada.
		assertInvalidSignature(t, VerifyAuditEntry(e1, keys[kp1.KeyID], VerifyOptions{Mode: VerifyModeLive}))

		// Anti-backdating: entrada emitida en o después de revoked_at debe fallar.
		badBackdated := e1
		badBackdated.Payload.CreatedAt = revokedAt
		badHash, err := HashAuditEntryV1(badBackdated.Payload)
		if err != nil {
			t.Fatalf("HashAuditEntryV1 badBackdated: %v", err)
		}
		badBackdated.EntryHash = badHash
		assertInvalidSignature(t, VerifyAuditEntry(badBackdated, keys[kp1.KeyID], VerifyOptions{
			Mode:             VerifyModeHistorical,
			ServerReceivedAt: &revokedAt,
		}))

		// Timestamp cero debe ser rechazado en modo histórico con clave revocada.
		zero := time.Time{}
		assertInvalidSignature(t, VerifyAuditEntry(e1, keys[kp1.KeyID], VerifyOptions{
			Mode:             VerifyModeHistorical,
			ServerReceivedAt: &zero,
		}))

		// Firma alterada o en mayúsculas debe fallar.
		tamperedSig := e2
		tamperedSig.SignatureHex = strings.ToUpper(e2.SignatureHex)
		assertInvalidSignature(t, VerifyAuditChain([]SignedAuditEntry{e1, tamperedSig}, keys))

		// Mutación de campo en e1 debe invalidar la cadena.
		tamperedPayload := e1
		tamperedPayload.Payload.Action = "pr.merge"
		assertInvalidSignature(t, VerifyAuditChain([]SignedAuditEntry{tamperedPayload, e2}, keys))

		// Enlace prev_hash roto debe fallar.
		brokenLink := e2
		brokenLink.Payload.PrevHash = strings.Repeat("0", 64)
		assertInvalidSignature(t, VerifyAuditChain([]SignedAuditEntry{e1, brokenLink}, keys))
	})
}

func TestRF4_CanonicalizeAuditMetadataEdges(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"vacio", "", "{}"},
		{"espacios", "   \n\t ", "{}"},
		{"numeros equivalentes", `{"a":1.0,"b":1,"c":1e0,"d":1.50,"e":-0.0,"f":0.00}`, `{"a":1,"b":1,"c":1,"d":1.5,"e":0,"f":0}`},
		{"html sin escapar", `{"html":"<b>ok & seguro</b>"}`, `{"html":"<b>ok & seguro</b>"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CanonicalizeAuditMetadata([]byte(tc.in))
			if err != nil {
				t.Fatalf("error inesperado: %v", err)
			}
			if string(got) != tc.want {
				t.Fatalf("obtuvimos %q, esperábamos %q", string(got), tc.want)
			}
		})
	}

	// Entradas inválidas (no-objeto o trailing tokens).
	for _, bad := range []string{`[]`, `"hola"`, `123`, `true`, `null`, `{}{}`} {
		_, err := CanonicalizeAuditMetadata([]byte(bad))
		assertInvalidSignature(t, err)
	}
}

func TestRF7_AuditProperties(t *testing.T) {
	t.Run("RF-7: Propiedades rapid de CanonicalizeAuditMetadata, HashAuditEntryV1, SignAuditEntry y VerifyAuditChain", func(t *testing.T) {
		kp1, err := GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair kp1: %v", err)
		}
		kp2, err := GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair kp2: %v", err)
		}

		rapid.Check(t, func(rt *rapid.T) {
			// 1. Idempotencia e invariancia de CanonicalizeAuditMetadata ante permutación de claves y números.
			keys := rapid.SliceOfNDistinct(rapid.StringMatching(`[a-z]{1,6}`), 0, 6, func(s string) string { return s }).Draw(rt, "keys")
			numVal := rapid.IntRange(-500, 500).Draw(rt, "numVal")
			numStr := fmt.Sprintf("%d", numVal)
			numEquiv := fmt.Sprintf("%d.0", numVal)
			if numVal == 0 {
				numEquiv = "-0.00"
			}

			var partsA, partsB []string
			for i, k := range keys {
				if i%2 == 0 {
					partsA = append(partsA, fmt.Sprintf("%q:%s", k, numStr))
					partsB = append(partsB, fmt.Sprintf("%q : %s", k, numEquiv))
				} else {
					strVal := rapid.StringMatching(`[a-z0-9 _&<>]{0,10}`).Draw(rt, "strVal")
					b, _ := json.Marshal(strVal)
					partsA = append(partsA, fmt.Sprintf("%q:%s", k, string(b)))
					partsB = append(partsB, fmt.Sprintf("%q : %s", k, string(b)))
				}
			}
			// Invertir orden en B.
			for i, j := 0, len(partsB)-1; i < j; i, j = i+1, j-1 {
				partsB[i], partsB[j] = partsB[j], partsB[i]
			}

			rawA := []byte("{" + strings.Join(partsA, ",") + "}")
			rawB := []byte(" { " + strings.Join(partsB, " , ") + " } ")

			canonA, err := CanonicalizeAuditMetadata(rawA)
			if err != nil {
				rt.Fatalf("CanonicalizeAuditMetadata(A): %v", err)
			}
			canonB, err := CanonicalizeAuditMetadata(rawB)
			if err != nil {
				rt.Fatalf("CanonicalizeAuditMetadata(B): %v", err)
			}
			if !bytes.Equal(canonA, canonB) {
				rt.Fatalf("canonicalización no invariante: A=%s B=%s", canonA, canonB)
			}
			canonA2, err := CanonicalizeAuditMetadata(canonA)
			if err != nil || !bytes.Equal(canonA, canonA2) {
				rt.Fatalf("canonicalización no idempotente: %s vs %s (err=%v)", canonA, canonA2, err)
			}

			// 2. Cadenas de longitud arbitraria con rotación de clave y zonas horarias distintas.
			n := rapid.IntRange(1, 8).Draw(rt, "chainLen")
			split := rapid.IntRange(0, n).Draw(rt, "rotateAt")
			baseTime := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)

			entries := make([]SignedAuditEntry, 0, n)
			prevHash := ""
			var kp1RevokedAt *time.Time
			for i := 1; i <= n; i++ {
				offsetHours := rapid.IntRange(-12, 12).Draw(rt, "tzOffset")
				subNanos := rapid.IntRange(0, 999999).Draw(rt, "subNanos")
				ts := baseTime.Add(time.Duration(i)*time.Minute + time.Duration(subNanos)).In(time.FixedZone("Z", offsetHours*3600))
				signer := kp1.PrivateKey
				if i > split {
					if kp1RevokedAt == nil {
						r := ts.UTC().Truncate(time.Microsecond)
						kp1RevokedAt = &r
					}
					signer = kp2.PrivateKey
				}

				action := rapid.SampledFrom([]string{"org.create", "pr.approve", "pr.merge", "pat.revoke"}).Draw(rt, "action")
				signed, err := SignAuditEntry(AuditPayload{
					Version:      AuditVersionV1,
					ID:           testAuditID(int64(i)),
					OrgID:        testAuditOrgA,
					Seq:          int64(i),
					ActorType:    "system",
					Action:       action,
					ResourceType: "organization",
					ResourceID:   testAuditOrgA,
					MetadataJSON: rawA,
					CreatedAt:    ts,
					PrevHash:     prevHash,
				}, signer)
				if err != nil {
					rt.Fatalf("SignAuditEntry i=%d: %v", i, err)
				}
				entries = append(entries, signed)
				prevHash = signed.EntryHash
			}

			keyMap := map[string]KeyRecord{
				kp1.KeyID: {KeyID: kp1.KeyID, PublicKey: kp1.PublicKey, RevokedAt: kp1RevokedAt},
				kp2.KeyID: {KeyID: kp2.KeyID, PublicKey: kp2.PublicKey, RevokedAt: nil},
			}
			if err := VerifyAuditChain(entries, keyMap); err != nil {
				rt.Fatalf("VerifyAuditChain rechazó cadena válida: %v", err)
			}

			// Mutación de campo siempre detectada.
			idx := rapid.IntRange(0, n-1).Draw(rt, "mutateIdx")
			mutated := make([]SignedAuditEntry, len(entries))
			copy(mutated, entries)
			mutated[idx].Payload.Action = "mutated.action"
			if err := VerifyAuditChain(mutated, keyMap); err == nil {
				rt.Fatalf("VerifyAuditChain no detectó mutación en idx=%d", idx)
			}

			// Duplicación de eslabón siempre detectada.
			dup := make([]SignedAuditEntry, len(entries)+1)
			copy(dup, entries[:idx+1])
			dup[idx+1] = entries[idx]
			copy(dup[idx+2:], entries[idx+1:])
			if err := VerifyAuditChain(dup, keyMap); err == nil {
				rt.Fatalf("VerifyAuditChain no detectó duplicación en idx=%d", idx)
			}

			// Borrado o reordenamiento siempre detectado cuando len >= 2.
			if n >= 2 {
				dropped := append([]SignedAuditEntry{}, entries[1:]...)
				if err := VerifyAuditChain(dropped, keyMap); err == nil {
					rt.Fatalf("VerifyAuditChain no detectó borrado del primer eslabón")
				}

				swapped := make([]SignedAuditEntry, len(entries))
				copy(swapped, entries)
				swapped[0], swapped[1] = swapped[1], swapped[0]
				if err := VerifyAuditChain(swapped, keyMap); err == nil {
					rt.Fatalf("VerifyAuditChain no detectó reordenamiento")
				}
			}
		})
	})
}
