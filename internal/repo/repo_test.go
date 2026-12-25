package repo

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
)

func TestRF2_ParsePublicKeyInputAndValidators(t *testing.T) {
	t.Run("RF-2: ParsePublicKeyInput acepta PEM PKIX y hex de 64 chars y rechaza entradas inválidas", func(t *testing.T) {
		kp, err := dag.GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair: %v", err)
		}
		pemPub, err := EncodePublicKeyPEM(kp.PublicKey)
		if err != nil {
			t.Fatalf("EncodePublicKeyPEM: %v", err)
		}

		pubFromPEM, idFromPEM, err := ParsePublicKeyInput(pemPub)
		if err != nil {
			t.Fatalf("ParsePublicKeyInput(PEM): %v", err)
		}
		if idFromPEM != kp.KeyID || !ed25519.PublicKey.Equal(pubFromPEM, kp.PublicKey) {
			t.Fatalf("discrepancia en clave PEM: id=%s want=%s", idFromPEM, kp.KeyID)
		}

		hexLower := hex.EncodeToString(kp.PublicKey)
		pubFromHex, idFromHex, err := ParsePublicKeyInput(hexLower)
		if err != nil {
			t.Fatalf("ParsePublicKeyInput(hex): %v", err)
		}
		if idFromHex != kp.KeyID || !ed25519.PublicKey.Equal(pubFromHex, kp.PublicKey) {
			t.Fatalf("discrepancia en clave hex: id=%s want=%s", idFromHex, kp.KeyID)
		}

		pubFromUpper, idFromUpper, err := ParsePublicKeyInput(strings.ToUpper(hexLower))
		if err != nil || idFromUpper != kp.KeyID || !ed25519.PublicKey.Equal(pubFromUpper, kp.PublicKey) {
			t.Fatalf("ParsePublicKeyInput(hex upper) falló: %v", err)
		}

		for _, bad := range []string{"", "no-es-clave", "abcd", "-----BEGIN PUBLIC KEY-----\ninvalido\n-----END PUBLIC KEY-----", pemPub + "\nextra"} {
			_, _, badErr := ParsePublicKeyInput(bad)
			var repoErr *Error
			if !errors.As(badErr, &repoErr) || repoErr.Code != dag.ErrCodeInvalidSignature || repoErr.Status != 400 {
				t.Fatalf("esperaba 400 INVALID_SIGNATURE para %q, obtuve %v", bad, badErr)
			}
		}
	})

	t.Run("RF-3/RF-4: IsValidRepoSlug y IsValidBranchName validan reglas de un solo segmento URL", func(t *testing.T) {
		for _, okSlug := range []string{"csa-cloud", "nda_2026", "a", "sla01"} {
			if !IsValidRepoSlug(okSlug) {
				t.Fatalf("slug válido rechazado: %q", okSlug)
			}
		}
		for _, badSlug := range []string{"", "Mayus", "-inicio", "con/barra", "con espacio", strings.Repeat("a", 65)} {
			if IsValidRepoSlug(badSlug) {
				t.Fatalf("slug inválido aceptado: %q", badSlug)
			}
		}

		for _, okBranch := range []string{"main", "feat-1", "release.2026_1", "borrador-v1.2"} {
			if !IsValidBranchName(okBranch) {
				t.Fatalf("rama válida rechazada: %q", okBranch)
			}
		}
		for _, badBranch := range []string{"", "feat/sub", "rama..doble", "rama.", "-rama", "Mayus", strings.Repeat("b", 129)} {
			if IsValidBranchName(badBranch) {
				t.Fatalf("rama inválida aceptada: %q", badBranch)
			}
		}
	})
}
