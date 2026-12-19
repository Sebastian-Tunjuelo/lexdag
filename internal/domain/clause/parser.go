package clause

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"gopkg.in/yaml.v3"
)

// canonicalMD es la instancia única reutilizable de goldmark para evitar asignaciones por llamada.
// WithAutoHeadingID() permanece desactivado para exigir atributos explícitos {#clause-id}.
var canonicalMD = goldmark.New(
	goldmark.WithExtensions(extension.Table),
	goldmark.WithParserOptions(parser.WithAttribute()),
)

var validIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

var unsafeSchemes = []string{"javascript:", "data:", "vbscript:"}

type headingSpan struct {
	id          string
	level       int
	lineStart   int
	lineEnd     int
	rawText     string
	normHeading string
}

// splitFrontmatterBytes separa el prefijo de frontmatter YAML (incluyendo delimitadores)
// del cuerpo Markdown sobre una entrada ya normalizada con LF.
func splitFrontmatterBytes(normSrc []byte) (prefix, yamlBytes, body []byte, ok bool) {
	if !bytes.HasPrefix(normSrc, []byte("---\n")) {
		return nil, nil, nil, false
	}
	rest := normSrc[4:]

	// Caso frontmatter vacío inmediatamente cerrado.
	if bytes.HasPrefix(rest, []byte("---\n")) {
		return normSrc[:8], nil, normSrc[8:], true
	}
	if bytes.Equal(rest, []byte("---")) {
		return normSrc, nil, nil, true
	}

	if idx := bytes.Index(rest, []byte("\n---\n")); idx >= 0 {
		end := 4 + idx + 5
		return normSrc[:end], rest[:idx], normSrc[end:], true
	}
	if bytes.HasSuffix(rest, []byte("\n---")) {
		yamlLen := len(rest) - 4
		return normSrc, rest[:yamlLen], nil, true
	}
	return nil, nil, nil, false
}

type rawTermInput struct {
	Value *RawScalar `yaml:"value"`
	Unit  string     `yaml:"unit"`
}

type rawFrontmatter struct {
	DocKey  string                  `yaml:"doc_key"`
	Title   string                  `yaml:"title"`
	DocType string                  `yaml:"doc_type"`
	Terms   map[string]rawTermInput `yaml:"terms"`
}

func splitFrontmatter(normSrc []byte) (Frontmatter, []byte, error) {
	_, yamlBytes, body, ok := splitFrontmatterBytes(normSrc)
	if !ok {
		return Frontmatter{}, nil, newParseError(
			ErrCodeInvalidFrontmatter,
			"frontmatter YAML ausente o sin delimitador de cierre '---'",
			nil,
		)
	}

	var rfm rawFrontmatter
	if len(yamlBytes) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(yamlBytes))
		dec.KnownFields(true)
		if err := dec.Decode(&rfm); err != nil && !errors.Is(err, io.EOF) {
			return Frontmatter{}, nil, newParseError(
				ErrCodeInvalidFrontmatter,
				"frontmatter YAML inválido",
				err,
			)
		}
		var extra any
		if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
			return Frontmatter{}, nil, newParseError(
				ErrCodeInvalidFrontmatter,
				"el frontmatter YAML debe contener un único documento",
				err,
			)
		}
	}

	fm := Frontmatter{
		DocKey:  rfm.DocKey,
		Title:   rfm.Title,
		DocType: rfm.DocType,
	}
	if len(rfm.Terms) > 0 {
		fm.Terms = make(map[string]RawTerm, len(rfm.Terms))
		for k, rt := range rfm.Terms {
			if rt.Value == nil {
				return Frontmatter{}, nil, newParseError(
					ErrCodeInvalidFrontmatter,
					fmt.Sprintf("el término %q requiere un valor escalar no nulo", k),
					nil,
				)
			}
			fm.Terms[k] = RawTerm{
				Value: *rt.Value,
				Unit:  rt.Unit,
			}
		}
	}

	if strings.TrimSpace(fm.DocKey) == "" ||
		strings.TrimSpace(fm.Title) == "" ||
		strings.TrimSpace(fm.DocType) == "" {
		return Frontmatter{}, nil, newParseError(
			ErrCodeMissingRequiredMetadata,
			"frontmatter requiere doc_key, title y doc_type no vacíos",
			nil,
		)
	}
	if !validIDRe.MatchString(fm.DocKey) {
		return Frontmatter{}, nil, newParseError(
			ErrCodeInvalidDocKey,
			fmt.Sprintf("doc_key %q no cumple ^[a-z0-9][a-z0-9_-]*$", fm.DocKey),
			nil,
		)
	}

	return fm, body, nil
}

func lineBounds(src []byte, pos int) (start, end int) {
	if len(src) == 0 {
		return 0, 0
	}
	if pos < 0 {
		pos = 0
	}
	if pos >= len(src) {
		pos = len(src) - 1
	}
	start = pos
	for start > 0 && src[start-1] != '\n' {
		start--
	}
	end = pos
	for end < len(src) && src[end] != '\n' {
		end++
	}
	if end < len(src) && src[end] == '\n' {
		end++
	}
	return start, end
}

func hasUnsafeScheme(dest []byte) bool {
	s := string(dest)
	for range 2 {
		unescaped := html.UnescapeString(s)
		if unescaped == s {
			break
		}
		s = unescaped
	}
	var cleaned strings.Builder
	cleaned.Grow(len(s))
	for _, r := range s {
		if r <= 0x20 || r == 0x7f {
			continue
		}
		cleaned.WriteRune(r)
	}
	normalized := strings.ToLower(cleaned.String())
	for _, scheme := range unsafeSchemes {
		if strings.HasPrefix(normalized, scheme) {
			return true
		}
	}
	return false
}

func trimSectionBody(slice []byte) string {
	return strings.Trim(string(slice), "\n")
}

// ParseDocument normaliza, valida la gramática estricta, extrae el preámbulo,
// separa cláusulas sin contenido de hijas y recoge referencias internas.
func ParseDocument(raw []byte) (*Document, error) {
	normSrc := Normalize(raw)
	fm, body, err := splitFrontmatter(normSrc)
	if err != nil {
		return nil, err
	}

	root := canonicalMD.Parser().Parse(text.NewReader(body))

	var headings []headingSpan
	seenIDs := make(map[string]struct{})
	var parseErr error

	// Recorrido 1: gramática estricta y recolección de encabezados ATX de nivel superior.
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.HTMLBlock:
			parseErr = newParseError(ErrCodeRawHTMLForbidden, "bloque HTML crudo no permitido en documento canónico", nil)
			return ast.WalkStop, nil
		case *ast.RawHTML:
			parseErr = newParseError(ErrCodeRawHTMLForbidden, "HTML crudo en línea no permitido en documento canónico", nil)
			return ast.WalkStop, nil
		case *ast.Link:
			if hasUnsafeScheme(node.Destination) {
				parseErr = newParseError(ErrCodeUnsafeLinkScheme, fmt.Sprintf("esquema de enlace no permitido: %q", string(node.Destination)), nil)
				return ast.WalkStop, nil
			}
		case *ast.Image:
			if hasUnsafeScheme(node.Destination) {
				parseErr = newParseError(ErrCodeUnsafeLinkScheme, fmt.Sprintf("esquema de imagen no permitido: %q", string(node.Destination)), nil)
				return ast.WalkStop, nil
			}
		case *ast.AutoLink:
			if hasUnsafeScheme(node.URL(body)) {
				parseErr = newParseError(ErrCodeUnsafeLinkScheme, fmt.Sprintf("esquema de autoenlace no permitido: %q", string(node.URL(body))), nil)
				return ast.WalkStop, nil
			}
		case *ast.Heading:
			if node.Parent() != root {
				parseErr = newParseError(ErrCodeNestedHeadingForbidden, "encabezado dentro de lista o blockquote no permitido", nil)
				return ast.WalkStop, nil
			}

			rawID, hasID := node.AttributeString("id")
			segs := node.Lines()
			if segs.Len() == 0 {
				parseErr = newParseError(ErrCodeEmptyHeading, "encabezado ATX sin texto visible", nil)
				return ast.WalkStop, nil
			}

			firstSeg := segs.At(0)
			lastSeg := segs.At(segs.Len() - 1)
			lStart, lEnd := lineBounds(body, firstSeg.Start)
			lineBytes := body[lStart:lEnd]
			lineWithoutNL := bytes.TrimSuffix(lineBytes, []byte("\n"))
			if segs.Len() != 1 || !atxHeadingLineRe.Match(lineWithoutNL) {
				parseErr = newParseError(
					ErrCodeSetextHeadingForbidden,
					fmt.Sprintf("encabezado setext no permitido: %q", strings.TrimSpace(string(lineBytes))),
					nil,
				)
				return ast.WalkStop, nil
			}

			rawText := extractSegmentText(body, firstSeg.Start, lastSeg.Stop)
			if !hasID {
				if strings.TrimSpace(rawText) == "" {
					parseErr = newParseError(ErrCodeEmptyHeading, "encabezado ATX sin texto visible", nil)
					return ast.WalkStop, nil
				}
				parseErr = newParseError(
					ErrCodeMissingClauseID,
					fmt.Sprintf("encabezado sin identificador explícito {#clause-id}: %q", strings.TrimSpace(string(lineBytes))),
					nil,
				)
				return ast.WalkStop, nil
			}

			idBytes, ok := rawID.([]byte)
			if !ok {
				parseErr = newParseError(ErrCodeInvalidClauseID, fmt.Sprintf("tipo inesperado de atributo id: %T", rawID), nil)
				return ast.WalkStop, nil
			}
			id := string(idBytes)
			if !validIDRe.MatchString(id) {
				parseErr = newParseError(ErrCodeInvalidClauseID, fmt.Sprintf("id de cláusula inválido: %q", id), nil)
				return ast.WalkStop, nil
			}
			if _, dup := seenIDs[id]; dup {
				parseErr = newParseError(ErrCodeDuplicateClauseID, fmt.Sprintf("id de cláusula duplicado %q en %q", id, fm.DocKey), nil)
				return ast.WalkStop, nil
			}
			seenIDs[id] = struct{}{}

			normHeading := StripOrdinalPrefix(rawText)
			if normHeading == "" {
				parseErr = newParseError(ErrCodeEmptyHeading, fmt.Sprintf("encabezado %q sin texto visible tras quitar ordinal y {#id}", strings.TrimSpace(string(lineBytes))), nil)
				return ast.WalkStop, nil
			}

			headings = append(headings, headingSpan{
				id:          id,
				level:       node.Level,
				lineStart:   lStart,
				lineEnd:     lEnd,
				rawText:     rawText,
				normHeading: normHeading,
			})
		}
		return ast.WalkContinue, nil
	})
	if parseErr != nil {
		return nil, parseErr
	}

	doc := &Document{
		Meta:    fm,
		Clauses: make([]Clause, len(headings)),
		ByID:    make(map[string]int, len(headings)),
	}

	if len(headings) > 0 {
		doc.Preamble = trimSectionBody(body[:headings[0].lineStart])
	} else {
		doc.Preamble = trimSectionBody(body)
	}

	type stackEntry struct {
		level int
		id    string
	}
	var stack []stackEntry
	siblingCount := make(map[string]int)

	for i, hs := range headings {
		bodyStart := hs.lineEnd
		bodyEnd := len(body)
		if i+1 < len(headings) {
			bodyEnd = headings[i+1].lineStart
		}
		if bodyStart > len(body) {
			bodyStart = len(body)
		}
		if bodyEnd < bodyStart {
			bodyEnd = bodyStart
		}

		for len(stack) > 0 && stack[len(stack)-1].level >= hs.level {
			stack = stack[:len(stack)-1]
		}
		parentID := ""
		if len(stack) > 0 {
			parentID = stack[len(stack)-1].id
		}
		stack = append(stack, stackEntry{level: hs.level, id: hs.id})

		pos := siblingCount[parentID]
		siblingCount[parentID] = pos + 1

		doc.Clauses[i] = Clause{
			ID:                hs.id,
			Level:             hs.level,
			ParentID:          parentID,
			Position:          pos,
			RawHeading:        hs.rawText,
			NormalizedHeading: hs.normHeading,
			NormalizedBody:    trimSectionBody(body[bodyStart:bodyEnd]),
		}
		doc.ByID[hs.id] = i
	}

	// Recorrido 2: referencias internas [texto](#id) atribuidas a preámbulo o cláusula dueña.
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		link, ok := n.(*ast.Link)
		if !ok {
			return ast.WalkContinue, nil
		}
		dest := string(link.Destination)
		if !strings.HasPrefix(dest, "#") || len(dest) <= 1 {
			return ast.WalkContinue, nil
		}
		targetID := dest[1:]
		offset := nodeByteOffset(link)
		if offset < 0 {
			return ast.WalkContinue, nil
		}

		if len(headings) == 0 || offset < headings[0].lineStart {
			doc.PreambleLinks = append(doc.PreambleLinks, targetID)
			return ast.WalkContinue, nil
		}

		// Último encabezado cuyo lineStart <= offset (incluye enlaces en el propio encabezado,
		// tablas GFM y texto con formato anidado).
		idx := sort.Search(len(headings), func(i int) bool {
			return headings[i].lineStart > offset
		}) - 1
		if idx >= 0 && idx < len(doc.Clauses) {
			doc.Clauses[idx].Links = append(doc.Clauses[idx].Links, targetID)
		}
		return ast.WalkContinue, nil
	})

	return doc, nil
}

func extractSegmentText(body []byte, start, stop int) string {
	if start < 0 {
		start = 0
	}
	if stop > len(body) {
		stop = len(body)
	}
	if stop <= start {
		return ""
	}
	return strings.TrimSpace(string(body[start:stop]))
}

func nodeByteOffset(n ast.Node) int {
	if offset := findFirstTextOffset(n); offset >= 0 {
		return offset
	}
	for cur := n.Parent(); cur != nil; cur = cur.Parent() {
		if cur.Type() == ast.TypeBlock && cur.Lines() != nil && cur.Lines().Len() > 0 {
			return cur.Lines().At(0).Start
		}
	}
	return -1
}

func findFirstTextOffset(n ast.Node) int {
	for ch := n.FirstChild(); ch != nil; ch = ch.NextSibling() {
		if t, ok := ch.(*ast.Text); ok {
			return t.Segment.Start
		}
		if offset := findFirstTextOffset(ch); offset >= 0 {
			return offset
		}
	}
	return -1
}

// CheckDanglingRefs verifica que todas las referencias internas desde el preámbulo
// y desde cada cláusula apunten a un destino existente (o a #preambulo si no está vacío).
func CheckDanglingRefs(doc *Document) []DanglingRef {
	exists := func(target string) bool {
		if target == "preambulo" && doc.Preamble != "" {
			return true
		}
		_, ok := doc.ByID[target]
		return ok
	}

	var missing []DanglingRef
	for _, target := range doc.PreambleLinks {
		if !exists(target) {
			missing = append(missing, DanglingRef{
				Code:         ErrCodeDanglingClauseReference,
				FromClauseID: "preambulo",
				TargetID:     target,
			})
		}
	}
	for _, c := range doc.Clauses {
		for _, target := range c.Links {
			if !exists(target) {
				missing = append(missing, DanglingRef{
					Code:         ErrCodeDanglingClauseReference,
					FromClauseID: c.ID,
					TargetID:     target,
				})
			}
		}
	}
	return missing
}
