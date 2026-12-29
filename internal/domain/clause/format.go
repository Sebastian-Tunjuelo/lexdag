package clause

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var (
	fmtFenceRe        = regexp.MustCompile(`^ {0,3}(` + "`{3,}" + `|~{3,})(.*)$`)
	atxHeadingLineRe  = regexp.MustCompile(`^( {0,3}#{1,6})(?:([ \t]+)(.*)|([ \t]*))$`)
	atxClosingHashRe  = regexp.MustCompile(`[ \t]+#+[ \t]*$`)
	existingIDAttrRe  = regexp.MustCompile(`\s*\{#([^\s}]+)\}\s*$`)
)

// FormatIDs normaliza el documento, omite frontmatter YAML y bloques de código cercados,
// y añade identificadores {#slug} determinísticos e idempotentes a los encabezados ATX
// sin modificar nunca un {#id-existente}.
func FormatIDs(raw []byte) ([]byte, error) {
	normSrc := Normalize(raw)

	var frontmatterPrefix string
	var bodyStr string

	if bytes.HasPrefix(normSrc, []byte("---\n")) || bytes.Equal(normSrc, []byte("---")) {
		prefix, _, body, ok := splitFrontmatterBytes(normSrc)
		if !ok {
			return nil, newParseError(
				ErrCodeInvalidFrontmatter,
				"frontmatter YAML sin delimitador de cierre '---'",
				nil,
			)
		}
		frontmatterPrefix = string(prefix)
		bodyStr = string(body)
	} else {
		bodyStr = string(normSrc)
	}

	lines := strings.Split(bodyStr, "\n")
	isHeadingOutsideFence := make([]bool, len(lines))
	usedIDs := make(map[string]bool)

	// Pasada 1: detectar encabezados ATX fuera de bloques cercados y registrar todos los IDs existentes.
	inFence := false
	var fenceChar byte
	fenceLen := 0

	for i, line := range lines {
		if m := fmtFenceRe.FindStringSubmatch(line); m != nil {
			marker := m[1]
			rest := m[2]
			ch := marker[0]
			if !inFence {
				// Según CommonMark, una cerca de backticks no puede contener backticks en el info string.
				if ch != '`' || !strings.ContainsRune(rest, '`') {
					inFence = true
					fenceChar = ch
					fenceLen = len(marker)
					continue
				}
			} else if ch == fenceChar && len(marker) >= fenceLen && strings.Trim(rest, " \t") == "" {
				inFence = false
				fenceChar = 0
				fenceLen = 0
				continue
			}
		}
		if inFence {
			continue
		}

		if atxHeadingLineRe.MatchString(line) {
			isHeadingOutsideFence[i] = true
			if idMatch := existingIDAttrRe.FindStringSubmatch(line); idMatch != nil {
				usedIDs[idMatch[1]] = true
			}
		}
	}

	// Pasada 2: asignar {#slug} único solo a encabezados que carecen de {#id}.
	out := make([]string, len(lines))
	copy(out, lines)

	for i, line := range lines {
		if !isHeadingOutsideFence[i] {
			continue
		}
		if existingIDAttrRe.MatchString(line) {
			continue
		}

		m := atxHeadingLineRe.FindStringSubmatch(line)
		hashes := m[1]
		sep := m[2]
		titlePart := m[3]
		titleWithoutClosing := strings.TrimRight(atxClosingHashRe.ReplaceAllString(titlePart, ""), " \t")
		cleaned := strings.TrimSpace(titleWithoutClosing)
		cleaned = StripOrdinalPrefix(cleaned)
		baseSlug := slugify(cleaned)
		id := allocateUniqueID(baseSlug, usedIDs)

		if strings.Trim(titleWithoutClosing, "# \t") == "" {
			out[i] = fmt.Sprintf("%s {#%s}", hashes, id)
		} else {
			out[i] = fmt.Sprintf("%s%s%s {#%s}", hashes, sep, titleWithoutClosing, id)
		}
	}

	return []byte(frontmatterPrefix + strings.Join(out, "\n")), nil
}

func slugify(s string) string {
	decomposed := norm.NFD.String(s)
	var b strings.Builder
	prevHyphen := false

	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if r >= 'A' && r <= 'Z' {
			r = r - 'A' + 'a'
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevHyphen = false
		} else if !prevHyphen && b.Len() > 0 {
			b.WriteByte('-')
			prevHyphen = true
		}
	}

	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "clausula"
	}
	return res
}

func allocateUniqueID(base string, used map[string]bool) string {
	if !used[base] {
		used[base] = true
		return base
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d", base, n)
		if !used[candidate] {
			used[candidate] = true
			return candidate
		}
	}
}
