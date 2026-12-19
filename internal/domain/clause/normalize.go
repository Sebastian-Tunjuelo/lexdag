package clause

import (
	"bytes"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

var (
	utf8BOM = []byte{0xEF, 0xBB, 0xBF}
	// Elimina únicamente ordinales estructurales con puntuador explícito:
	// "4. ", "4) ", "4.1 ", "4.1. ", "12.3.4) ", o un ordinal solo ("1.").
	// Nunca elimina cardinales sustantivos como "30 días de preaviso" o "2026 Anexo".
	strictOrdinalPrefixRe = regexp.MustCompile(`^(?:\d+(?:\.\d+)+(?:\.|\))?|\d+[.)])(?:\s+|$)`)
	trailingAttrRe        = regexp.MustCompile(`\s*\{#[^\s}]+\}\s*$`)
)

// Normalize elimina el BOM UTF-8, unifica CRLF/CR a LF, aplica Unicode NFC
// y recorta espacios y tabuladores al final de cada línea.
func Normalize(raw []byte) []byte {
	b := raw
	for bytes.HasPrefix(b, utf8BOM) {
		b = b[len(utf8BOM):]
	}
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	b = bytes.ReplaceAll(b, []byte("\r"), []byte("\n"))
	b = norm.NFC.Bytes(b)

	lines := bytes.Split(b, []byte("\n"))
	for i, line := range lines {
		lines[i] = bytes.TrimRight(line, " \t")
	}
	return bytes.Join(lines, []byte("\n"))
}

// StripOrdinalPrefix elimina cualquier atributo final {#id} y únicamente los
// prefijos ordinales estructurales con puntuador explícito, preservando cardinales.
func StripOrdinalPrefix(heading string) string {
	h := strings.TrimSpace(heading)
	h = trailingAttrRe.ReplaceAllString(h, "")
	h = strictOrdinalPrefixRe.ReplaceAllString(h, "")
	return strings.TrimSpace(h)
}
