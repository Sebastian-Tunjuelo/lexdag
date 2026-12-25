package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/spf13/cobra"
)

type mergeConflictJSON struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Base   string `json:"base"`
	Ours   string `json:"ours"`
	Theirs string `json:"theirs"`
}

type mergeDriverErrorJSON struct {
	OK        bool                `json:"ok"`
	Pathname  string              `json:"pathname,omitempty"`
	Conflicts []mergeConflictJSON `json:"conflicts"`
	Error     jsonErrorDetail     `json:"error"`
}

func newMergeDriverCmd(rootOpts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "merge-driver <base:%O> <ours:%A> <theirs:%B> [marker-size:%L] [pathname:%P]",
		Short: "Driver de fusión semántica de 3 vías para Git",
		Long: "Implementa el protocolo oficial de Git merge driver (merge.lexdag.driver).\n" +
			"Si no hay conflictos, sobrescribe %A con el documento fusionado y sale con 0.\n" +
			"Ante conflictos o errores fatales (fail-closed), sale con 1.",
		Args: cobra.RangeArgs(3, 5),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMergeDriver(cmd, rootOpts, args)
		},
	}
	return cmd
}

func runMergeDriver(cmd *cobra.Command, rootOpts *rootOptions, args []string) error {
	basePath := args[0]
	oursPath := args[1]
	theirsPath := args[2]

	markerSize := 7
	if len(args) >= 4 && strings.TrimSpace(args[3]) != "" {
		parsed, err := strconv.Atoi(strings.TrimSpace(args[3]))
		if err != nil || parsed < 1 || parsed > 64 {
			msg := fmt.Sprintf("marker-size inválido %q (se esperaba un entero entre 1 y 64)", args[3])
			return failClosedMerge(cmd, rootOpts, "INVALID_ARGUMENTS", msg, nil)
		}
		markerSize = parsed
	}

	pathname := ""
	if len(args) >= 5 {
		pathname = args[4]
	}

	baseDoc, err := readMergeDoc(basePath)
	if err != nil {
		code, msg := err.ErrCode, err.Message
		return failClosedMerge(cmd, rootOpts, code, msg, err.Cause)
	}
	oursDoc, err := readMergeDoc(oursPath)
	if err != nil {
		code, msg := err.ErrCode, err.Message
		return failClosedMerge(cmd, rootOpts, code, msg, err.Cause)
	}
	theirsDoc, err := readMergeDoc(theirsPath)
	if err != nil {
		code, msg := err.ErrCode, err.Message
		return failClosedMerge(cmd, rootOpts, code, msg, err.Cause)
	}

	res, mergeErr := dag.ThreeWayMerge(baseDoc, oursDoc, theirsDoc)
	if mergeErr != nil {
		code, msg := extractDomainError(mergeErr)
		if code == "" {
			code = "MERGE_ERROR"
		}
		return failClosedMerge(cmd, rootOpts, code, msg, mergeErr)
	}

	perm := fileModeOrDefault(oursPath, 0o644)

	if !res.HasConflicts() {
		rendered, renderErr := dag.RenderDocument(res.Document)
		if renderErr != nil {
			code, msg := extractDomainError(renderErr)
			if code == "" {
				code = "RENDER_ERROR"
			}
			return failClosedMerge(cmd, rootOpts, code, msg, renderErr)
		}
		if writeErr := writeFileAtomic(oursPath, rendered, perm); writeErr != nil {
			return failClosedMerge(cmd, rootOpts, "IO_ERROR", fmt.Sprintf("No se pudo escribir el resultado en %q: %v", oursPath, writeErr), writeErr)
		}
		if rootOpts.jsonOutput {
			_ = writeJSON(cmd.OutOrStdout(), map[string]any{
				"ok":        true,
				"merged":    true,
				"pathname":  pathname,
				"conflicts": []mergeConflictJSON{},
			})
		}
		return nil
	}

	// Hay conflictos estructurales: escribir marcadores estándar (ours, base, theirs) en %A.
	conflictDoc, renderErr := renderConflictDocument(oursDoc, res.Conflicts, markerSize)
	if renderErr != nil {
		code, msg := extractDomainError(renderErr)
		if code == "" {
			code = "RENDER_ERROR"
		}
		return failClosedMerge(cmd, rootOpts, code, msg, renderErr)
	}
	if writeErr := writeFileAtomic(oursPath, conflictDoc, perm); writeErr != nil {
		return failClosedMerge(cmd, rootOpts, "IO_ERROR", fmt.Sprintf("No se pudo escribir marcadores de conflicto en %q: %v", oursPath, writeErr), writeErr)
	}

	msg := fmt.Sprintf("Se detectaron %d conflicto(s) estructural(es) durante la fusión de 3 vías", len(res.Conflicts))
	if pathname != "" {
		msg = fmt.Sprintf("%s: %s", filepath.ToSlash(pathname), msg)
	}

	if rootOpts.jsonOutput {
		jConflicts := make([]mergeConflictJSON, 0, len(res.Conflicts))
		for _, c := range res.Conflicts {
			jConflicts = append(jConflicts, mergeConflictJSON{
				Kind:   string(c.Kind),
				Target: c.Target,
				Base:   c.Base,
				Ours:   c.Ours,
				Theirs: c.Theirs,
			})
		}
		_ = writeJSON(cmd.OutOrStdout(), mergeDriverErrorJSON{
			OK:        false,
			Pathname:  pathname,
			Conflicts: jConflicts,
			Error: jsonErrorDetail{
				Code:    dag.ErrCodeMergeConflict,
				Message: msg,
			},
		})
	} else {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error [%s]: %s\n", dag.ErrCodeMergeConflict, msg)
		for _, c := range res.Conflicts {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "  [!] Conflicto (%s) en %s\n", c.Kind, c.Target)
		}
	}
	return newPrintedExitError(1, dag.ErrCodeMergeConflict, msg, res.ConflictError())
}

func readMergeDoc(path string) (*clause.Document, *ExitError) {
	raw, err := os.ReadFile(path) // #nosec G304 -- ruta %O/%A/%B entregada por Git
	if err != nil {
		return nil, newExitError(1, "IO_ERROR", fmt.Sprintf("No se pudo leer %q: %v", path, err), err)
	}
	doc, err := clause.ParseDocument(raw)
	if err != nil {
		code, msg := extractDomainError(err)
		return nil, newExitError(1, code, fmt.Sprintf("%s: %s", filepath.ToSlash(path), msg), err)
	}
	return doc, nil
}

func failClosedMerge(cmd *cobra.Command, rootOpts *rootOptions, code, msg string, cause error) *ExitError {
	if code == "" {
		code = "MERGE_ERROR"
	}
	if rootOpts.jsonOutput {
		writeJSONError(cmd.OutOrStdout(), code, msg, nil, nil)
	} else {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error [%s]: %s\n", code, msg)
	}
	return newPrintedExitError(1, code, msg, cause)
}

func formatConflictBlock(markerLen int, c dag.MergeConflict) string {
	var b strings.Builder
	lt := strings.Repeat("<", markerLen)
	bar := strings.Repeat("|", markerLen)
	eq := strings.Repeat("=", markerLen)
	gt := strings.Repeat(">", markerLen)

	b.WriteString(lt)
	b.WriteString(" ours (")
	b.WriteString(string(c.Kind))
	b.WriteByte(':')
	b.WriteString(c.Target)
	b.WriteString(")\n")
	if c.Ours != "" {
		b.WriteString(c.Ours)
		if !strings.HasSuffix(c.Ours, "\n") {
			b.WriteByte('\n')
		}
	}

	b.WriteString(bar)
	b.WriteString(" base (")
	b.WriteString(string(c.Kind))
	b.WriteByte(':')
	b.WriteString(c.Target)
	b.WriteString(")\n")
	if c.Base != "" {
		b.WriteString(c.Base)
		if !strings.HasSuffix(c.Base, "\n") {
			b.WriteByte('\n')
		}
	}

	b.WriteString(eq)
	b.WriteByte('\n')
	if c.Theirs != "" {
		b.WriteString(c.Theirs)
		if !strings.HasSuffix(c.Theirs, "\n") {
			b.WriteByte('\n')
		}
	}

	b.WriteString(gt)
	b.WriteString(" theirs (")
	b.WriteString(string(c.Kind))
	b.WriteByte(':')
	b.WriteString(c.Target)
	b.WriteString(")\n")
	return b.String()
}

func renderConflictDocument(oursDoc *clause.Document, conflicts []dag.MergeConflict, markerLen int) ([]byte, error) {
	baseRendered, err := dag.RenderDocument(oursDoc)
	if err != nil {
		return nil, err
	}

	// Separar el frontmatter válido de ours para no corromper el encabezado YAML.
	var fmPrefix []byte
	if bytes.HasPrefix(baseRendered, []byte("---\n")) {
		if idx := bytes.Index(baseRendered[4:], []byte("\n---\n")); idx >= 0 {
			end := 4 + idx + 5
			fmPrefix = baseRendered[:end]
		}
	}

	var headerConflicts []dag.MergeConflict
	var preambleConflicts []dag.MergeConflict
	clauseConflicts := make(map[string][]dag.MergeConflict)
	var trailingConflicts []dag.MergeConflict

	for _, c := range conflicts {
		switch c.Kind {
		case dag.ConflictMetadata, dag.ConflictTerm:
			headerConflicts = append(headerConflicts, c)
		case dag.ConflictPreamble:
			preambleConflicts = append(preambleConflicts, c)
		case dag.ConflictClauseContent:
			if _, inOurs := oursDoc.ByID[c.Target]; inOurs {
				clauseConflicts[c.Target] = append(clauseConflicts[c.Target], c)
			} else {
				trailingConflicts = append(trailingConflicts, c)
			}
		default:
			trailingConflicts = append(trailingConflicts, c)
		}
	}

	var buf bytes.Buffer
	buf.Write(fmPrefix)

	for _, c := range headerConflicts {
		buf.WriteByte('\n')
		buf.WriteString(formatConflictBlock(markerLen, c))
	}

	if len(preambleConflicts) > 0 {
		for _, c := range preambleConflicts {
			buf.WriteByte('\n')
			buf.WriteString(formatConflictBlock(markerLen, c))
		}
	} else if oursDoc.Preamble != "" {
		preamble := strings.Trim(string(clause.Normalize([]byte(oursDoc.Preamble))), "\n")
		if preamble != "" {
			buf.WriteByte('\n')
			buf.WriteString(preamble)
			buf.WriteByte('\n')
		}
	}

	for _, cl := range oursDoc.Clauses {
		buf.WriteByte('\n')
		buf.WriteString(strings.Repeat("#", cl.Level))
		buf.WriteByte(' ')
		buf.WriteString(strings.TrimSpace(string(clause.Normalize([]byte(cl.RawHeading)))))
		buf.WriteString(" {#")
		buf.WriteString(cl.ID)
		buf.WriteString("}\n")

		if ccList := clauseConflicts[cl.ID]; len(ccList) > 0 {
			for _, c := range ccList {
				buf.WriteByte('\n')
				buf.WriteString(formatConflictBlock(markerLen, c))
			}
		} else if cl.NormalizedBody != "" {
			body := strings.Trim(string(clause.Normalize([]byte(cl.NormalizedBody))), "\n")
			if body != "" {
				buf.WriteByte('\n')
				buf.WriteString(body)
				buf.WriteByte('\n')
			}
		}
	}

	for _, c := range trailingConflicts {
		buf.WriteByte('\n')
		buf.WriteString(formatConflictBlock(markerLen, c))
	}

	return buf.Bytes(), nil
}
