package dag

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"gopkg.in/yaml.v3"
)

// RuleRef referencia un término específico dentro de un documento por su doc_key.
type RuleRef struct {
	DocKey string `yaml:"doc_key"`
	Term   string `yaml:"term"`
}

// Rule describe una invariante cuantitativa interdocumento en .lexdag/rules.yaml.
type Rule struct {
	ID      string  `yaml:"id"`
	Left    RuleRef `yaml:"left"`
	Op      string  `yaml:"op"` // "=", "<=", ">="
	Right   RuleRef `yaml:"right"`
	Message string  `yaml:"message"`
}

// RuleSet representa el archivo .lexdag/rules.yaml validado en memoria.
type RuleSet struct {
	Version int    `yaml:"version"`
	Rules   []Rule `yaml:"rules"`
}

// RuleFinding representa el resultado de una regla violada o no evaluable.
type RuleFinding struct {
	RuleID   string
	Severity string // "critical"
	Code     string // "TERM_RULE_VIOLATION" | "UNSUPPORTED_TERM_UNIT"
	Message  string
}

func isValidRuleOp(op string) bool {
	switch op {
	case "=", "<=", ">=":
		return true
	default:
		return false
	}
}

func sortRulesCopy(rules []Rule) []Rule {
	sorted := make([]Rule, len(rules))
	copy(sorted, rules)
	sort.Slice(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		if a.Left.DocKey != b.Left.DocKey {
			return a.Left.DocKey < b.Left.DocKey
		}
		if a.Left.Term != b.Left.Term {
			return a.Left.Term < b.Left.Term
		}
		if a.Op != b.Op {
			return a.Op < b.Op
		}
		if a.Right.DocKey != b.Right.DocKey {
			return a.Right.DocKey < b.Right.DocKey
		}
		if a.Right.Term != b.Right.Term {
			return a.Right.Term < b.Right.Term
		}
		return a.Message < b.Message
	})
	return sorted
}

// ParseRules decodifica y valida estrictamente un archivo .lexdag/rules.yaml en memoria.
func ParseRules(raw []byte) (RuleSet, error) {
	norm := clause.Normalize(raw)
	if len(bytes.TrimSpace(norm)) == 0 {
		return RuleSet{}, newDomainError(ErrCodeInvalidRulesFile, "archivo de reglas vacío", nil)
	}

	var rs RuleSet
	dec := yaml.NewDecoder(bytes.NewReader(norm))
	dec.KnownFields(true)
	if err := dec.Decode(&rs); err != nil {
		return RuleSet{}, newDomainError(ErrCodeInvalidRulesFile, "YAML de reglas inválido", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return RuleSet{}, newDomainError(ErrCodeInvalidRulesFile, "el archivo de reglas debe contener un único documento YAML", err)
	}

	if rs.Version != 1 {
		return RuleSet{}, newDomainError(ErrCodeInvalidRulesFile, fmt.Sprintf("versión de reglas no soportada: %d (esperada: 1)", rs.Version), nil)
	}

	seen := make(map[string]struct{}, len(rs.Rules))
	for i, r := range rs.Rules {
		if !validIDRe.MatchString(r.ID) {
			return RuleSet{}, newDomainError(ErrCodeInvalidRulesFile, fmt.Sprintf("regla #%d tiene id inválido %q", i, r.ID), nil)
		}
		if _, dup := seen[r.ID]; dup {
			return RuleSet{}, newDomainError(ErrCodeInvalidRulesFile, fmt.Sprintf("id de regla duplicado %q", r.ID), nil)
		}
		seen[r.ID] = struct{}{}

		if !validIDRe.MatchString(r.Left.DocKey) {
			return RuleSet{}, newDomainError(ErrCodeInvalidRulesFile, fmt.Sprintf("regla %q: left.doc_key inválido %q", r.ID, r.Left.DocKey), nil)
		}
		if !validIDRe.MatchString(r.Right.DocKey) {
			return RuleSet{}, newDomainError(ErrCodeInvalidRulesFile, fmt.Sprintf("regla %q: right.doc_key inválido %q", r.ID, r.Right.DocKey), nil)
		}
		if strings.TrimSpace(r.Left.Term) == "" {
			return RuleSet{}, newDomainError(ErrCodeInvalidRulesFile, fmt.Sprintf("regla %q: left.term vacío", r.ID), nil)
		}
		if strings.TrimSpace(r.Right.Term) == "" {
			return RuleSet{}, newDomainError(ErrCodeInvalidRulesFile, fmt.Sprintf("regla %q: right.term vacío", r.ID), nil)
		}
		if !isValidRuleOp(r.Op) {
			return RuleSet{}, newDomainError(ErrCodeInvalidRulesFile, fmt.Sprintf("regla %q: operador no soportado %q", r.ID, r.Op), nil)
		}
	}

	return rs, nil
}

// HashRulesV1 calcula el SHA-256 canónico hex del RuleSet independiente del orden de declaración.
func HashRulesV1(rs RuleSet) string {
	h := sha256.New()
	writeField(h, "lexdag-rules-v1")
	writeNonNegInt(h, rs.Version)

	sorted := sortRulesCopy(rs.Rules)
	writeNonNegInt(h, len(sorted))
	for _, r := range sorted {
		writeField(h, r.ID)
		writeField(h, r.Left.DocKey)
		writeField(h, r.Left.Term)
		writeField(h, r.Op)
		writeField(h, r.Right.DocKey)
		writeField(h, r.Right.Term)
		writeField(h, r.Message)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func formatViolationMessage(rule Rule, fallback string) string {
	if strings.TrimSpace(rule.Message) != "" {
		return fmt.Sprintf("%s (%s)", rule.Message, fallback)
	}
	return fallback
}

// EvaluateRules evalúa de forma determinística todas las reglas del RuleSet contra los documentos dados.
func EvaluateRules(rs RuleSet, docs map[string]*clause.Document) []RuleFinding {
	if len(rs.Rules) == 0 {
		return nil
	}

	sorted := sortRulesCopy(rs.Rules)
	var findings []RuleFinding

	for _, r := range sorted {
		leftDoc := docs[r.Left.DocKey]
		if leftDoc == nil {
			findings = append(findings, RuleFinding{
				RuleID:   r.ID,
				Severity: RuleSeverityCritical,
				Code:     RuleFindingCodeViolation,
				Message:  formatViolationMessage(r, fmt.Sprintf("documento ausente %q", r.Left.DocKey)),
			})
			continue
		}
		rightDoc := docs[r.Right.DocKey]
		if rightDoc == nil {
			findings = append(findings, RuleFinding{
				RuleID:   r.ID,
				Severity: RuleSeverityCritical,
				Code:     RuleFindingCodeViolation,
				Message:  formatViolationMessage(r, fmt.Sprintf("documento ausente %q", r.Right.DocKey)),
			})
			continue
		}

		leftRaw, okLeft := leftDoc.Meta.Terms[r.Left.Term]
		if !okLeft {
			findings = append(findings, RuleFinding{
				RuleID:   r.ID,
				Severity: RuleSeverityCritical,
				Code:     RuleFindingCodeViolation,
				Message:  formatViolationMessage(r, fmt.Sprintf("término ausente %s.%s", r.Left.DocKey, r.Left.Term)),
			})
			continue
		}
		rightRaw, okRight := rightDoc.Meta.Terms[r.Right.Term]
		if !okRight {
			findings = append(findings, RuleFinding{
				RuleID:   r.ID,
				Severity: RuleSeverityCritical,
				Code:     RuleFindingCodeViolation,
				Message:  formatViolationMessage(r, fmt.Sprintf("término ausente %s.%s", r.Right.DocKey, r.Right.Term)),
			})
			continue
		}

		leftTerm, err := ParseTerm(leftRaw)
		if err != nil {
			findings = append(findings, RuleFinding{
				RuleID:   r.ID,
				Severity: RuleSeverityCritical,
				Code:     ErrCodeUnsupportedTermUnit,
				Message:  formatViolationMessage(r, fmt.Sprintf("término inválido %s.%s: %v", r.Left.DocKey, r.Left.Term, err)),
			})
			continue
		}
		rightTerm, err := ParseTerm(rightRaw)
		if err != nil {
			findings = append(findings, RuleFinding{
				RuleID:   r.ID,
				Severity: RuleSeverityCritical,
				Code:     ErrCodeUnsupportedTermUnit,
				Message:  formatViolationMessage(r, fmt.Sprintf("término inválido %s.%s: %v", r.Right.DocKey, r.Right.Term, err)),
			})
			continue
		}

		cmp, err := CompareTerms(leftTerm, rightTerm)
		if err != nil {
			findings = append(findings, RuleFinding{
				RuleID:   r.ID,
				Severity: RuleSeverityCritical,
				Code:     ErrCodeUnsupportedTermUnit,
				Message:  formatViolationMessage(r, err.Error()),
			})
			continue
		}

		var satisfied bool
		switch r.Op {
		case "=":
			satisfied = cmp == 0
		case "<=":
			satisfied = cmp <= 0
		case ">=":
			satisfied = cmp >= 0
		default:
			findings = append(findings, RuleFinding{
				RuleID:   r.ID,
				Severity: RuleSeverityCritical,
				Code:     RuleFindingCodeViolation,
				Message:  formatViolationMessage(r, fmt.Sprintf("operador no soportado %q", r.Op)),
			})
			continue
		}

		if !satisfied {
			detail := fmt.Sprintf(
				"violación %s.%s (%s %s) %s %s.%s (%s %s)",
				r.Left.DocKey, r.Left.Term, leftTerm.CanonicalValue, leftTerm.CanonicalUnit,
				r.Op,
				r.Right.DocKey, r.Right.Term, rightTerm.CanonicalValue, rightTerm.CanonicalUnit,
			)
			findings = append(findings, RuleFinding{
				RuleID:   r.ID,
				Severity: RuleSeverityCritical,
				Code:     RuleFindingCodeViolation,
				Message:  formatViolationMessage(r, detail),
			})
		}
	}

	return findings
}
