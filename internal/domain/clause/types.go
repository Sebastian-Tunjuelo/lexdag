package clause

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// RawScalar preserva literalmente el texto de un valor escalar YAML válido
// (!!str, !!int o !!float), rechazando nulos, booleanos, listas y mapas.
// Aplicarlo al campo Value mantiene activo yaml.Decoder.KnownFields(true) sobre RawTerm.
type RawScalar string

// UnmarshalYAML valida estrictamente que el nodo sea un escalar numérico o cadena.
func (r *RawScalar) UnmarshalYAML(node *yaml.Node) error {
	if node == nil || node.Kind != yaml.ScalarNode {
		return fmt.Errorf("el valor del término debe ser escalar (texto o número)")
	}
	switch node.Tag {
	case "!!str", "!!int", "!!float":
		*r = RawScalar(node.Value)
		return nil
	default:
		return fmt.Errorf("tipo escalar no permitido %q para el valor del término", node.Tag)
	}
}

// RawTerm conserva un término de portada en crudo para su normalización posterior en SPEC-03.
type RawTerm struct {
	Value RawScalar `yaml:"value"`
	Unit  string    `yaml:"unit"`
}

// Frontmatter representa los metadatos obligatorios y términos opcionales del documento.
type Frontmatter struct {
	DocKey  string             `yaml:"doc_key"`
	Title   string             `yaml:"title"`
	DocType string             `yaml:"doc_type"`
	Terms   map[string]RawTerm `yaml:"terms"`
}

// Clause representa una cláusula individual del documento canónico.
// NormalizedBody excluye el contenido de sus subcláusulas hijas.
type Clause struct {
	ID                string
	Level             int
	ParentID          string
	Position          int // índice 0-based entre hermanas
	RawHeading        string
	NormalizedHeading string
	NormalizedBody    string
	Links             []string // IDs internos referenciados (#target)
}

// Document representa un contrato canónico normalizado y parseado.
type Document struct {
	Meta          Frontmatter
	Preamble      string
	PreambleLinks []string // IDs internos referenciados desde el preámbulo
	Clauses       []Clause
	ByID          map[string]int
}

// DanglingRef describe una referencia interna [texto](#target) cuyo destino no existe.
type DanglingRef struct {
	Code         string // "DANGLING_CLAUSE_REFERENCE"
	FromClauseID string // clause_id o "preambulo"
	TargetID     string
}
