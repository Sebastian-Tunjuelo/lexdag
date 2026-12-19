// AVISO: Prototipo desechable de Fase 0 (NO copiar a internal/domain/ sin revisar ADR-0001..0002 y SPEC-02..03).
// Partes superadas por diseño vigente:
//   - ordinalPrefixRe exige ahora puntuador estructural obligatorio (nunca borra cardinales como "30 días").
//   - NormalizeTerm ya NO convierte 1 month = 30 days ni 1 year = 365 days (unidades exactas separadas).
//   - newGoldmarkParser debe instanciarse una sola vez a nivel de paquete (no por llamada).
//   - Se agregaron KnownFields(true), RawTerm.UnmarshalYAML, EMPTY_HEADING, UNSAFE_LINK_SCHEME y PreambleLinks/#preambulo.
package spike

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"golang.org/x/text/unicode/norm"
	"gopkg.in/yaml.v3"
)

var (
	utf8BOM            = []byte{0xEF, 0xBB, 0xBF}
	ordinalPrefixRe    = regexp.MustCompile(`^\d+(?:\.\d+)*\.?\s+`)
	trailingAttrRe     = regexp.MustCompile(`\s*\{#[a-z0-9][a-z0-9_-]*\}\s*$`)
	validClauseIDRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

// TermValue represents a typed frontmatter term with explicit unit.
type TermValue struct {
	Value string `yaml:"value"`
	Unit  string `yaml:"unit"`
}

// NormalizedTerm is a canonicalized value in base unit for deterministic comparison.
type NormalizedTerm struct {
	BaseUnit string
	Value    *big.Rat
	Canonical string
}

// NormalizeTerm converts supported units to canonical base units.
// Supported: percent, days, years, months, usd/eur/cop (minor units -> cents).
func NormalizeTerm(tv TermValue) (NormalizedTerm, error) {
	valStr := strings.TrimSpace(tv.Value)
	unit := strings.ToLower(strings.TrimSpace(tv.Unit))
	if valStr == "" || unit == "" {
		return NormalizedTerm{}, fmt.Errorf("term requires non-empty value and unit: %+v", tv)
	}
	r, ok := new(big.Rat).SetString(valStr)
	if !ok {
		return NormalizedTerm{}, fmt.Errorf("invalid numeric value %q", valStr)
	}

	var baseUnit string
	switch unit {
	case "percent":
		baseUnit = "percent"
	case "days", "day":
		baseUnit = "days"
	case "months", "month":
		baseUnit = "days"
		r = new(big.Rat).Mul(r, big.NewRat(30, 1))
	case "years", "year":
		baseUnit = "days"
		r = new(big.Rat).Mul(r, big.NewRat(365, 1))
	case "usd", "eur", "cop":
		baseUnit = unit + "_minor"
		r = new(big.Rat).Mul(r, big.NewRat(100, 1))
	default:
		return NormalizedTerm{}, fmt.Errorf("unsupported unit %q", tv.Unit)
	}

	canon := fmt.Sprintf("%s %s", trimRat(r), baseUnit)
	return NormalizedTerm{
		BaseUnit:  baseUnit,
		Value:     r,
		Canonical: canon,
	}, nil
}

func trimRat(r *big.Rat) string {
	if r.IsInt() {
		return r.Num().String()
	}
	f := r.FloatString(6)
	f = strings.TrimRight(f, "0")
	f = strings.TrimRight(f, ".")
	return f
}

// Frontmatter stores structured document metadata.
type Frontmatter struct {
	DocKey  string               `yaml:"doc_key"`
	Title   string               `yaml:"title"`
	DocType string               `yaml:"doc_type"`
	Terms   map[string]TermValue `yaml:"terms"`
}

// Clause is a single structural clause in a parsed document.
type Clause struct {
	ID                string
	Level             int
	ParentID          string
	Position          int // 0-based index among siblings under the same ParentID
	RawHeading        string
	NormalizedHeading string
	NormalizedBody    string
	BodyStart         int
	BodyEnd           int
	ClauseHash        string
	Links             []string // internal #clause-id references
}

// Document is the parsed, canonicalized, and hashed representation of a contract.
type Document struct {
	Meta         Frontmatter
	Preamble     string
	PreambleHash string
	Clauses      []Clause
	ByID         map[string]int
	DocHash      string
}

// Normalize applies BOM stripping, CRLF/CR->LF, Unicode NFC, and trailing space/tab trim.
func Normalize(raw []byte) []byte {
	b := bytes.TrimPrefix(raw, utf8BOM)
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	b = bytes.ReplaceAll(b, []byte("\r"), []byte("\n"))
	b = norm.NFC.Bytes(b)

	lines := bytes.Split(b, []byte("\n"))
	for i, line := range lines {
		lines[i] = bytes.TrimRight(line, " \t")
	}
	return bytes.Join(lines, []byte("\n"))
}

// StripOrdinalPrefix removes leading section numbering (e.g. "4. ", "4.1 ", "12.3. ")
// and any trailing {#id} attribute if present.
func StripOrdinalPrefix(heading string) string {
	h := strings.TrimSpace(heading)
	h = trailingAttrRe.ReplaceAllString(h, "")
	h = ordinalPrefixRe.ReplaceAllString(h, "")
	return strings.TrimSpace(h)
}

func splitFrontmatter(normSrc []byte) (Frontmatter, []byte, error) {
	if !bytes.HasPrefix(normSrc, []byte("---\n")) {
		return Frontmatter{}, nil, errors.New("missing YAML frontmatter opening '---'")
	}
	rest := normSrc[4:]
	idx := bytes.Index(rest, []byte("\n---\n"))
	if idx < 0 {
		return Frontmatter{}, nil, errors.New("missing YAML frontmatter closing '---'")
	}
	yamlBytes := rest[:idx]
	bodyBytes := rest[idx+5:]

	var fm Frontmatter
	if err := yaml.Unmarshal(yamlBytes, &fm); err != nil {
		return Frontmatter{}, nil, fmt.Errorf("invalid frontmatter YAML: %w", err)
	}
	if strings.TrimSpace(fm.DocKey) == "" {
		return Frontmatter{}, nil, errors.New("frontmatter doc_key is required")
	}
	if strings.TrimSpace(fm.Title) == "" {
		return Frontmatter{}, nil, errors.New("frontmatter title is required")
	}
	if strings.TrimSpace(fm.DocType) == "" {
		return Frontmatter{}, nil, errors.New("frontmatter doc_type is required")
	}
	// Validate terms eagerly.
	for k, tv := range fm.Terms {
		if _, err := NormalizeTerm(tv); err != nil {
			return Frontmatter{}, nil, fmt.Errorf("term %q: %w", k, err)
		}
	}
	return fm, bodyBytes, nil
}

type headingSpan struct {
	node      *ast.Heading
	id        string
	level     int
	lineStart int
	lineEnd   int // byte offset right after the heading line's '\n' (or len(body))
	rawText   string
}

func lineBounds(src []byte, pos int) (start, end int) {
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

func newGoldmarkParser() goldmark.Markdown {
	return goldmark.New(
		goldmark.WithExtensions(extension.Table),
		goldmark.WithParserOptions(parser.WithAttribute()),
	)
}

// ParseDocument normalizes, strictly validates, parses, and hashes a canonical contract document.
func ParseDocument(raw []byte) (*Document, error) {
	normSrc := Normalize(raw)
	fm, body, err := splitFrontmatter(normSrc)
	if err != nil {
		return nil, err
	}

	md := newGoldmarkParser()
	root := md.Parser().Parse(text.NewReader(body))

	var headings []headingSpan
	seenIDs := make(map[string]struct{})
	var parseErr error

	// Walk AST to validate strict grammar rules and collect top-level headings.
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.HTMLBlock:
			parseErr = errors.New("raw HTML blocks are not allowed in strict canonical mode")
			return ast.WalkStop, nil
		case *ast.RawHTML:
			parseErr = errors.New("inline raw HTML is not allowed in strict canonical mode")
			return ast.WalkStop, nil
		case *ast.Heading:
			if node.Parent() != root {
				parseErr = errors.New("headings nested inside lists or blockquotes are not allowed")
				return ast.WalkStop, nil
			}
			segs := node.Lines()
			if segs.Len() == 0 {
				parseErr = errors.New("empty heading is not allowed")
				return ast.WalkStop, nil
			}
			firstSeg := segs.At(0)
			lStart, lEnd := lineBounds(body, firstSeg.Start)
			lineBytes := body[lStart:lEnd]
			trimmedLine := bytes.TrimLeft(lineBytes, " ")
			if !bytes.HasPrefix(trimmedLine, []byte("#")) {
				parseErr = fmt.Errorf("setext headings are not allowed: %q", strings.TrimSpace(string(lineBytes)))
				return ast.WalkStop, nil
			}
			rawID, ok := node.AttributeString("id")
			if !ok {
				parseErr = fmt.Errorf("heading missing explicit {#clause-id}: %q", strings.TrimSpace(string(lineBytes)))
				return ast.WalkStop, nil
			}
			idBytes, ok := rawID.([]byte)
			if !ok {
				parseErr = fmt.Errorf("unexpected id attribute type %T on heading", rawID)
				return ast.WalkStop, nil
			}
			id := string(idBytes)
			if !validClauseIDRe.MatchString(id) {
				parseErr = fmt.Errorf("invalid clause id %q", id)
				return ast.WalkStop, nil
			}
			if _, dup := seenIDs[id]; dup {
				parseErr = fmt.Errorf("duplicate clause id %q in document %q", id, fm.DocKey)
				return ast.WalkStop, nil
			}
			seenIDs[id] = struct{}{}

			// Extract visible heading text directly from source segment (before {#id}).
			lastSeg := segs.At(segs.Len() - 1)
			rawText := strings.TrimSpace(string(body[firstSeg.Start:lastSeg.Stop]))

			headings = append(headings, headingSpan{
				node:      node,
				id:        id,
				level:     node.Level,
				lineStart: lStart,
				lineEnd:   lEnd,
				rawText:   rawText,
			})
		}
		return ast.WalkContinue, nil
	})
	if parseErr != nil {
		return nil, parseErr
	}

	doc := &Document{
		Meta: fm,
		ByID: make(map[string]int, len(headings)),
	}

	// Extract preamble (content before the first heading).
	if len(headings) > 0 {
		doc.Preamble = normalizeClauseBody(body[:headings[0].lineStart])
	} else {
		doc.Preamble = normalizeClauseBody(body)
	}
	if doc.Preamble != "" {
		doc.PreambleHash = HashPreambleV1(doc.Preamble)
	}

	// Track heading hierarchy and sibling positions.
	type stackEntry struct {
		level int
		id    string
	}
	var stack []stackEntry
	siblingCount := make(map[string]int)

	// Map each clause's byte range so we can attribute internal links to the owning clause.
	doc.Clauses = make([]Clause, len(headings))
	for i, hs := range headings {
		bodyStart := hs.lineEnd
		bodyEnd := len(body)
		if i+1 < len(headings) {
			bodyEnd = headings[i+1].lineStart
		}
		normBody := normalizeClauseBody(body[bodyStart:bodyEnd])

		// Maintain parent stack.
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

		normHeading := StripOrdinalPrefix(hs.rawText)
		c := Clause{
			ID:                hs.id,
			Level:             hs.level,
			ParentID:          parentID,
			Position:          pos,
			RawHeading:        hs.rawText,
			NormalizedHeading: normHeading,
			NormalizedBody:    normBody,
			BodyStart:         bodyStart,
			BodyEnd:           bodyEnd,
		}
		c.ClauseHash = HashClauseV1(c.ID, c.NormalizedHeading, c.NormalizedBody)
		doc.Clauses[i] = c
		doc.ByID[c.ID] = i
	}

	// Extract internal cross-references [text](#target-id) per clause.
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
		ownerIdx := findOwningClause(doc.Clauses, link)
		if ownerIdx >= 0 {
			doc.Clauses[ownerIdx].Links = append(doc.Clauses[ownerIdx].Links, targetID)
		}
		return ast.WalkContinue, nil
	})

	doc.DocHash = HashDocV1(doc)
	return doc, nil
}

func findOwningClause(clauses []Clause, n ast.Node) int {
	// Walk up to find a node with text segments.
	var offset = -1
	for cur := n; cur != nil && offset < 0; cur = cur.Parent() {
		if t, ok := cur.(*ast.Text); ok {
			offset = t.Segment.Start
			break
		}
		if cur.FirstChild() != nil {
			for ch := cur.FirstChild(); ch != nil; ch = ch.NextSibling() {
				if t, ok := ch.(*ast.Text); ok {
					offset = t.Segment.Start
					break
				}
			}
		}
		if offset >= 0 {
			break
		}
		if cur.Type() == ast.TypeBlock && cur.Lines() != nil && cur.Lines().Len() > 0 {
			offset = cur.Lines().At(0).Start
			break
		}
	}
	if offset < 0 {
		return -1
	}
	for i := range clauses {
		if offset >= clauses[i].BodyStart && offset < clauses[i].BodyEnd {
			return i
		}
	}
	return -1
}

func normalizeClauseBody(slice []byte) string {
	s := string(slice)
	return strings.Trim(s, "\n")
}

// DanglingRef describes a [text](#target) link pointing to a missing clause ID.
type DanglingRef struct {
	FromClauseID string
	TargetID     string
}

// CheckDanglingRefs returns all internal references whose target clause ID does not exist in doc.
func CheckDanglingRefs(doc *Document) []DanglingRef {
	var missing []DanglingRef
	for _, c := range doc.Clauses {
		for _, target := range c.Links {
			if _, ok := doc.ByID[target]; !ok {
				missing = append(missing, DanglingRef{
					FromClauseID: c.ID,
					TargetID:     target,
				})
			}
		}
	}
	return missing
}

// CanonicalTerms returns sorted key -> canonical value pairs.
func CanonicalTerms(terms map[string]TermValue) [][2]string {
	keys := make([]string, 0, len(terms))
	for k := range terms {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([][2]string, 0, len(keys))
	for _, k := range keys {
		nt, err := NormalizeTerm(terms[k])
		if err != nil {
			out = append(out, [2]string{k, terms[k].Value + " " + terms[k].Unit})
			continue
		}
		out = append(out, [2]string{k, nt.Canonical})
	}
	return out
}
