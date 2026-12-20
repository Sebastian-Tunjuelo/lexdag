package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/spf13/cobra"
)

type diffTermValueJSON struct {
	Dimension      string `json:"dimension"`
	Currency       string `json:"currency,omitempty"`
	CanonicalUnit  string `json:"canonical_unit"`
	CanonicalValue string `json:"canonical_value"`
}

type diffTermChangeJSON struct {
	Key string             `json:"key"`
	Old *diffTermValueJSON `json:"old,omitempty"`
	New *diffTermValueJSON `json:"new,omitempty"`
}

type diffClauseChangeJSON struct {
	ClauseID     string `json:"clause_id"`
	Added        bool   `json:"added"`
	Removed      bool   `json:"removed"`
	Modified     bool   `json:"modified"`
	Moved        bool   `json:"moved"`
	LevelChanged bool   `json:"level_changed"`
	OldParent    string `json:"old_parent"`
	NewParent    string `json:"new_parent"`
	OldPos       int    `json:"old_pos"`
	NewPos       int    `json:"new_pos"`
	OldLevel     int    `json:"old_level"`
	NewLevel     int    `json:"new_level"`
}

type diffReportJSON struct {
	OK              bool                   `json:"ok"`
	DocKey          string                 `json:"doc_key"`
	HasChanges      bool                   `json:"has_changes"`
	MetadataChanged bool                   `json:"metadata_changed"`
	OldTitle        string                 `json:"old_title"`
	NewTitle        string                 `json:"new_title"`
	OldDocType      string                 `json:"old_doc_type"`
	NewDocType      string                 `json:"new_doc_type"`
	PreambleChanged bool                   `json:"preamble_changed"`
	RulesChanged    bool                   `json:"rules_changed"`
	OldRulesHash    string                 `json:"old_rules_hash,omitempty"`
	NewRulesHash    string                 `json:"new_rules_hash,omitempty"`
	TermChanges     []diffTermChangeJSON   `json:"term_changes"`
	Clauses         []diffClauseChangeJSON `json:"clauses"`
}

func newDiffCmd(rootOpts *rootOptions) *cobra.Command {
	var exitCode bool
	var rulesBase string
	var rulesTarget string

	cmd := &cobra.Command{
		Use:   "diff [--exit-code] [--rules-base <path>] [--rules-target <path>] <base.md> <target.md>",
		Short: "Compara dos documentos contractuales con banderas ortogonales por cláusula",
		Long: "Calcula diferencias estructurales ortogonales (Añadida, Eliminada, Modificada, Movida,\n" +
			"Nivel cambiado), metadatos, preámbulo, términos exactos y reglas interdocumento opcionales.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDiff(cmd, rootOpts, args[0], args[1], rulesBase, rulesTarget, exitCode)
		},
	}

	cmd.Flags().BoolVar(&exitCode, "exit-code", false, "Salir con código 1 si existen cambios")
	cmd.Flags().StringVar(&rulesBase, "rules-base", "", "Archivo .lexdag/rules.yaml de la versión base")
	cmd.Flags().StringVar(&rulesTarget, "rules-target", "", "Archivo .lexdag/rules.yaml de la versión objetivo")

	return cmd
}

func toTermValueJSON(t *dag.CanonicalTerm) *diffTermValueJSON {
	if t == nil {
		return nil
	}
	return &diffTermValueJSON{
		Dimension:      string(t.Dimension),
		Currency:       t.Currency,
		CanonicalUnit:  t.CanonicalUnit,
		CanonicalValue: t.CanonicalValue,
	}
}

func runDiff(cmd *cobra.Command, rootOpts *rootOptions, basePath, targetPath, rulesBasePath, rulesTargetPath string, exitCode bool) error {
	baseDoc, _, err := readAndParseDocument(basePath)
	if err != nil {
		return err
	}
	targetDoc, _, err := readAndParseDocument(targetPath)
	if err != nil {
		return err
	}

	docDiff, err := dag.DiffDocuments(baseDoc, targetDoc)
	if err != nil {
		code, msg := extractDomainError(err)
		return newExitError(1, code, msg, err)
	}

	var oldRulesHash, newRulesHash string
	if rulesBasePath != "" {
		_, oldRulesHash, err = readAndParseRules(rulesBasePath)
		if err != nil {
			return err
		}
	}
	if rulesTargetPath != "" {
		_, newRulesHash, err = readAndParseRules(rulesTargetPath)
		if err != nil {
			return err
		}
	}
	rulesChanged := oldRulesHash != newRulesHash

	termChanges := make([]diffTermChangeJSON, 0, len(docDiff.TermChanges))
	for _, tc := range docDiff.TermChanges {
		termChanges = append(termChanges, diffTermChangeJSON{
			Key: tc.Key,
			Old: toTermValueJSON(tc.Old),
			New: toTermValueJSON(tc.New),
		})
	}

	clauseIDs := make([]string, 0, len(docDiff.Clauses))
	for id := range docDiff.Clauses {
		clauseIDs = append(clauseIDs, id)
	}
	sort.Strings(clauseIDs)

	clauses := make([]diffClauseChangeJSON, 0, len(clauseIDs))
	for _, id := range clauseIDs {
		ch := docDiff.Clauses[id]
		clauses = append(clauses, diffClauseChangeJSON{
			ClauseID:     ch.ID,
			Added:        ch.Added,
			Removed:      ch.Removed,
			Modified:     ch.Modified,
			Moved:        ch.Moved,
			LevelChanged: ch.LevelChanged,
			OldParent:    ch.OldParent,
			NewParent:    ch.NewParent,
			OldPos:       ch.OldPos,
			NewPos:       ch.NewPos,
			OldLevel:     ch.OldLevel,
			NewLevel:     ch.NewLevel,
		})
	}

	hasChanges := docDiff.MetadataChanged || docDiff.PreambleChanged || rulesChanged || len(termChanges) > 0 || len(clauses) > 0

	report := diffReportJSON{
		OK:              true,
		DocKey:          docDiff.DocKey,
		HasChanges:      hasChanges,
		MetadataChanged: docDiff.MetadataChanged,
		OldTitle:        docDiff.OldTitle,
		NewTitle:        docDiff.NewTitle,
		OldDocType:      docDiff.OldDocType,
		NewDocType:      docDiff.NewDocType,
		PreambleChanged: docDiff.PreambleChanged,
		RulesChanged:    rulesChanged,
		OldRulesHash:    oldRulesHash,
		NewRulesHash:    newRulesHash,
		TermChanges:     termChanges,
		Clauses:         clauses,
	}

	if rootOpts.jsonOutput {
		if err := writeJSON(cmd.OutOrStdout(), report); err != nil {
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo escribir la salida JSON: %v", err), err)
		}
	} else {
		renderDiffHuman(cmd, report)
	}

	if exitCode && hasChanges {
		return newPrintedExitError(1, "CHANGES_DETECTED", "Se detectaron cambios entre los documentos", nil)
	}
	return nil
}

func renderDiffHuman(cmd *cobra.Command, r diffReportJSON) {
	w := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(w, "Documento: %s\n", r.DocKey)
	if !r.HasChanges {
		_, _ = fmt.Fprintln(w, "Sin cambios estructurales.")
		return
	}

	if r.MetadataChanged {
		if r.OldTitle != r.NewTitle {
			_, _ = fmt.Fprintf(w, "[~] Metadato title: %q -> %q\n", r.OldTitle, r.NewTitle)
		}
		if r.OldDocType != r.NewDocType {
			_, _ = fmt.Fprintf(w, "[~] Metadato doc_type: %q -> %q\n", r.OldDocType, r.NewDocType)
		}
	}
	if r.PreambleChanged {
		_, _ = fmt.Fprintln(w, "[~] Preámbulo (#preambulo) modificado")
	}
	if r.RulesChanged {
		_, _ = fmt.Fprintf(w, "[~] Reglas interdocumento modificadas (%s -> %s)\n", shortHash(r.OldRulesHash), shortHash(r.NewRulesHash))
	}

	for _, tc := range r.TermChanges {
		switch {
		case tc.Old == nil && tc.New != nil:
			_, _ = fmt.Fprintf(w, "[+] Término %s: %s %s\n", tc.Key, tc.New.CanonicalValue, tc.New.CanonicalUnit)
		case tc.Old != nil && tc.New == nil:
			_, _ = fmt.Fprintf(w, "[-] Término %s: %s %s\n", tc.Key, tc.Old.CanonicalValue, tc.Old.CanonicalUnit)
		case tc.Old != nil && tc.New != nil:
			_, _ = fmt.Fprintf(w, "[~] Término %s: %s %s -> %s %s\n",
				tc.Key, tc.Old.CanonicalValue, tc.Old.CanonicalUnit, tc.New.CanonicalValue, tc.New.CanonicalUnit)
		}
	}

	for _, c := range r.Clauses {
		var labels []string
		symbol := "[~]"
		switch {
		case c.Added:
			symbol = "[+]"
			labels = append(labels, "Añadida")
		case c.Removed:
			symbol = "[-]"
			labels = append(labels, "Eliminada")
		default:
			if c.Modified {
				labels = append(labels, "Modificada")
			}
			if c.Moved {
				if !c.Modified {
					symbol = "[↔]"
				}
				labels = append(labels, "Movida")
			}
			if c.LevelChanged {
				labels = append(labels, fmt.Sprintf("Nivel %d->%d", c.OldLevel, c.NewLevel))
			}
		}

		detail := fmt.Sprintf("%s #%s (%s)", symbol, c.ClauseID, strings.Join(labels, ", "))
		if c.Moved {
			detail += fmt.Sprintf(" padre:%s->%s pos:%d->%d", parentLabel(c.OldParent), parentLabel(c.NewParent), c.OldPos, c.NewPos)
		}
		_, _ = fmt.Fprintln(w, detail)
	}
}

func parentLabel(p string) string {
	if p == "" {
		return "raíz"
	}
	return "#" + p
}

func shortHash(h string) string {
	if h == "" {
		return "ninguno"
	}
	if len(h) > 12 {
		return h[:12]
	}
	return h
}
