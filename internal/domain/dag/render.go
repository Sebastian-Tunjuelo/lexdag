package dag

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"gopkg.in/yaml.v3"
)

func yamlStringNode(s string) *yaml.Node {
	style := yaml.Style(0)
	if strings.ContainsAny(s, "\n\r") {
		style = yaml.DoubleQuotedStyle
	}
	return &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!str",
		Style: style,
		Value: s,
	}
}

func renderFrontmatter(meta clause.Frontmatter) ([]byte, error) {
	root := &yaml.Node{
		Kind: yaml.MappingNode,
		Tag:  "!!map",
		Content: []*yaml.Node{
			yamlStringNode("doc_key"), yamlStringNode(meta.DocKey),
			yamlStringNode("title"), yamlStringNode(meta.Title),
			yamlStringNode("doc_type"), yamlStringNode(meta.DocType),
		},
	}

	if len(meta.Terms) > 0 {
		keys := make([]string, 0, len(meta.Terms))
		for k := range meta.Terms {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		termsNode := &yaml.Node{
			Kind: yaml.MappingNode,
			Tag:  "!!map",
		}
		for _, k := range keys {
			rt := meta.Terms[k]
			valNode := &yaml.Node{
				Kind:  yaml.ScalarNode,
				Tag:   "!!str",
				Style: yaml.DoubleQuotedStyle,
				Value: string(rt.Value),
			}
			entryNode := &yaml.Node{
				Kind: yaml.MappingNode,
				Tag:  "!!map",
				Content: []*yaml.Node{
					yamlStringNode("value"), valNode,
					yamlStringNode("unit"), yamlStringNode(rt.Unit),
				},
			}
			termsNode.Content = append(termsNode.Content, yamlStringNode(k), entryNode)
		}
		root.Content = append(root.Content, yamlStringNode("terms"), termsNode)
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, newDomainError(ErrCodeInvalidDocKey, "no se pudo serializar el frontmatter YAML", err)
	}
	if err := enc.Close(); err != nil {
		return nil, newDomainError(ErrCodeInvalidDocKey, "no se pudo cerrar el codificador YAML", err)
	}
	return buf.Bytes(), nil
}

// RenderDocument serializa un *clause.Document válido a Markdown canónico determinístico
// (UTF-8 sin BOM, LF, frontmatter YAML ordenado, #preambulo y encabezados ATX + {#id}
// sin renumeración silenciosa). No muta el documento de entrada.
func RenderDocument(doc *clause.Document) ([]byte, error) {
	if doc == nil {
		return nil, newDomainError(ErrCodeInvalidDocKey, "documento nulo", nil)
	}
	if !validIDRe.MatchString(doc.Meta.DocKey) {
		return nil, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("doc_key inválido %q", doc.Meta.DocKey), nil)
	}
	if strings.TrimSpace(doc.Meta.Title) == "" || strings.TrimSpace(doc.Meta.DocType) == "" {
		return nil, newDomainError(ErrCodeInvalidDocKey, "frontmatter requiere title y doc_type no vacíos", nil)
	}

	// Validación estructural y de invariante jerárquica ATX antes de emitir bytes.
	type stackEntry struct {
		level int
		id    string
	}
	stack := make([]stackEntry, 0, 6)
	seen := make(map[string]struct{}, len(doc.Clauses))
	headings := make([]string, len(doc.Clauses))

	for i, c := range doc.Clauses {
		if c.Level > 6 {
			return nil, newDomainError(
				ErrCodeMaxHeadingDepthExceeded,
				fmt.Sprintf("la cláusula %q excede la profundidad máxima de encabezado (nivel %d > 6)", c.ID, c.Level),
				nil,
			)
		}
		if c.Level < 1 {
			return nil, newDomainError(
				ErrCodeInvalidDocKey,
				fmt.Sprintf("la cláusula %q tiene un nivel de encabezado inválido (%d < 1)", c.ID, c.Level),
				nil,
			)
		}
		if !validIDRe.MatchString(c.ID) {
			return nil, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("clause_id inválido %q", c.ID), nil)
		}
		if _, dup := seen[c.ID]; dup {
			return nil, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("clause_id duplicado %q", c.ID), nil)
		}
		seen[c.ID] = struct{}{}

		rawHeading := strings.TrimSpace(string(clause.Normalize([]byte(c.RawHeading))))
		if rawHeading == "" || strings.ContainsRune(rawHeading, '\n') {
			return nil, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("encabezado inválido en cláusula %q", c.ID), nil)
		}
		if clause.StripOrdinalPrefix(rawHeading) == "" {
			return nil, newDomainError(ErrCodeInvalidDocKey, fmt.Sprintf("encabezado sin texto visible tras quitar ordinal en cláusula %q", c.ID), nil)
		}
		headings[i] = rawHeading

		for len(stack) > 0 && stack[len(stack)-1].level >= c.Level {
			stack = stack[:len(stack)-1]
		}
		expectedParent := ""
		if len(stack) > 0 {
			expectedParent = stack[len(stack)-1].id
		}
		if c.ParentID != expectedParent {
			return nil, newDomainError(
				ErrCodeInvalidDocKey,
				fmt.Sprintf("invariante jerárquica violada en cláusula %q (nivel %d): ParentID=%q, esperado %q", c.ID, c.Level, c.ParentID, expectedParent),
				nil,
			)
		}
		stack = append(stack, stackEntry{level: c.Level, id: c.ID})
	}

	fmBytes, err := renderFrontmatter(doc.Meta)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.Write(fmBytes)
	buf.WriteString("---\n")

	if doc.Preamble != "" {
		preamble := strings.Trim(string(clause.Normalize([]byte(doc.Preamble))), "\n")
		if preamble != "" {
			buf.WriteByte('\n')
			buf.WriteString(preamble)
			buf.WriteByte('\n')
		}
	}

	for i, c := range doc.Clauses {
		buf.WriteByte('\n')
		buf.WriteString(strings.Repeat("#", c.Level))
		buf.WriteByte(' ')
		buf.WriteString(headings[i])
		buf.WriteString(" {#")
		buf.WriteString(c.ID)
		buf.WriteString("}\n")

		if c.NormalizedBody != "" {
			body := strings.Trim(string(clause.Normalize([]byte(c.NormalizedBody))), "\n")
			if body != "" {
				buf.WriteByte('\n')
				buf.WriteString(body)
				buf.WriteByte('\n')
			}
		}
	}

	return buf.Bytes(), nil
}
