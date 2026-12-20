package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/spf13/cobra"
)

// ExitError transporta un código de salida determinístico del CLI junto con un código
// de error estable UPPER_SNAKE_CASE y un mensaje legible en español.
type ExitError struct {
	Code    int
	ErrCode string
	Message string
	Cause   error
	printed bool
}

// Error implementa la interfaz error.
func (e *ExitError) Error() string {
	if e.ErrCode != "" {
		return fmt.Sprintf("%s: %s", e.ErrCode, e.Message)
	}
	return e.Message
}

// Unwrap expone la causa subyacente para errors.Is / errors.As.
func (e *ExitError) Unwrap() error {
	return e.Cause
}

type rootOptions struct {
	jsonOutput bool
}

type jsonErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type jsonErrorEnvelope struct {
	OK    bool            `json:"ok"`
	Error jsonErrorDetail `json:"error"`
}

func newExitError(code int, errCode, msg string, cause error) *ExitError {
	return &ExitError{
		Code:    code,
		ErrCode: errCode,
		Message: msg,
		Cause:   cause,
	}
}

func newPrintedExitError(code int, errCode, msg string, cause error) *ExitError {
	return &ExitError{
		Code:    code,
		ErrCode: errCode,
		Message: msg,
		Cause:   cause,
		printed: true,
	}
}

func extractDomainError(err error) (code, msg string) {
	if err == nil {
		return "", ""
	}
	var pe *clause.ParseError
	if errors.As(err, &pe) {
		return pe.Code, pe.Message
	}
	var de *dag.DomainError
	if errors.As(err, &de) {
		return de.Code, de.Message
	}
	return "", err.Error()
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func writeJSONError(w io.Writer, code, msg string) {
	if code == "" {
		code = "INTERNAL_ERROR"
	}
	_ = writeJSON(w, jsonErrorEnvelope{
		OK: false,
		Error: jsonErrorDetail{
			Code:    code,
			Message: msg,
		},
	})
}

func newRootCmdWithOpts(version string) (*cobra.Command, *rootOptions) {
	opts := &rootOptions{}

	rootCmd := &cobra.Command{
		Use:   "lexdag",
		Short: "Control de versiones verificable para documentos legales y de compliance",
		Long: "lexdag es una herramienta CLI determinística en Go para formatear, comparar,\n" +
			"validar, verificar criptográficamente y fusionar documentos contractuales en Markdown canónico.\n\n" +
			"Aviso legal: herramienta técnica de gestión documental; no constituye asesoría legal.",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	rootCmd.SetVersionTemplate("lexdag versión {{.Version}}\n")
	rootCmd.PersistentFlags().BoolVar(&opts.jsonOutput, "json", false, "Emitir salida estructurada en formato JSON determinístico")

	rootCmd.AddCommand(
		newFmtCmd(opts),
		newDiffCmd(opts),
		newCheckCmd(opts),
		newKeygenCmd(opts),
		newVerifyCmd(opts),
		newMergeDriverCmd(opts),
	)

	return rootCmd, opts
}

// NewRootCmd construye un árbol de comandos Cobra aislado sin estado global mutable.
// Registra exactamente los 6 subcomandos de negocio de v0.1 (sin approve/merge/push/pull/clone).
func NewRootCmd(version string) *cobra.Command {
	rootCmd, _ := newRootCmdWithOpts(version)
	return rootCmd
}

// Execute ejecuta el CLI sobre flujos inyectados y devuelve el código de salida (0, 1 o 2).
func Execute(args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	rootCmd, opts := newRootCmdWithOpts(version)
	rootCmd.SetArgs(args)
	rootCmd.SetIn(stdin)
	rootCmd.SetOut(stdout)
	rootCmd.SetErr(stderr)

	err := rootCmd.Execute()
	if err == nil {
		return 0
	}

	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		if !exitErr.printed {
			errCode := exitErr.ErrCode
			if errCode == "" {
				errCode = "CLI_ERROR"
			}
			if opts.jsonOutput {
				writeJSONError(stdout, errCode, exitErr.Message)
			} else {
				_, _ = fmt.Fprintf(stderr, "Error [%s]: %s\n", errCode, exitErr.Message)
			}
		}
		return exitErr.Code
	}

	msg := translateCobraError(err.Error())
	if opts.jsonOutput || hasJSONFlag(args) {
		writeJSONError(stdout, "INVALID_ARGUMENTS", msg)
	} else {
		_, _ = fmt.Fprintf(stderr, "Error [INVALID_ARGUMENTS]: %s\n", msg)
	}
	return 2
}

func hasJSONFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "--json" || a == "--json=true" {
			return true
		}
		if a == "--json=false" {
			return false
		}
	}
	return false
}

var (
	reUnknownCommand  = regexp.MustCompile(`^unknown command "([^"]+)" for "([^"]+)"$`)
	reRequiredFlags   = regexp.MustCompile(`^required flag\(s\) (.+) not set$`)
	reMutuallyExcl    = regexp.MustCompile(`^if any flags in the group \[([^\]]+)\] are set none of the others can be; \[([^\]]+)\] were all set$`)
	reRequiresAtLeast = regexp.MustCompile(`^requires at least (\d+) arg\(s\), only received (\d+)$`)
	reAcceptsExact    = regexp.MustCompile(`^accepts (\d+) arg\(s\), received (\d+)$`)
	reAcceptsBetween  = regexp.MustCompile(`^accepts between (\d+) and (\d+) arg\(s\), received (\d+)$`)
	reAcceptsUnknown  = regexp.MustCompile(`^unknown command "([^"]+)"$`)
)

func translateCobraError(msg string) string {
	switch {
	case reUnknownCommand.MatchString(msg):
		m := reUnknownCommand.FindStringSubmatch(msg)
		return fmt.Sprintf("Subcomando desconocido %q para %q", m[1], m[2])
	case reAcceptsUnknown.MatchString(msg):
		m := reAcceptsUnknown.FindStringSubmatch(msg)
		return fmt.Sprintf("Subcomando desconocido %q", m[1])
	case strings.HasPrefix(msg, "unknown command "):
		return "Subcomando desconocido: " + strings.TrimPrefix(msg, "unknown command ")
	case strings.HasPrefix(msg, "unknown flag: "):
		return "Flag desconocido: " + strings.TrimPrefix(msg, "unknown flag: ")
	case strings.HasPrefix(msg, "unknown shorthand flag: "):
		return "Flag corto desconocido: " + strings.TrimPrefix(msg, "unknown shorthand flag: ")
	case reMutuallyExcl.MatchString(msg):
		m := reMutuallyExcl.FindStringSubmatch(msg)
		return fmt.Sprintf("Los flags [%s] son mutuamente exclusivos; se recibieron [%s]", m[1], m[2])
	case strings.Contains(msg, "cannot be used together"):
		return "Los flags indicados son mutuamente exclusivos"
	case reRequiredFlags.MatchString(msg):
		m := reRequiredFlags.FindStringSubmatch(msg)
		return fmt.Sprintf("Falta el flag obligatorio: %s", m[1])
	case reRequiresAtLeast.MatchString(msg):
		m := reRequiresAtLeast.FindStringSubmatch(msg)
		return fmt.Sprintf("Argumentos insuficientes: se requieren al menos %s, se recibieron %s", m[1], m[2])
	case reAcceptsBetween.MatchString(msg):
		m := reAcceptsBetween.FindStringSubmatch(msg)
		return fmt.Sprintf("Número inválido de argumentos: se esperan entre %s y %s, se recibieron %s", m[1], m[2], m[3])
	case reAcceptsExact.MatchString(msg):
		m := reAcceptsExact.FindStringSubmatch(msg)
		return fmt.Sprintf("Número inválido de argumentos: se esperan %s, se recibieron %s", m[1], m[2])
	default:
		return "Argumentos o flags inválidos: " + msg
	}
}
