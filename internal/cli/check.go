package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/spf13/cobra"
)

type checkFindingJSON struct {
	File     string `json:"file,omitempty"`
	DocKey   string `json:"doc_key,omitempty"`
	RuleID   string `json:"rule_id,omitempty"`
	Severity string `json:"severity,omitempty"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

type checkReportJSON struct {
	OK           bool               `json:"ok"`
	FilesChecked int                `json:"files_checked"`
	Documents    int                `json:"documents"`
	RulesFile    string             `json:"rules_file,omitempty"`
	Findings     []checkFindingJSON `json:"findings"`
	Error        *jsonErrorDetail   `json:"error,omitempty"`
}

func newCheckCmd(rootOpts *rootOptions) *cobra.Command {
	var rulesPath string

	cmd := &cobra.Command{
		Use:   "check [--rules <path>] <ruta...>",
		Short: "Valida gramática estricta, doc_key único, referencias y reglas interdocumento",
		Long: "Descubre archivos Markdown en orden determinístico, valida frontmatter, gramática ATX,\n" +
			"unicidad de doc_key, términos exactos, referencias cruzadas y reglas en .lexdag/rules.yaml.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCheck(cmd, rootOpts, args, rulesPath)
		},
	}

	cmd.Flags().StringVar(&rulesPath, "rules", "", "Ruta explícita al archivo .lexdag/rules.yaml")
	return cmd
}

func runCheck(cmd *cobra.Command, rootOpts *rootOptions, args []string, explicitRules string) error {
	files, err := discoverMarkdownFiles(args)
	if err != nil {
		return newExitError(2, "IO_ERROR", err.Error(), err)
	}

	rulesFile, err := resolveRulesPath(explicitRules, args)
	if err != nil {
		return newExitError(2, "IO_ERROR", err.Error(), err)
	}

	docsByKey := make(map[string]*clause.Document, len(files))
	firstFileByKey := make(map[string]string, len(files))
	findings := make([]checkFindingJSON, 0)

	for _, path := range files {
		displayPath := filepath.ToSlash(path)
		raw, readErr := os.ReadFile(path) // #nosec G304 -- ruta descubierta desde argumentos explícitos
		if readErr != nil {
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer %q: %v", displayPath, readErr), readErr)
		}

		doc, parseErr := clause.ParseDocument(raw)
		if parseErr != nil {
			code, msg := extractDomainError(parseErr)
			findings = append(findings, checkFindingJSON{
				File:     displayPath,
				Severity: "error",
				Code:     code,
				Message:  msg,
			})
			continue
		}

		if prevFile, dup := firstFileByKey[doc.Meta.DocKey]; dup {
			findings = append(findings, checkFindingJSON{
				File:     displayPath,
				DocKey:   doc.Meta.DocKey,
				Severity: "error",
				Code:     "DUPLICATE_DOC_KEY",
				Message:  fmt.Sprintf("doc_key %q duplicado (ya declarado en %s)", doc.Meta.DocKey, prevFile),
			})
			continue
		}
		firstFileByKey[doc.Meta.DocKey] = displayPath
		docsByKey[doc.Meta.DocKey] = doc

		if _, hashErr := dag.HashDocV1(doc); hashErr != nil {
			code, msg := extractDomainError(hashErr)
			findings = append(findings, checkFindingJSON{
				File:     displayPath,
				DocKey:   doc.Meta.DocKey,
				Severity: "error",
				Code:     code,
				Message:  msg,
			})
		}

		for _, ref := range clause.CheckDanglingRefs(doc) {
			findings = append(findings, checkFindingJSON{
				File:     displayPath,
				DocKey:   doc.Meta.DocKey,
				Severity: "error",
				Code:     ref.Code,
				Message:  fmt.Sprintf("referencia colgante desde #%s hacia #%s", ref.FromClauseID, ref.TargetID),
			})
		}
	}

	rulesDisplay := ""
	if rulesFile != "" {
		rulesDisplay = filepath.ToSlash(rulesFile)
		rulesRaw, readErr := os.ReadFile(rulesFile) // #nosec G304 -- ruta de reglas resuelta desde --rules o .lexdag/rules.yaml
		if readErr != nil {
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer el archivo de reglas %q: %v", rulesDisplay, readErr), readErr)
		}
		rs, parseErr := dag.ParseRules(rulesRaw)
		if parseErr != nil {
			code, msg := extractDomainError(parseErr)
			if code == "" {
				code = dag.ErrCodeInvalidRulesFile
			}
			findings = append(findings, checkFindingJSON{
				File:     rulesDisplay,
				Severity: "error",
				Code:     code,
				Message:  msg,
			})
		} else {
			for _, rf := range dag.EvaluateRules(rs, docsByKey) {
				findings = append(findings, checkFindingJSON{
					File:     rulesDisplay,
					RuleID:   rf.RuleID,
					Severity: rf.Severity,
					Code:     rf.Code,
					Message:  rf.Message,
				})
			}
		}
	}

	sort.Slice(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		if a.RuleID != b.RuleID {
			return a.RuleID < b.RuleID
		}
		if a.DocKey != b.DocKey {
			return a.DocKey < b.DocKey
		}
		return a.Message < b.Message
	})

	report := checkReportJSON{
		OK:           len(findings) == 0,
		FilesChecked: len(files),
		Documents:    len(docsByKey),
		RulesFile:    rulesDisplay,
		Findings:     findings,
	}

	if len(findings) > 0 {
		msg := fmt.Sprintf("Se encontraron %d hallazgo(s) de validación", len(findings))
		report.Error = &jsonErrorDetail{
			Code:    "CHECK_FAILED",
			Message: msg,
		}
		if rootOpts.jsonOutput {
			_ = writeJSON(cmd.OutOrStdout(), report)
			return newPrintedExitError(1, "CHECK_FAILED", msg, nil)
		}
		w := cmd.OutOrStdout()
		for _, f := range findings {
			prefix := "[!]"
			if f.RuleID != "" {
				_, _ = fmt.Fprintf(w, "%s %s [%s] (regla %s, %s): %s\n", prefix, f.File, f.Code, f.RuleID, f.Severity, f.Message)
			} else {
				_, _ = fmt.Fprintf(w, "%s %s [%s]: %s\n", prefix, f.File, f.Code, f.Message)
			}
		}
		return newPrintedExitError(1, "CHECK_FAILED", msg, nil)
	}

	if rootOpts.jsonOutput {
		if err := writeJSON(cmd.OutOrStdout(), report); err != nil {
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo escribir la salida JSON: %v", err), err)
		}
		return nil
	}

	if rulesDisplay != "" {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Validación correcta: %d archivo(s), %d documento(s), reglas %s (0 hallazgos).\n",
			len(files), len(docsByKey), rulesDisplay)
	} else {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Validación correcta: %d archivo(s), %d documento(s) (0 hallazgos).\n",
			len(files), len(docsByKey))
	}
	return nil
}
