package cli

import (
	"fmt"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/spf13/cobra"
)

func newBranchCmd(rootOpts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "branch",
		Short: "Gestiona ramas de trabajo del repositorio remoto",
		RunE:  unknownSubcommandRunE,
	}
	cmd.AddCommand(
		newBranchCreateCmd(rootOpts),
		newBranchListCmd(rootOpts),
		newBranchViewCmd(rootOpts),
		newBranchDeleteCmd(rootOpts),
	)
	return cmd
}

func newBranchCreateCmd(rootOpts *rootOptions) *cobra.Command {
	var fromBranch string
	var fromCommit string

	cmd := &cobra.Command{
		Use:   "create <nombre> [--from <rama> | --from-commit <hash>]",
		Short: "Crea una rama de trabajo no protegida",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			br, err := rc.client.CreateBranch(cmd.Context(), rc.orgID, repoID, apiclient.CreateBranchRequest{
				Name:           args[0],
				FromBranch:     fromBranch,
				FromCommitHash: fromCommit,
			})
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "branch": br})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[OK] Rama %q creada en %s.\n", br.Name, br.HeadCommitHash)
			return nil
		},
	}
	cmd.Flags().StringVar(&fromBranch, "from", "", "Rama origen (por defecto main)")
	cmd.Flags().StringVar(&fromCommit, "from-commit", "", "Hash SHA-256 de confirmación origen")
	cmd.MarkFlagsMutuallyExclusive("from", "from-commit")
	return cmd
}

func newBranchListCmd(rootOpts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Lista las ramas del repositorio",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			items, err := rc.client.ListBranches(cmd.Context(), rc.orgID, repoID)
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "items": items})
			}
			w := cmd.OutOrStdout()
			for _, b := range items {
				flag := ""
				if b.IsProtected {
					flag = " [PROTEGIDA]"
				}
				_, _ = fmt.Fprintf(w, "%s%s  %s\n", b.Name, flag, b.HeadCommitHash)
			}
			return nil
		},
	}
}

func newBranchViewCmd(rootOpts *rootOptions) *cobra.Command {
	var showTree bool

	cmd := &cobra.Command{
		Use:   "view <nombre> [--tree]",
		Short: "Muestra los metadatos y opcionalmente el tree manifest de una rama",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			if showTree {
				manifest, err := rc.client.GetBranchTree(cmd.Context(), rc.orgID, repoID, args[0])
				if err != nil {
					return mapClientError(err)
				}
				if rootOpts.jsonOutput {
					return writeJSONOrErr(cmd, map[string]any{"ok": true, "tree": manifest})
				}
				w := cmd.OutOrStdout()
				prot := "no"
				if manifest.IsProtected {
					prot = "sí"
				}
				_, _ = fmt.Fprintf(w, "Rama:             %s (protegida: %s)\n", manifest.Branch, prot)
				_, _ = fmt.Fprintf(w, "head_commit_hash: %s\n", manifest.HeadCommitHash)
				_, _ = fmt.Fprintf(w, "repo_tree_hash:   %s\n", manifest.RepoTreeHash)
				if manifest.HasRules {
					_, _ = fmt.Fprintf(w, "rules_hash:       %s\n", manifest.RulesHash)
				}
				_, _ = fmt.Fprintf(w, "Documentos (%d):\n", len(manifest.Documents))
				for _, d := range manifest.Documents {
					_, _ = fmt.Fprintf(w, "  - %s (%s) %s\n", d.DocKey, d.DocType, d.DocTreeHash)
				}
				return nil
			}
			br, err := rc.client.GetBranch(cmd.Context(), rc.orgID, repoID, args[0])
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "branch": br})
			}
			w := cmd.OutOrStdout()
			prot := "no"
			if br.IsProtected {
				prot = "sí"
			}
			_, _ = fmt.Fprintf(w, "Rama:             %s (protegida: %s)\n", br.Name, prot)
			_, _ = fmt.Fprintf(w, "head_commit_hash: %s\n", br.HeadCommitHash)
			return nil
		},
	}
	cmd.Flags().BoolVar(&showTree, "tree", false, "Mostrar el tree manifest completo de HEAD")
	return cmd
}

func newBranchDeleteCmd(rootOpts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <nombre>",
		Short: "Elimina una rama no protegida",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			if err := rc.client.DeleteBranch(cmd.Context(), rc.orgID, repoID, args[0]); err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "deleted": args[0]})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[OK] Rama %q eliminada.\n", args[0])
			return nil
		},
	}
}
