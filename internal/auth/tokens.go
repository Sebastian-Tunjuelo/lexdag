package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
)

const (
	// SessionCookieName es el nombre canónico de la cookie opaca de sesión humana.
	SessionCookieName = "lexdag_session"
	// PATPrefixPersonal identifica tokens personales emitidos para usuarios humanos.
	PATPrefixPersonal = "lxd_pat_"
	// PATPrefixAgent identifica tokens tipados emitidos para agentes automatizados.
	PATPrefixAgent = "lxd_agt_"

	opaqueTokenBytes = 32
	patPrefixLength  = 12
)

// GenerateOpaqueToken genera un token aleatorio de 32 bytes (base64.RawURLEncoding)
// y su digest SHA-256 de 32 bytes para persistencia segura en base de datos.
func GenerateOpaqueToken() (raw string, hash []byte, err error) {
	buf := make([]byte, opaqueTokenBytes)
	if _, err = rand.Read(buf); err != nil {
		return "", nil, fmt.Errorf("auth: error al generar token aleatorio: %w", err)
	}
	raw = base64.RawURLEncoding.EncodeToString(buf)
	return raw, HashToken(raw), nil
}

// GeneratePAT genera un Personal Access Token con prefijo lxd_pat_ o lxd_agt_,
// devuelve el valor en texto plano (para mostrarse una sola vez), su prefijo de 12 caracteres
// y su hash SHA-256 de 32 bytes.
func GeneratePAT(kind governance.TokenKind) (raw, prefix string, hash []byte, err error) {
	var kindPrefix string
	switch kind {
	case governance.TokenKindPersonal:
		kindPrefix = PATPrefixPersonal
	case governance.TokenKindAgent:
		kindPrefix = PATPrefixAgent
	default:
		return "", "", nil, fmt.Errorf("auth: tipo de PAT inválido: %q", kind)
	}

	buf := make([]byte, opaqueTokenBytes)
	if _, err = rand.Read(buf); err != nil {
		return "", "", nil, fmt.Errorf("auth: error al generar PAT aleatorio: %w", err)
	}
	raw = kindPrefix + base64.RawURLEncoding.EncodeToString(buf)
	prefix = raw[:patPrefixLength]
	return raw, prefix, HashToken(raw), nil
}

// HashToken calcula el SHA-256 de 32 bytes de un token en texto plano.
func HashToken(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}
