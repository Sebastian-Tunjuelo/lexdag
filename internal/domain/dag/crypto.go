package dag

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"time"
)

// KeyPair agrupa un par de claves Ed25519 y su fingerprint determinístico KeyID.
type KeyPair struct {
	KeyID      string
	PublicKey  ed25519.PublicKey
	PrivateKey ed25519.PrivateKey
}

// KeyRecord representa una clave pública registrada con fecha de revocación opcional.
type KeyRecord struct {
	KeyID     string
	PublicKey ed25519.PublicKey
	RevokedAt *time.Time
}

// SignedCommit agrupa el payload canónico, su hash y la firma Ed25519 separada por dominio.
type SignedCommit struct {
	Payload      CommitPayload
	CommitHash   string
	KeyID        string
	SignatureHex string
}

// VerifyMode controla si la verificación aplica política en vivo o histórica sobre claves revocadas.
type VerifyMode int

const (
	// VerifyModeLive rechaza siempre cualquier clave revocada.
	VerifyModeLive VerifyMode = iota
	// VerifyModeHistorical admite claves revocadas solo si ServerReceivedAt < RevokedAt.
	VerifyModeHistorical
)

// VerifyOptions configura la verificación criptográfica anti-backdating.
type VerifyOptions struct {
	Mode             VerifyMode
	ServerReceivedAt *time.Time
}

// KeyID calcula el identificador SHA-256 hex determinístico de una clave pública Ed25519.
func KeyID(pub ed25519.PublicKey) (string, error) {
	if len(pub) != ed25519.PublicKeySize {
		return "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("tamaño de clave pública inválido: %d", len(pub)), nil)
	}
	h := sha256.New()
	writeField(h, "lexdag-key-v1")
	writeBytes(h, pub)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// GenerateKeyPair genera un par de claves Ed25519 usando randReader (o crypto/rand.Reader si es nil).
func GenerateKeyPair(randReader io.Reader) (KeyPair, error) {
	if randReader == nil {
		randReader = rand.Reader
	}
	pub, priv, err := ed25519.GenerateKey(randReader)
	if err != nil {
		return KeyPair{}, newDomainError(ErrCodeInvalidSignature, "no se pudo generar el par de claves Ed25519", err)
	}
	id, err := KeyID(pub)
	if err != nil {
		return KeyPair{}, err
	}
	return KeyPair{
		KeyID:      id,
		PublicKey:  pub,
		PrivateKey: priv,
	}, nil
}

func commitSignMessage(commitHash string) []byte {
	const domainTag = "lexdag-sig-v1"
	buf := make([]byte, 0, 8+len(domainTag)+8+len(commitHash))
	var lenBuf [8]byte

	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(domainTag)))
	buf = append(buf, lenBuf[:]...)
	buf = append(buf, domainTag...)

	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(commitHash)))
	buf = append(buf, lenBuf[:]...)
	buf = append(buf, commitHash...)
	return buf
}

// SignCommit calcula CommitHash, firma el mensaje separado por dominio y devuelve SignedCommit.
func SignCommit(payload CommitPayload, priv ed25519.PrivateKey) (SignedCommit, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return SignedCommit{}, newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("tamaño de clave privada inválido: %d", len(priv)), nil)
	}
	commitHash, err := HashCommit(payload)
	if err != nil {
		return SignedCommit{}, err
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return SignedCommit{}, newDomainError(ErrCodeInvalidSignature, "no se pudo derivar la clave pública Ed25519", nil)
	}
	id, err := KeyID(pub)
	if err != nil {
		return SignedCommit{}, err
	}

	sig := ed25519.Sign(priv, commitSignMessage(commitHash))

	payloadCopy := payload
	if payload.ParentHashes != nil {
		payloadCopy.ParentHashes = make([]string, len(payload.ParentHashes))
		copy(payloadCopy.ParentHashes, payload.ParentHashes)
	}

	return SignedCommit{
		Payload:      payloadCopy,
		CommitHash:   commitHash,
		KeyID:        id,
		SignatureHex: hex.EncodeToString(sig),
	}, nil
}

// VerifyCommit verifica versión, hash canónico, key_id, política anti-backdating y firma Ed25519.
func VerifyCommit(sc SignedCommit, key KeyRecord, opts VerifyOptions) error {
	if opts.Mode != VerifyModeLive && opts.Mode != VerifyModeHistorical {
		return newDomainError(ErrCodeInvalidSignature, "modo de verificación desconocido", nil)
	}

	expectedKeyID, err := KeyID(key.PublicKey)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(expectedKeyID), []byte(key.KeyID)) != 1 {
		return newDomainError(ErrCodeInvalidSignature, "key_id del registro no coincide con la clave pública", nil)
	}
	if subtle.ConstantTimeCompare([]byte(expectedKeyID), []byte(sc.KeyID)) != 1 {
		return newDomainError(ErrCodeInvalidSignature, "key_id de la confirmación no coincide con la clave pública", nil)
	}

	if key.RevokedAt != nil {
		if opts.Mode == VerifyModeLive {
			return newDomainError(ErrCodeInvalidSignature, "la clave de firma fue revocada", nil)
		}
		if opts.ServerReceivedAt == nil || opts.ServerReceivedAt.IsZero() || key.RevokedAt.IsZero() || !opts.ServerReceivedAt.Before(*key.RevokedAt) {
			return newDomainError(ErrCodeInvalidSignature, "la clave estaba revocada en el momento de recepción del servidor", nil)
		}
	}

	expectedHash, err := HashCommit(sc.Payload)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(sc.CommitHash), []byte(expectedHash)) != 1 {
		return newDomainError(ErrCodeInvalidSignature, "commit_hash no coincide con el payload recomputado", nil)
	}

	if len(sc.SignatureHex) != ed25519.SignatureSize*2 {
		return newDomainError(ErrCodeInvalidSignature, "longitud de firma hexadecimal inválida", nil)
	}
	sig, err := hex.DecodeString(sc.SignatureHex)
	if err != nil {
		return newDomainError(ErrCodeInvalidSignature, "firma hexadecimal inválida", err)
	}
	if hex.EncodeToString(sig) != sc.SignatureHex {
		return newDomainError(ErrCodeInvalidSignature, "la firma hexadecimal debe estar en minúsculas canónicas", nil)
	}

	if !ed25519.Verify(key.PublicKey, commitSignMessage(expectedHash), sig) {
		return newDomainError(ErrCodeInvalidSignature, "firma Ed25519 inválida", nil)
	}
	return nil
}
