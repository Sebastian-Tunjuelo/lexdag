package cli

import (
	"fmt"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/spf13/cobra"
)

func newRepoCmd(rootOpts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "repo",
		Short: "Gestiona repositorios contractuales en lexdagd",
		RunE:  unknownSubcommandRunE,
	}
	cmd.AddCommand(
		newRepoCreateCmd(rootOpts),
		newRepoListCmd(rootOpts),
		newRepoViewCmd(rootOpts),
		newRepoUpdateCmd(rootOpts),
	)
	return cmd
}

func newRepoCreateCmd(rootOpts *rootOptions) *cobra.Command {
	var slug string
	var name string
	var description string

	cmd := &cobra.Command{
		Use:   "create --slug <slug> --name <nombre> [--description <texto>]",
		Short: "Crea un repositorio contractual con commit génesis C0 y rama main protegida",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rc, err := resolveRemoteContext(rootOpts, true)
			if err != nil {
				return err
			}
			repo, err := rc.client.CreateRepo(cmd.Context(), rc.orgID, apiclient.CreateRepoRequest{
				Slug:        slug,
				Name:        name,
				Description: description,
			})
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "repo": repo})
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "[OK] Repositorio creado: %s (%s)\n", repo.Slug, repo.ID)
			_, _ = fmt.Fprintf(w, "Rama principal:   %s\n", repo.DefaultBranch)
			_, _ = fmt.Fprintf(w, "head_commit_hash: %s\n", repo.HeadCommitHash)
			return nil
		},
	}
	cmd.Flags().StringVar(&slug, "slug", "", "Identificador único del repositorio (slug)")
	cmd.Flags().StringVar(&name, "name", "", "Nombre legible del repositorio")
	cmd.Flags().StringVar(&description, "description", "", "Descripción opcional del repositorio")
	_ = cmd.MarkFlagRequired("slug")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

func newRepoListCmd(rootOpts *rootOptions) *cobra.Command {
	var includeArchived bool

	cmd := &cobra.Command{
		Use:   "list [--include-archived]",
		Short: "Lista los repositorios contractuales de la organización",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rc, err := resolveRemoteContext(rootOpts, true)
			if err != nil {
				return err
			}
			items, err := rc.client.ListRepos(cmd.Context(), rc.orgID, includeArchived)
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "items": items})
			}
			w := cmd.OutOrStdout()
			if len(items) == 0 {
				_, _ = fmt.Fprintln(w, "No hay repositorios registrados.")
				return nil
			}
			for _, r := range items {
				status := "[ACTIVO]"
				if r.ArchivedAt != nil {
					status = "[ARCHIVADO]"
				}
				_, _ = fmt.Fprintf(w, "%s %s (%s) — %s\n", status, r.Slug, r.ID, r.Name)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&includeArchived, "include-archived", false, "Incluir repositorios archivados")
	return cmd
}

func newRepoViewCmd(rootOpts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "view [<repo-uuid-o-slug>]",
		Short: "Muestra los metadatos y HEAD de un repositorio",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			explicit := ""
			if len(args) == 1 {
				explicit = args[0]
			}
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, explicit)
			if err != nil {
				return err
			}
			repo, err := rc.client.GetRepo(cmd.Context(), rc.orgID, repoID)
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "repo": repo})
			}
			w := cmd.OutOrStdout()
			state := "activo"
			if repo.ArchivedAt != nil {
				state = "archivado"
			}
			_, _ = fmt.Fprintf(w, "Repositorio:      %s (%s)\n", repo.Slug, repo.ID)
			_, _ = fmt.Fprintf(w, "Nombre:           %s\n", repo.Name)
			if repo.Description != "" {
				_, _ = fmt.Fprintf(w, "Descripción:      %s\n", repo.Description)
			}
			_, _ = fmt.Fprintf(w, "Estado:           %s\n", state)
			_, _ = fmt.Fprintf(w, "Rama principal:   %s\n", repo.DefaultBranch)
			_, _ = fmt.Fprintf(w, "head_commit_hash: %s\n", repo.HeadCommitHash)
			return nil
		},
	}
}

func newRepoUpdateCmd(rootOpts *rootOptions) *cobra.Command {
	var name string
	var description string
	var archive bool
	var unarchive bool

	cmd := &cobra.Command{
		Use:   "update [<repo-uuid-o-slug>] [--name <n>] [--description <d>] [--archive | --unarchive]",
		Short: "Actualiza metadatos o archiva/restaura un repositorio (archivar requiere admin)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			explicit := ""
			if len(args) == 1 {
				explicit = args[0]
			}
			req := apiclient.UpdateRepoRequest{}
			if cmd.Flags().Changed("name") {
				req.Name = &name
			}
			if cmd.Flags().Changed("description") {
				req.Description = &description
			}
			if archive {
				v := true
				req.Archived = &v
			}
			if unarchive {
				v := false
				req.Archived = &v
			}
			if req.Name == nil && req.Description == nil && req.Archived == nil {
				return newExitError(2, "INVALID_ARGUMENTS", "Debe indicar al menos un flag de actualización (--name, --description, --archive o --unarchive)", nil)
			}

			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, explicit)
			if err != nil {
				return err
			}
			updated, err := rc.client.UpdateRepo(cmd.Context(), rc.orgID, repoID, req)
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "repo": updated})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[OK] Repositorio %s actualizado (%s).\n", updated.Slug, updated.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Nuevo nombre del repositorio")
	cmd.Flags().StringVar(&description, "description", "", "Nueva descripción del repositorio")
	cmd.Flags().BoolVar(&archive, "archive", false, "Archivar el repositorio (requiere admin; bloqueado para pat_agent)")
	cmd.Flags().BoolVar(&unarchive, "unarchive", false, "Restaurar un repositorio archivado (requiere admin; bloqueado para pat_agent)")
	cmd.MarkFlagsMutuallyExclusive("archive", "unarchive")
	return cmd
}
