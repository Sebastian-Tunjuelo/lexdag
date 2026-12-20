package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/spf13/cobra"
)

type fmtResultJSON struct {
	OK        bool             `json:"ok"`
	Changed   bool             `json:"changed"`
	Updated   []string         `json:"updated,omitempty"`
	Outdated  []string         `json:"outdated,omitempty"`
	Formatted string           `json:"formatted,omitempty"`
	Error     *jsonErrorDetail `json:"error,omitempty"`
}

func newFmtCmd(rootOpts *rootOptions) *cobra.Command {
	var write bool
	var check bool

	cmd := &cobra.Command{
		Use:   "fmt [--write|-w | --check] <ruta...|->",
		Short: "Asigna identificadores {#clause-id} determinísticos e idempotentes",
		Long: "Normaliza documentos Markdown canónicos y añade identificadores {#clause-id}\n" +
			"a encabezados ATX sin modificar identificadores existentes.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runFmt(cmd, rootOpts, args, write, check)
		},
	}

	cmd.Flags().BoolVarP(&write, "write", "w", false, "Reescribir archivos in-place de forma atómica")
	cmd.Flags().BoolVar(&check, "check", false, "Verificar formato sin modificar archivos (código 1 si hay diferencias)")
	cmd.MarkFlagsMutuallyExclusive("write", "check")

	return cmd
}

func runFmt(cmd *cobra.Command, rootOpts *rootOptions, args []string, write, check bool) error {
	for _, a := range args {
		if a == "-" && write {
			return newExitError(2, "INVALID_ARGUMENTS", "No se puede usar --write con entrada estándar ('-')", nil)
		}
		if a == "-" && len(args) > 1 {
			return newExitError(2, "INVALID_ARGUMENTS", "La entrada estándar ('-') debe pasarse como único argumento", nil)
		}
	}

	if !write && !check && len(args) > 1 {
		return newExitError(2, "INVALID_ARGUMENTS", "Se especificaron múltiples archivos sin --write ni --check", nil)
	}

	// Modo archivo único o stdin hacia stdout.
	if !write && !check {
		raw, displayPath, err := readFmtInput(cmd, args[0])
		if err != nil {
			return err
		}
		formatted, err := clause.FormatIDs(raw)
		if err != nil {
			code, msg := extractDomainError(err)
			return newExitError(1, code, fmt.Sprintf("%s: %s", displayPath, msg), err)
		}
		if rootOpts.jsonOutput {
			if err := writeJSON(cmd.OutOrStdout(), fmtResultJSON{
				OK:        true,
				Changed:   !bytes.Equal(raw, formatted),
				Formatted: string(formatted),
			}); err != nil {
				return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo escribir la salida JSON: %v", err), err)
			}
			return nil
		}
		if _, err := cmd.OutOrStdout().Write(formatted); err != nil {
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo escribir la salida formateada: %v", err), err)
		}
		return nil
	}

	type pendingFmtWrite struct {
		target      string
		displayPath string
		formatted   []byte
	}
	var pending []pendingFmtWrite
	var updated []string
	var outdated []string

	// Primera pasada: validar y formatear todos los archivos antes de escribir ninguno.
	for _, target := range args {
		raw, displayPath, err := readFmtInput(cmd, target)
		if err != nil {
			return err
		}
		formatted, err := clause.FormatIDs(raw)
		if err != nil {
			code, msg := extractDomainError(err)
			return newExitError(1, code, fmt.Sprintf("%s: %s", displayPath, msg), err)
		}
		if bytes.Equal(raw, formatted) {
			continue
		}
		if check {
			outdated = append(outdated, displayPath)
			continue
		}
		pending = append(pending, pendingFmtWrite{
			target:      target,
			displayPath: displayPath,
			formatted:   formatted,
		})
	}

	if !check {
		for _, item := range pending {
			perm := fileModeOrDefault(item.target, 0o644)
			if err := writeFileAtomic(item.target, item.formatted, perm); err != nil {
				return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo reescribir %q: %v", item.displayPath, err), err)
			}
			updated = append(updated, item.displayPath)
		}
	}

	if check {
		if len(outdated) > 0 {
			msg := fmt.Sprintf("%d archivo(s) requieren formateo", len(outdated))
			if rootOpts.jsonOutput {
				_ = writeJSON(cmd.OutOrStdout(), fmtResultJSON{
					OK:       false,
					Changed:  true,
					Outdated: outdated,
					Error: &jsonErrorDetail{
						Code:    "FORMAT_CHECK_FAILED",
						Message: msg,
					},
				})
				return newPrintedExitError(1, "FORMAT_CHECK_FAILED", msg, nil)
			}
			for _, p := range outdated {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[~] Requiere formateo: %s\n", p)
			}
			return newPrintedExitError(1, "FORMAT_CHECK_FAILED", msg, nil)
		}
		if rootOpts.jsonOutput {
			if err := writeJSON(cmd.OutOrStdout(), fmtResultJSON{
				OK:       true,
				Changed:  false,
				Outdated: []string{},
			}); err != nil {
				return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo escribir la salida JSON: %v", err), err)
			}
			return nil
		}
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Formato correcto: todos los archivos ya están formateados.")
		return nil
	}

	// Modo --write.
	if rootOpts.jsonOutput {
		out := updated
		if out == nil {
			out = []string{}
		}
		if err := writeJSON(cmd.OutOrStdout(), fmtResultJSON{
			OK:      true,
			Changed: len(updated) > 0,
			Updated: out,
		}); err != nil {
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo escribir la salida JSON: %v", err), err)
		}
		return nil
	}
	if len(updated) == 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Sin cambios: todos los archivos ya están formateados.")
		return nil
	}
	for _, p := range updated {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[~] Formateado: %s\n", p)
	}
	return nil
}

func readFmtInput(cmd *cobra.Command, target string) ([]byte, string, error) {
	if target == "-" {
		data, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return nil, "stdin", newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer stdin: %v", err), err)
		}
		return data, "stdin", nil
	}
	info, err := os.Stat(target)
	if err != nil {
		return nil, filepath.ToSlash(target), newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo acceder a %q: %v", target, err), err)
	}
	if info.IsDir() {
		return nil, filepath.ToSlash(target), newExitError(2, "IO_ERROR", fmt.Sprintf("%q es un directorio; indique archivos Markdown", target), nil)
	}
	raw, err := os.ReadFile(target) // #nosec G304 -- ruta proporcionada explícitamente por el usuario
	if err != nil {
		return nil, filepath.ToSlash(target), newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer %q: %v", target, err), err)
	}
	return raw, filepath.ToSlash(target), nil
}
