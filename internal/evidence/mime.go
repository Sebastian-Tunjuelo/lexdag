package evidence

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxFilenameRunes = 255
	maxURLLength     = 2048
	sniffSize        = 512
	scanChunkSize    = 32 * 1024
)

var allowedBinaryMIMEs = map[string]struct{}{
	"application/pdf": {},
	"image/png":       {},
	"image/jpeg":      {},
	"image/webp":      {},
}

var forbiddenTextExt = map[string]struct{}{
	".html":  {},
	".htm":   {},
	".xhtml": {},
	".svg":   {},
	".js":    {},
	".mjs":   {},
	".cjs":   {},
	".xml":   {},
}

var forbiddenDeclaredMIMEs = map[string]struct{}{
	"text/html":              {},
	"application/xhtml+xml":  {},
	"image/svg+xml":          {},
	"application/javascript": {},
	"text/javascript":        {},
	"text/xml":               {},
	"application/xml":        {},
}

var forbiddenActiveMarkers = [][]byte{
	[]byte("<script"),
	[]byte("<!doctype html"),
	[]byte("<html"),
	[]byte("<svg"),
	[]byte("<iframe"),
	[]byte("<object"),
	[]byte("<embed"),
	[]byte("<?xml"),
	[]byte("javascript:"),
}

// DetectAndValidateMIME inspecciona el archivo temporal real y devuelve el MIME canónico permitido
// según la regla determinística de SPEC-09 §4. Nunca confía ciegamente en la cabecera del cliente.
func DetectAndValidateMIME(tmp *os.File, declaredContentType, filename string) (string, error) {
	if tmp == nil {
		return "", errValidation("archivo de evidencia no disponible")
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return "", errInternal("no se pudo rebobinar el archivo temporal", err)
	}
	defer func() {
		_, _ = tmp.Seek(0, io.SeekStart)
	}()

	header := make([]byte, sniffSize)
	n, err := io.ReadFull(tmp, header)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", errInternal("error al inspeccionar encabezado del archivo", err)
	}
	if n == 0 {
		return "", errValidation("el archivo de evidencia está vacío")
	}
	header = header[:n]

	detected := canonicalMediaType(http.DetectContentType(header))
	declared := canonicalMediaType(declaredContentType)

	// Rechazar tipos activos aunque la heurística los haya clasificado como text/plain.
	if _, bad := forbiddenDeclaredMIMEs[declared]; bad {
		return "", errValidation("tipo de archivo no permitido por seguridad: " + declared)
	}

	if _, ok := allowedBinaryMIMEs[detected]; ok {
		return detected, nil
	}

	if detected != "text/plain" {
		return "", errValidation(fmt.Sprintf("tipo de archivo detectado %q no está en la lista blanca", detected))
	}

	ext := strings.ToLower(filepath.Ext(SanitizeFilename(filename)))
	if _, bad := forbiddenTextExt[ext]; bad {
		return "", errValidation(fmt.Sprintf("extensión %q no permitida para evidencias", ext))
	}

	if err := validatePlainTextStream(tmp); err != nil {
		return "", err
	}

	if declared == "application/json" || ext == ".json" {
		if err := validateJSONStream(tmp); err != nil {
			return "", errValidation("el contenido declarado como JSON no es válido")
		}
		return "application/json", nil
	}
	if declared == "text/markdown" || ext == ".md" || ext == ".markdown" {
		return "text/markdown", nil
	}
	if declared == "text/csv" || ext == ".csv" {
		return "text/csv", nil
	}
	return "text/plain", nil
}

func canonicalMediaType(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	mediaType, _, err := mime.ParseMediaType(trimmed)
	if err != nil {
		if semi := strings.IndexByte(trimmed, ';'); semi >= 0 {
			trimmed = trimmed[:semi]
		}
		return strings.ToLower(strings.TrimSpace(trimmed))
	}
	return strings.ToLower(strings.TrimSpace(mediaType))
}

func validatePlainTextStream(tmp *os.File) error {
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return errInternal("no se pudo leer el archivo textual", err)
	}

	const maxMarkerOverlap = 32
	buf := make([]byte, scanChunkSize)
	var utf8Carry []byte
	var lowerOverlap []byte

	for {
		n, err := tmp.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if bytes.IndexByte(chunk, 0) >= 0 {
				return errValidation("el archivo textual contiene bytes NUL no permitidos")
			}

			// Validación UTF-8 continua con carry de hasta 3 bytes en fronteras de chunk.
			data := chunk
			if len(utf8Carry) > 0 {
				merged := make([]byte, len(utf8Carry)+len(chunk))
				copy(merged, utf8Carry)
				copy(merged[len(utf8Carry):], chunk)
				data = merged
				utf8Carry = nil
			}
			validLen := len(data)
			if err != io.EOF {
				// Retener hasta los últimos 3 bytes si el chunk termina en una secuencia UTF-8 multibyte incompleta.
				for k := 1; k < utf8.UTFMax && k <= len(data); k++ {
					tail := data[len(data)-k:]
					if utf8.RuneStart(tail[0]) {
						if !utf8.FullRune(tail) {
							utf8Carry = append([]byte(nil), tail...)
							validLen = len(data) - k
						}
						break
					}
				}
			}
			if !utf8.Valid(data[:validLen]) {
				return errValidation("el archivo textual no está codificado en UTF-8 válido")
			}

			lowerChunk := bytes.ToLower(chunk)
			scan := lowerChunk
			if len(lowerOverlap) > 0 {
				merged := make([]byte, len(lowerOverlap)+len(lowerChunk))
				copy(merged, lowerOverlap)
				copy(merged[len(lowerOverlap):], lowerChunk)
				scan = merged
			}
			for _, marker := range forbiddenActiveMarkers {
				if bytes.Contains(scan, marker) {
					return errValidation("el archivo textual contiene marcadores HTML/SVG/JS activos no permitidos")
				}
			}
			if len(scan) > maxMarkerOverlap {
				lowerOverlap = append(lowerOverlap[:0], scan[len(scan)-maxMarkerOverlap:]...)
			} else {
				lowerOverlap = append(lowerOverlap[:0], scan...)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return errInternal("error al escanear el archivo textual", err)
		}
	}

	if len(utf8Carry) > 0 && !utf8.Valid(utf8Carry) {
		return errValidation("el archivo textual contiene una secuencia UTF-8 incompleta al final")
	}
	return nil
}

func validateJSONStream(tmp *os.File) error {
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	dec := json.NewDecoder(tmp)
	var v any
	if err := dec.Decode(&v); err != nil {
		return err
	}
	if err := dec.Decode(&v); !errors.Is(err, io.EOF) {
		return errors.New("tokens JSON adicionales tras el valor raíz")
	}
	return nil
}

// SanitizeFilename elimina rutas, caracteres de control, comillas y trunca a 255 runas.
func SanitizeFilename(raw string) string {
	normalized := strings.ReplaceAll(raw, "\\", "/")
	base := path.Base(strings.TrimSpace(normalized))
	if base == "" || base == "." || base == "/" {
		return "evidencia"
	}

	var b strings.Builder
	b.Grow(len(base))
	count := 0
	for _, r := range base {
		if unicode.IsControl(r) || r == '"' || r == ';' {
			continue
		}
		if count >= maxFilenameRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." {
		return "evidencia"
	}
	return out
}

// ContentDispositionAttachment genera una cabecera Content-Disposition segura según RFC 6266 / RFC 5987.
func ContentDispositionAttachment(filename string) string {
	clean := SanitizeFilename(filename)
	var ascii strings.Builder
	ascii.Grow(len(clean))
	for _, r := range clean {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' && r != ';' {
			ascii.WriteRune(r)
		} else {
			ascii.WriteByte('_')
		}
	}
	asciiName := strings.TrimSpace(ascii.String())
	if asciiName == "" {
		asciiName = "evidencia"
	}

	encoded := rfc5987Encode(clean)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiName, encoded)
}

func rfc5987Encode(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAttrChar := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '!' || c == '#' || c == '$' || c == '&' || c == '+' || c == '-' || c == '.' ||
			c == '^' || c == '_' || c == '`' || c == '|' || c == '~'
		if isAttrChar {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0F])
		}
	}
	return b.String()
}

// ValidateExternalURL valida sintácticamente que una URL externa use estrictamente https:// y host válido.
// Nunca ejecuta peticiones salientes desde el servidor (prevención SSRF).
func ValidateExternalURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errValidation("source_url es obligatoria para evidencias de tipo external_url")
	}
	if len(trimmed) > maxURLLength {
		return "", errValidation("source_url excede la longitud máxima permitida (2048 caracteres)")
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", errValidation("source_url no puede contener espacios ni caracteres de control")
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", errValidation("source_url no es una URL válida")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", errValidation("source_url debe usar estrictamente el esquema https://")
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", errValidation("source_url debe incluir un host válido")
	}
	if u.User != nil {
		return "", errValidation("source_url no debe contener credenciales embebidas")
	}
	u.Scheme = "https"
	return u.String(), nil
}
