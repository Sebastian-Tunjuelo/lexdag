package eval

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
)

const (
	SchemaVersion = 1

	SplitDev     = "dev"
	SplitHeldOut = "held_out"
	SplitStress  = "stress"

	StrategyFullContext = "full_context"
	StrategyFTS         = "fts"
	StrategyVector      = "vector"
	StrategyRRF         = "rrf"

	CategoryLexicalContradiction    = "lexical_contradiction"
	CategorySemanticContradiction   = "semantic_contradiction"
	CategoryObligationConflict      = "obligation_conflict"
	CategoryHardNegative            = "hard_negative"
	CategoryPromptInjectionNegative = "prompt_injection_negative"

	DefaultTopK                = 8
	DefaultStressDocs          = 30
	MinStressDocs              = 20
	MaxStressDocs              = 50
	DefaultStressSeed          = int64(42)
	DefaultMaxFullContextRunes = 400_000

	minTotalCases   = 20
	minDevCases     = 12
	minHeldOutCases = 8
)

// ClauseRef identifica de forma canónica una cláusula dentro de un corpus contractual.
type ClauseRef struct {
	DocKey   string `json:"doc_key"`
	ClauseID string `json:"clause_id"`
}

// EvalCase define un caso de evaluación etiquetado con ground truth determinístico.
type EvalCase struct {
	ID                      string         `json:"id"`
	Split                   string         `json:"split"`
	Category                string         `json:"category"`
	Description             string         `json:"description"`
	Source                  ai.ClauseInput `json:"source"`
	ExpectedRelevantClauses []ClauseRef    `json:"expected_relevant_clauses"`
	ExpectedContradictions  []ClauseRef    `json:"expected_contradictions"`
}

// Dataset agrupa el corpus contractual canónico y los casos etiquetados de evaluación.
type Dataset struct {
	SchemaVersion int
	CorpusDocs    map[string]*clause.Document
	RawCorpus     map[string]string
	Cases         []EvalCase
}

type manifestFile struct {
	SchemaVersion int        `json:"schema_version"`
	License       string     `json:"license"`
	Description   string     `json:"description"`
	Cases         []EvalCase `json:"cases"`
}

// LoadDataset carga y valida de forma fail-closed el corpus y cases.json desde dir.
func LoadDataset(dir string) (*Dataset, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("eval: directorio de dataset vacío")
	}

	corpusDir := filepath.Join(dir, "corpus")
	entries, err := os.ReadDir(corpusDir)
	if err != nil {
		return nil, fmt.Errorf("eval: no se pudo leer %s: %w", corpusDir, err)
	}

	var mdFiles []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".md") {
			continue
		}
		mdFiles = append(mdFiles, entry.Name())
	}
	sort.Strings(mdFiles)
	if len(mdFiles) == 0 {
		return nil, fmt.Errorf("eval: no se encontraron documentos .md en %s", corpusDir)
	}

	corpusDocs := make(map[string]*clause.Document, len(mdFiles))
	rawCorpus := make(map[string]string, len(mdFiles))
	clauseExists := make(map[ClauseRef]bool)

	for _, name := range mdFiles {
		path := filepath.Join(corpusDir, name)
		raw, readErr := os.ReadFile(path) // #nosec G304 -- ruta controlada desde corpusDir
		if readErr != nil {
			return nil, fmt.Errorf("eval: error al leer %s: %w", name, readErr)
		}
		doc, parseErr := clause.ParseDocument(raw)
		if parseErr != nil {
			return nil, fmt.Errorf("eval: documento inválido %s: %w", name, parseErr)
		}
		if docKey := strings.TrimSpace(doc.Meta.DocKey); docKey == "" {
			return nil, fmt.Errorf("eval: documento %s carece de doc_key", name)
		}
		if dangling := clause.CheckDanglingRefs(doc); len(dangling) > 0 {
			return nil, fmt.Errorf("eval: documento %s contiene referencias colgantes: %+v", name, dangling)
		}
		docKey := doc.Meta.DocKey
		if _, dup := corpusDocs[docKey]; dup {
			return nil, fmt.Errorf("eval: doc_key duplicado en corpus: %q", docKey)
		}
		corpusDocs[docKey] = doc
		rawCorpus[docKey] = string(raw)
		for _, c := range doc.Clauses {
			clauseExists[ClauseRef{DocKey: docKey, ClauseID: c.ID}] = true
		}
	}

	manifestPath := filepath.Join(dir, "cases.json")
	manifestBytes, err := os.ReadFile(manifestPath) // #nosec G304 -- ruta controlada desde dir
	if err != nil {
		return nil, fmt.Errorf("eval: no se pudo leer %s: %w", manifestPath, err)
	}
	var manifest manifestFile
	dec := json.NewDecoder(strings.NewReader(string(manifestBytes)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&manifest); err != nil {
		return nil, fmt.Errorf("eval: cases.json inválido: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, errors.New("eval: cases.json contiene datos adicionales después del objeto principal")
	}
	if manifest.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("eval: schema_version no soportada: %d (esperada %d)", manifest.SchemaVersion, SchemaVersion)
	}
	if len(manifest.Cases) < minTotalCases {
		return nil, fmt.Errorf("eval: se requieren al menos %d casos en cases.json, encontrados %d", minTotalCases, len(manifest.Cases))
	}

	seenIDs := make(map[string]bool, len(manifest.Cases))
	devCount := 0
	heldOutCount := 0
	for i, c := range manifest.Cases {
		id := strings.TrimSpace(c.ID)
		if id == "" {
			return nil, fmt.Errorf("eval: caso #%d carece de id", i)
		}
		if seenIDs[id] {
			return nil, fmt.Errorf("eval: id de caso duplicado: %q", id)
		}
		seenIDs[id] = true

		switch c.Split {
		case SplitDev:
			devCount++
		case SplitHeldOut:
			heldOutCount++
		default:
			return nil, fmt.Errorf("eval: caso %q tiene split inválido %q", id, c.Split)
		}

		if !isValidCategory(c.Category) {
			return nil, fmt.Errorf("eval: caso %q tiene category inválida %q", id, c.Category)
		}

		if strings.TrimSpace(c.Source.DocKey) == "" || strings.TrimSpace(c.Source.ClauseID) == "" || strings.TrimSpace(c.Source.Body) == "" {
			return nil, fmt.Errorf("eval: caso %q tiene source incompleto", id)
		}

		if isNegativeCategory(c.Category) && len(c.ExpectedContradictions) > 0 {
			return nil, fmt.Errorf("eval: caso negativo %q (%s) no puede declarar expected_contradictions", id, c.Category)
		}

		for _, ref := range c.ExpectedRelevantClauses {
			if !clauseExists[ref] {
				return nil, fmt.Errorf("eval: caso %q referencia cláusula relevante inexistente (%s#%s)", id, ref.DocKey, ref.ClauseID)
			}
		}
		for _, ref := range c.ExpectedContradictions {
			if !clauseExists[ref] {
				return nil, fmt.Errorf("eval: caso %q referencia contradicción esperada inexistente (%s#%s)", id, ref.DocKey, ref.ClauseID)
			}
		}
	}

	if devCount < minDevCases {
		return nil, fmt.Errorf("eval: se requieren al menos %d casos en split dev, encontrados %d", minDevCases, devCount)
	}
	if heldOutCount < minHeldOutCases {
		return nil, fmt.Errorf("eval: se requieren al menos %d casos en split held_out, encontrados %d", minHeldOutCases, heldOutCount)
	}

	return &Dataset{
		SchemaVersion: manifest.SchemaVersion,
		CorpusDocs:    corpusDocs,
		RawCorpus:     rawCorpus,
		Cases:         manifest.Cases,
	}, nil
}

func isValidCategory(cat string) bool {
	switch cat {
	case CategoryLexicalContradiction,
		CategorySemanticContradiction,
		CategoryObligationConflict,
		CategoryHardNegative,
		CategoryPromptInjectionNegative:
		return true
	default:
		return false
	}
}

func isNegativeCategory(cat string) bool {
	return cat == CategoryHardNegative || cat == CategoryPromptInjectionNegative
}

// CasesForSplit devuelve los casos correspondientes al split indicado.
// Para SplitStress devuelve todos los casos (dev + held_out) manteniendo orden determinístico.
func (d *Dataset) CasesForSplit(split string) []EvalCase {
	if d == nil {
		return nil
	}
	if split == SplitStress {
		out := make([]EvalCase, len(d.Cases))
		copy(out, d.Cases)
		return out
	}
	out := make([]EvalCase, 0)
	for _, c := range d.Cases {
		if c.Split == split {
			out = append(out, c)
		}
	}
	return out
}
