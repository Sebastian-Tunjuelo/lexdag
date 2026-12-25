package dag

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

// AuditVersionV1 identifica el esquema canónico v1 de entradas en audit_logs.
const AuditVersionV1 uint16 = 1

const (
	auditHashDomain = "lexdag-audit-v1"
	auditSigDomain  = "lexdag-audit-sig-v1"
	auditTimeLayout = "2006-01-02T15:04:05.000000Z"
)

// AuditPayload agrupa los campos canónicos cubiertos por el hash y firma Ed25519 de audit_logs.
type AuditPayload struct {
	Version      uint16
	ID           string // UUID canónico
	OrgID        string // UUID canónico
	Seq          int64  // >= 1
	ActorType    string // "user" | "pat_personal" | "pat_agent" | "system"
	ActorID      string // UUID opaco o "" si ActorType == "system"
	TokenID      string // UUID de PAT o "" si no aplica
	Action       string
	ResourceType string
	ResourceID   string
	MetadataJSON []byte    // objeto JSON (se canonicaliza)
	CreatedAt    time.Time // UTC truncado a microsegundos
	PrevHash     string    // "" para seq == 1; 64 hex minúsculas para seq > 1
}

// SignedAuditEntry agrupa el payload canónico, su hash encadenado y la firma Ed25519 del servidor.
type SignedAuditEntry struct {
	Payload      AuditPayload
	EntryHash    string
	ServerKeyID  string
	SignatureHex string
}

// CanonicalizeAuditMetadata normaliza un objeto JSON de metadatos para que sea idempotente
// y estable frente a permutaciones de claves, espacios y round-trips con PostgreSQL jsonb.
func CanonicalizeAuditMetadata(raw []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return []byte("{}"), nil
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()

	var val any
	if err := dec.Decode(&val); err != nil {
		return nil, newDomainError(ErrCodeInvalidSignature, "metadata JSON inválida en auditoría", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, newDomainError(ErrCodeInvalidSignature, "metadata JSON contiene datos adicionales inesperados", nil)
	}

	obj, ok := val.(map[string]any)
	if !ok {
		return nil, newDomainError(ErrCodeInvalidSignature, "metadata de auditoría debe ser un objeto JSON", nil)
	}

	var buf bytes.Buffer
	if err := writeCanonicalJSONValue(&buf, obj); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeCanonicalJSONValue(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case json.Number:
		norm, err := normalizeJSONNumber(x.String())
		if err != nil {
			return err
		}
		buf.WriteString(norm)
	case string:
		writeJSONString(buf, x)
	case []any:
		buf.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonicalJSONValue(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJSONString(buf, k)
			buf.WriteByte(':')
			if err := writeCanonicalJSONValue(buf, x[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("tipo JSON no soportado en metadata: %T", v), nil)
	}
	return nil
}

func writeJSONString(buf *bytes.Buffer, s string) {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	out := bytes.TrimSuffix(tmp.Bytes(), []byte("\n"))
	buf.Write(out)
}

// normalizeJSONNumber canonicaliza números JSON de forma puramente sintáctica
// (sin float64) para igualar representaciones equivalentes como 1.0 == 1 == 1e0,
// 1.50 == 1.5 y -0.0 == 0, coincidiendo con round-trips en PostgreSQL jsonb.
func normalizeJSONNumber(s string) (string, error) {
	if s == "" {
		return "", newDomainError(ErrCodeInvalidSignature, "número JSON vacío", nil)
	}
	neg := false
	rest := s
	if rest[0] == '-' {
		neg = true
		rest = rest[1:]
	}
	if rest == "" {
		return "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("número JSON inválido: %q", s), nil)
	}

	var mantissaPart, expPart string
	if idx := strings.IndexAny(rest, "eE"); idx >= 0 {
		mantissaPart = rest[:idx]
		expPart = rest[idx+1:]
	} else {
		mantissaPart = rest
	}

	exp := 0
	if expPart != "" {
		parsed, err := strconv.Atoi(expPart)
		if err != nil {
			return "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("exponente JSON inválido en %q", s), err)
		}
		exp = parsed
	}

	var intPart, fracPart string
	if dot := strings.IndexByte(mantissaPart, '.'); dot >= 0 {
		intPart = mantissaPart[:dot]
		fracPart = mantissaPart[dot+1:]
	} else {
		intPart = mantissaPart
	}
	if intPart == "" {
		return "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("parte entera ausente en número JSON %q", s), nil)
	}
	for i := range len(intPart) {
		if intPart[i] < '0' || intPart[i] > '9' {
			return "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("dígito inválido en número JSON %q", s), nil)
		}
	}
	for i := range len(fracPart) {
		if fracPart[i] < '0' || fracPart[i] > '9' {
			return "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("dígito fraccionario inválido en número JSON %q", s), nil)
		}
	}

	digits := intPart + fracPart
	exp -= len(fracPart)

	// Eliminar ceros iniciales.
	digits = strings.TrimLeft(digits, "0")
	if digits == "" {
		return "0", nil
	}

	// Eliminar ceros finales incrementando el exponente.
	trimmed := strings.TrimRight(digits, "0")
	exp += len(digits) - len(trimmed)
	digits = trimmed

	var out strings.Builder
	if neg {
		out.WriteByte('-')
	}

	switch {
	case exp >= 0:
		// Entero exacto con ceros finales si no es excesivamente grande.
		if exp <= 20 {
			out.WriteString(digits)
			out.WriteString(strings.Repeat("0", exp))
			return out.String(), nil
		}
		// Notación científica canónica.
		writeScientific(&out, digits, exp)
	case -exp < len(digits):
		split := len(digits) + exp
		out.WriteString(digits[:split])
		out.WriteByte('.')
		out.WriteString(digits[split:])
	default:
		leadingZeros := -exp - len(digits)
		if leadingZeros <= 6 {
			out.WriteString("0.")
			out.WriteString(strings.Repeat("0", leadingZeros))
			out.WriteString(digits)
			return out.String(), nil
		}
		writeScientific(&out, digits, exp)
	}

	return out.String(), nil
}

func writeScientific(out *strings.Builder, digits string, exp int) {
	sciExp := exp + len(digits) - 1
	out.WriteByte(digits[0])
	if len(digits) > 1 {
		out.WriteByte('.')
		out.WriteString(digits[1:])
	}
	out.WriteByte('e')
	if sciExp >= 0 {
		out.WriteByte('+')
	}
	out.WriteString(strconv.Itoa(sciExp))
}

func isLowerHexLen(s string, want int) bool {
	if len(s) != want {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func isCanonicalUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := range 36 {
		switch i {
		case 8, 13, 18, 23:
			if s[i] != '-' {
				return false
			}
		default:
			c := s[i]
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false
			}
		}
	}
	return true
}

func validateAuditPayload(p AuditPayload) ([]byte, string, error) {
	if p.Version != AuditVersionV1 {
		return nil, "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("versión de auditoría no soportada: %d", p.Version), nil)
	}
	if !isCanonicalUUID(p.ID) {
		return nil, "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("id de auditoría no es UUID canónico: %q", p.ID), nil)
	}
	if !isCanonicalUUID(p.OrgID) {
		return nil, "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("organization_id de auditoría no es UUID canónico: %q", p.OrgID), nil)
	}
	if p.Seq < 1 {
		return nil, "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("secuencia de auditoría inválida: %d", p.Seq), nil)
	}
	switch p.ActorType {
	case "system":
		if p.ActorID != "" || p.TokenID != "" {
			return nil, "", newDomainError(ErrCodeInvalidSignature, "actor_type system no debe incluir actor_id ni token_id", nil)
		}
	case "user":
		if !isCanonicalUUID(p.ActorID) || p.TokenID != "" {
			return nil, "", newDomainError(ErrCodeInvalidSignature, "actor_type user exige actor_id UUID canónico y token_id vacío", nil)
		}
	case "pat_personal", "pat_agent":
		if !isCanonicalUUID(p.ActorID) || !isCanonicalUUID(p.TokenID) {
			return nil, "", newDomainError(ErrCodeInvalidSignature, "actor_type PAT exige actor_id y token_id UUID canónicos", nil)
		}
	default:
		return nil, "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("actor_type desconocido: %q", p.ActorType), nil)
	}
	if strings.TrimSpace(p.Action) == "" {
		return nil, "", newDomainError(ErrCodeInvalidSignature, "action de auditoría vacía", nil)
	}
	if strings.TrimSpace(p.ResourceType) == "" {
		return nil, "", newDomainError(ErrCodeInvalidSignature, "resource_type de auditoría vacío", nil)
	}
	if strings.TrimSpace(p.ResourceID) == "" {
		return nil, "", newDomainError(ErrCodeInvalidSignature, "resource_id de auditoría vacío", nil)
	}
	if p.CreatedAt.IsZero() {
		return nil, "", newDomainError(ErrCodeInvalidSignature, "created_at de auditoría no puede ser cero", nil)
	}
	if p.Seq == 1 && p.PrevHash != "" {
		return nil, "", newDomainError(ErrCodeInvalidSignature, "prev_hash debe ser vacío cuando seq == 1", nil)
	}
	if p.Seq > 1 && !isLowerHexLen(p.PrevHash, 64) {
		return nil, "", newDomainError(ErrCodeInvalidSignature, "prev_hash debe ser SHA-256 hex minúsculas de 64 caracteres cuando seq > 1", nil)
	}

	canonMeta, err := CanonicalizeAuditMetadata(p.MetadataJSON)
	if err != nil {
		return nil, "", err
	}
	ts := p.CreatedAt.UTC().Truncate(time.Microsecond).Format(auditTimeLayout)
	return canonMeta, ts, nil
}

// HashAuditEntryV1 calcula el hash canónico SHA-256 encadenado de una entrada de auditoría v1.
func HashAuditEntryV1(payload AuditPayload) (string, error) {
	canonMeta, ts, err := validateAuditPayload(payload)
	if err != nil {
		return "", err
	}

	h := sha256.New()
	writeField(h, auditHashDomain)
	writeUint64(h, uint64(payload.Version))
	writeField(h, payload.ID)
	writeField(h, payload.OrgID)
	writeUint64(h, uint64(payload.Seq)) // #nosec G115 -- validado payload.Seq >= 1 en validateAuditPayload
	writeField(h, payload.ActorType)
	writeField(h, payload.ActorID)
	writeField(h, payload.TokenID)
	writeField(h, payload.Action)
	writeField(h, payload.ResourceType)
	writeField(h, payload.ResourceID)
	writeBytes(h, canonMeta)
	writeField(h, ts)
	writeField(h, payload.PrevHash)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HashAuditEntry despacha el cálculo de hash según la versión de auditoría (soporte permanente v*).
func HashAuditEntry(payload AuditPayload) (string, error) {
	switch payload.Version {
	case AuditVersionV1:
		return HashAuditEntryV1(payload)
	default:
		return "", newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("versión de auditoría no soportada: %d", payload.Version), nil)
	}
}

func auditSignMessage(entryHash string) []byte {
	buf := make([]byte, 0, 8+len(auditSigDomain)+8+len(entryHash))
	var lenBuf [8]byte

	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(auditSigDomain)))
	buf = append(buf, lenBuf[:]...)
	buf = append(buf, auditSigDomain...)

	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(entryHash)))
	buf = append(buf, lenBuf[:]...)
	buf = append(buf, entryHash...)
	return buf
}

// SignAuditEntry canonicaliza metadata/created_at, calcula EntryHash y firma con Ed25519
// usando separación de dominio lexdag-audit-sig-v1.
func SignAuditEntry(payload AuditPayload, priv ed25519.PrivateKey) (SignedAuditEntry, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return SignedAuditEntry{}, newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("tamaño de clave privada inválido: %d", len(priv)), nil)
	}
	canonMeta, _, err := validateAuditPayload(payload)
	if err != nil {
		return SignedAuditEntry{}, err
	}

	normalized := payload
	normalized.MetadataJSON = canonMeta
	normalized.CreatedAt = payload.CreatedAt.UTC().Truncate(time.Microsecond)

	entryHash, err := HashAuditEntry(normalized)
	if err != nil {
		return SignedAuditEntry{}, err
	}

	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return SignedAuditEntry{}, newDomainError(ErrCodeInvalidSignature, "no se pudo derivar la clave pública Ed25519", nil)
	}
	keyID, err := KeyID(pub)
	if err != nil {
		return SignedAuditEntry{}, err
	}

	sig := ed25519.Sign(priv, auditSignMessage(entryHash))
	return SignedAuditEntry{
		Payload:      normalized,
		EntryHash:    entryHash,
		ServerKeyID:  keyID,
		SignatureHex: hex.EncodeToString(sig),
	}, nil
}

// VerifyAuditEntry verifica key_id, política anti-backdating, recomputo de hash y firma Ed25519.
func VerifyAuditEntry(entry SignedAuditEntry, key KeyRecord, opts VerifyOptions) error {
	if opts.Mode != VerifyModeLive && opts.Mode != VerifyModeHistorical {
		return newDomainError(ErrCodeInvalidSignature, "modo de verificación desconocido", nil)
	}

	expectedKeyID, err := KeyID(key.PublicKey)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(expectedKeyID), []byte(key.KeyID)) != 1 {
		return newDomainError(ErrCodeInvalidSignature, "key_id del registro no coincide con la clave pública del servidor", nil)
	}
	if subtle.ConstantTimeCompare([]byte(expectedKeyID), []byte(entry.ServerKeyID)) != 1 {
		return newDomainError(ErrCodeInvalidSignature, "server_key_id de auditoría no coincide con la clave pública", nil)
	}

	if key.RevokedAt != nil {
		if opts.Mode == VerifyModeLive {
			return newDomainError(ErrCodeInvalidSignature, "la clave del servidor fue revocada", nil)
		}
		if opts.ServerReceivedAt == nil || opts.ServerReceivedAt.IsZero() || key.RevokedAt.IsZero() || !opts.ServerReceivedAt.Before(*key.RevokedAt) {
			return newDomainError(ErrCodeInvalidSignature, "la clave del servidor estaba revocada al emitir la entrada de auditoría", nil)
		}
	}

	expectedHash, err := HashAuditEntry(entry.Payload)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(entry.EntryHash), []byte(expectedHash)) != 1 {
		return newDomainError(ErrCodeInvalidSignature, "entry_hash no coincide con el payload recomputado", nil)
	}

	if len(entry.SignatureHex) != ed25519.SignatureSize*2 {
		return newDomainError(ErrCodeInvalidSignature, "longitud de firma hexadecimal de auditoría inválida", nil)
	}
	sig, err := hex.DecodeString(entry.SignatureHex)
	if err != nil {
		return newDomainError(ErrCodeInvalidSignature, "firma hexadecimal de auditoría inválida", err)
	}
	if hex.EncodeToString(sig) != entry.SignatureHex {
		return newDomainError(ErrCodeInvalidSignature, "la firma hexadecimal de auditoría debe estar en minúsculas canónicas", nil)
	}

	if !ed25519.Verify(key.PublicKey, auditSignMessage(expectedHash), sig) {
		return newDomainError(ErrCodeInvalidSignature, "firma Ed25519 de auditoría inválida", nil)
	}
	return nil
}

// VerifyAuditChain valida la integridad completa de una cadena de auditoría de una organización:
// mismo OrgID, secuencia estricta 1..N, enlace prev_hash y verificación histórica Ed25519 por server_key_id.
func VerifyAuditChain(entries []SignedAuditEntry, keysByID map[string]KeyRecord) error {
	if len(entries) == 0 {
		return nil
	}

	orgID := entries[0].Payload.OrgID
	prevHash := ""
	for i, entry := range entries {
		wantSeq := int64(i + 1)
		if entry.Payload.OrgID != orgID {
			return newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("mezcla de organizaciones en cadena de auditoría en seq=%d", wantSeq), nil)
		}
		if entry.Payload.Seq != wantSeq {
			return newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("salto o duplicado en secuencia de auditoría: esperada=%d, recibida=%d", wantSeq, entry.Payload.Seq), nil)
		}
		if i == 0 {
			if entry.Payload.PrevHash != "" {
				return newDomainError(ErrCodeInvalidSignature, "la primera entrada (seq=1) debe tener prev_hash vacío", nil)
			}
		} else if subtle.ConstantTimeCompare([]byte(entry.Payload.PrevHash), []byte(prevHash)) != 1 {
			return newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("enlace prev_hash roto en seq=%d", wantSeq), nil)
		}

		key, ok := keysByID[entry.ServerKeyID]
		if !ok {
			return newDomainError(ErrCodeInvalidSignature, fmt.Sprintf("clave de servidor desconocida %q en seq=%d", entry.ServerKeyID, wantSeq), nil)
		}
		ts := entry.Payload.CreatedAt.UTC().Truncate(time.Microsecond)
		if err := VerifyAuditEntry(entry, key, VerifyOptions{
			Mode:             VerifyModeHistorical,
			ServerReceivedAt: &ts,
		}); err != nil {
			return err
		}
		prevHash = entry.EntryHash
	}
	return nil
}
