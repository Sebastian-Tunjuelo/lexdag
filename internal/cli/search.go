package cli

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/spf13/cobra"
)

func newSearchCmd(rootOpts *rootOptions) *cobra.Command {
	var branch string
	var mode string
	var limit int

	cmd := &cobra.Command{
		Use:   "search <consulta> [--branch <rama>] [--mode hybrid|fts|vector] [--limit <n>]",
		Short: "Busca cláusulas en el repositorio remoto mediante el motor RAG híbrido",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.TrimSpace(args[0])
			if query == "" || utf8.RuneCountInString(query) > 500 {
				return newExitError(2, "INVALID_ARGUMENTS", "La consulta debe tener entre 1 y 500 caracteres", nil)
			}
			normMode := strings.ToLower(strings.TrimSpace(mode))
			switch normMode {
			case "hybrid", "fts", "vector":
			default:
				return newExitError(2, "INVALID_ARGUMENTS", fmt.Sprintf("Modo inválido %q; use hybrid, fts o vector", mode), nil)
			}
			if limit < 1 || limit > 20 {
				return newExitError(2, "INVALID_ARGUMENTS", "El flag --limit debe estar entre 1 y 20", nil)
			}

			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			resp, err := rc.client.Search(cmd.Context(), rc.orgID, repoID, apiclient.SearchRequest{
				Query:  query,
				Branch: strings.TrimSpace(branch),
				Mode:   normMode,
				Limit:  limit,
			})
			if err != nil {
				return mapClientError(err)
			}

			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{
					"ok":          true,
					"repo_id":     resp.RepoID,
					"branch":      resp.Branch,
					"commit_hash": resp.CommitHash,
					"mode":        resp.Mode,
					"model":       resp.Model,
					"indexed_new": resp.IndexedNew,
					"total":       resp.Total,
					"results":     resp.Results,
				})
			}

			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "Búsqueda en rama %s (commit %s, modo %s, %d resultado(s)):\n",
				resp.Branch, shortHash(resp.CommitHash), resp.Mode, resp.Total)
			if len(resp.Results) == 0 {
				_, _ = fmt.Fprintln(w, "Sin resultados para la consulta.")
				return nil
			}
			for i, h := range resp.Results {
				var ranks []string
				if h.FTSRank != nil {
					ranks = append(ranks, fmt.Sprintf("FTS #%d", *h.FTSRank))
				}
				if h.VectorRank != nil {
					ranks = append(ranks, fmt.Sprintf("Vec #%d", *h.VectorRank))
				}
				rankInfo := ""
				if len(ranks) > 0 {
					rankInfo = " [" + strings.Join(ranks, ", ") + "]"
				}
				_, _ = fmt.Fprintf(w, "  %d. %s#%s — %s (score=%.4f)%s\n",
					i+1, h.DocKey, h.ClauseID, h.Heading, h.Score, rankInfo)
				if snippet := strings.TrimSpace(h.Snippet); snippet != "" {
					_, _ = fmt.Fprintf(w, "     %s\n", snippet)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&branch, "branch", "main", "Rama sobre la cual ejecutar la búsqueda")
	cmd.Flags().StringVar(&mode, "mode", "hybrid", "Modo de búsqueda: hybrid, fts o vector")
	cmd.Flags().IntVar(&limit, "limit", 10, "Cantidad máxima de resultados (1..20)")
	return cmd
}
