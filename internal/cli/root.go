package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// Deps agrupa las dependencias inyectables del CLI para pruebas herméticas sin tocar
// el keychain del sistema operativo ni el estado global del proceso.
type Deps struct {
	Secrets      SecretStore
	HTTPClient   *http.Client
	ConfigPath   string
	Clock        func() time.Time
	Getenv       func(string) string
	ReadSecret   func(stdin io.Reader, stderr io.Writer, prompt string) (string, error)
	MCPTransport mcp.Transport
}

func normalizeDeps(deps Deps) Deps {
	if deps.Secrets == nil {
		deps.Secrets = OSKeyringStore{}
	}
	if deps.Clock == nil {
		deps.Clock = time.Now
	}
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if deps.ReadSecret == nil {
		deps.ReadSecret = defaultReadSecret
	}
	return deps
}

func defaultReadSecret(stdin io.Reader, stderr io.Writer, prompt string) (string, error) {
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) { // #nosec G115 -- descriptor estándar de proceso
		_, _ = fmt.Fprint(stderr, prompt)
		raw, err := term.ReadPassword(int(f.Fd())) // #nosec G115 -- descriptor estándar de proceso
		_, _ = fmt.Fprintln(stderr)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(raw)), nil
	}
	return "", errors.New("la entrada estándar no es una terminal interactiva; use --token-stdin o LEXDAG_TOKEN")
}

// ExitError transporta un código de salida determinístico del CLI junto con un código
// de error estable UPPER_SNAKE_CASE y un mensaje legible en español.
type ExitError struct {
	Code        int
	ErrCode     string
	Message     string
	Cause       error
	Conflicts   []apiclient.TreeConflictDetail
	FailedGates []apiclient.GateFailureDetail
	printed     bool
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
	jsonOutput   bool
	profile      string
	configPath   string
	serverURL    string
	orgID        string
	repoRef      string
	insecureHTTP bool
	deps         Deps
}

type jsonErrorDetail struct {
	Code        string                         `json:"code"`
	Message     string                         `json:"message"`
	Conflicts   []apiclient.TreeConflictDetail `json:"conflicts,omitempty"`
	FailedGates []apiclient.GateFailureDetail  `json:"failed_gates,omitempty"`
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

func writeJSONError(w io.Writer, code, msg string, conflicts []apiclient.TreeConflictDetail, failedGates []apiclient.GateFailureDetail) {
	if code == "" {
		code = "INTERNAL_ERROR"
	}
	_ = writeJSON(w, jsonErrorEnvelope{
		OK: false,
		Error: jsonErrorDetail{
			Code:        code,
			Message:     msg,
			Conflicts:   conflicts,
			FailedGates: failedGates,
		},
	})
}

func newRootCmdWithOpts(version string, deps Deps) (*cobra.Command, *rootOptions) {
	opts := &rootOptions{
		deps: normalizeDeps(deps),
	}

	rootCmd := &cobra.Command{
		Use:   "lexdag",
		Short: "Control de versiones verificable para documentos legales y de compliance",
		Long: "lexdag es una herramienta CLI determinística en Go para formatear, comparar,\n" +
			"validar, verificar criptográficamente y fusionar documentos contractuales en Markdown canónico,\n" +
			"así como colaborar con lexdagd usando PATs, confirmaciones firmadas Ed25519, evidencias y PRs.\n\n" +
			"Por diseño human-in-the-loop (ADR-0003), aprobar y fusionar PRs es exclusivo de la interfaz web.\n" +
			"Aviso legal: herramienta técnica de gestión documental; no constituye asesoría legal.",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	rootCmd.SetVersionTemplate("lexdag versión {{.Version}}\n")
	pf := rootCmd.PersistentFlags()
	pf.BoolVar(&opts.jsonOutput, "json", false, "Emitir salida estructurada en formato JSON determinístico")
	pf.StringVar(&opts.profile, "profile", "", "Nombre del perfil remoto en config.json")
	pf.StringVar(&opts.configPath, "config", "", "Ruta explícita al archivo config.json de perfiles")
	pf.StringVar(&opts.serverURL, "server", "", "URL base del servidor lexdagd (https:// o loopback http://)")
	pf.StringVar(&opts.orgID, "org", "", "UUID de la organización activa")
	pf.StringVar(&opts.repoRef, "repo", "", "UUID o slug del repositorio remoto")
	pf.BoolVar(&opts.insecureHTTP, "insecure-http", false, "Permitir http:// fuera de loopback (no recomendado)")

	rootCmd.AddCommand(
		// Comandos locales v0.1
		newFmtCmd(opts),
		newDiffCmd(opts),
		newCheckCmd(opts),
		newKeygenCmd(opts),
		newVerifyCmd(opts),
		newMergeDriverCmd(opts),
		// Comandos remotos v0.2 (exclusivamente PAT, sin approve/merge/review/push/pull/clone)
		newAuthCmd(opts),
		newRepoCmd(opts),
		newBranchCmd(opts),
		newCommitCmd(opts),
		newBlameCmd(opts),
		newEvidenceCmd(opts),
		newPRCmd(opts),
		newSearchCmd(opts),
		newMCPCmd(opts),
	)

	return rootCmd, opts
}

// unknownSubcommandRunE impide que los comandos contenedores (auth, repo, branch, evidence, pr, etc.)
// acepten silenciosamente subcomandos desconocidos como approve/merge/review/push/pull/clone.
func unknownSubcommandRunE(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath())
	}
	return cmd.Help()
}

// NewRootCmd construye un árbol de comandos Cobra aislado con dependencias por defecto.
func NewRootCmd(version string) *cobra.Command {
	rootCmd, _ := newRootCmdWithOpts(version, Deps{})
	return rootCmd
}

// NewRootCmdWithDeps construye un árbol de comandos Cobra aislado con dependencias inyectadas.
func NewRootCmdWithDeps(version string, deps Deps) *cobra.Command {
	rootCmd, _ := newRootCmdWithOpts(version, deps)
	return rootCmd
}

// Execute ejecuta el CLI con dependencias por defecto y devuelve el código de salida (0, 1 o 2).
func Execute(args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	return ExecuteWithDeps(args, stdin, stdout, stderr, version, Deps{})
}

// ExecuteWithDeps ejecuta el CLI sobre flujos y dependencias inyectadas y devuelve el código de salida (0, 1 o 2).
func ExecuteWithDeps(args []string, stdin io.Reader, stdout, stderr io.Writer, version string, deps Deps) int {
	rootCmd, opts := newRootCmdWithOpts(version, deps)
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
				writeJSONError(stdout, errCode, exitErr.Message, exitErr.Conflicts, exitErr.FailedGates)
			} else {
				_, _ = fmt.Fprintf(stderr, "Error [%s]: %s\n", errCode, exitErr.Message)
				for _, c := range exitErr.Conflicts {
					_, _ = fmt.Fprintf(stderr, "  [CONFLICTO] doc=%s tipo=%s objetivo=%s\n    base:   %s\n    ours:   %s\n    theirs: %s\n",
						c.DocKey, c.Kind, c.Target, c.Base, c.Ours, c.Theirs)
				}
				for _, fg := range exitErr.FailedGates {
					_, _ = fmt.Fprintf(stderr, "  [BLOQUEADO] %s (%s): %s\n", fg.Gate, fg.Code, fg.Detail)
				}
			}
		}
		return exitErr.Code
	}

	msg := translateCobraError(err.Error())
	if opts.jsonOutput || hasJSONFlag(args) {
		writeJSONError(stdout, "INVALID_ARGUMENTS", msg, nil, nil)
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
