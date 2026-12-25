package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

func newBlameCmd(rootOpts *rootOptions) *cobra.Command {
	var branch string
	var limit int

	cmd := &cobra.Command{
		Use:   "blame <doc_key> [<clause_id>] [--branch <rama>] [--limit <n>]",
		Short: "Muestra atribución por cláusula o historial estructural ignorando renumeraciones",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			docKey := strings.TrimSpace(args[0])
			clauseID := ""
			if len(args) == 2 {
				clauseID = strings.TrimPrefix(strings.TrimSpace(args[1]), "#")
			}

			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			report, err := rc.client.GetDocumentBlame(cmd.Context(), rc.orgID, repoID, branch, docKey, clauseID, limit)
			if err != nil {
				return mapClientError(err)
			}

			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "blame": report})
			}
			w := cmd.OutOrStdout()
			if report.Mode == "clause" {
				_, _ = fmt.Fprintf(w, "Historial de %s#%s en rama %s (%d evento(s)):\n",
					report.DocKey, report.ClauseID, report.Branch, len(report.Entries))
			} else {
				_, _ = fmt.Fprintf(w, "Atribución de %s en rama %s (HEAD %s):\n",
					report.DocKey, report.Branch, shortHash(report.HeadCommitHash))
			}
			for _, e := range report.Entries {
				label := "#" + e.ClauseID
				if e.RawHeading != "" {
					label = fmt.Sprintf("#%s (%s)", e.ClauseID, e.RawHeading)
				}
				_, _ = fmt.Fprintf(w, "  [%s] %s  %s  autor=%s  firmante=%s  %s\n",
					eventTag(e.Event), shortHash(e.CommitHash), label, e.AuthorID, e.SignerType, e.Message)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&branch, "branch", "main", "Rama sobre la cual calcular la atribución")
	cmd.Flags().IntVar(&limit, "limit", 50, "Máximo de entradas en modo historial (1..100)")
	return cmd
}

func eventTag(event string) string {
	switch event {
	case "added":
		return "+"
	case "removed":
		return "-"
	case "modified":
		return "~"
	case "moved":
		return "↔"
	case "level_changed":
		return "↕"
	default:
		return event
	}
}
