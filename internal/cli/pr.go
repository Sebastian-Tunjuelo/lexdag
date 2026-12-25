package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/spf13/cobra"
)

const hitlWebOnlyNotice = "Nota HITL: la aprobación y fusión humana de propuestas de cambio se realizan únicamente desde la interfaz web."

func newPRCmd(rootOpts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pr",
		Short: "Gestiona propuestas de cambio (PRs), citas, sincronización y verificaciones",
		Long: "Permite crear, consultar, actualizar, sincronizar y verificar propuestas de cambio (rama → main).\n" +
			hitlWebOnlyNotice,
		RunE: unknownSubcommandRunE,
	}
	cmd.AddCommand(
		newPRCreateCmd(rootOpts),
		newPRListCmd(rootOpts),
		newPRViewCmd(rootOpts),
		newPRUpdateCmd(rootOpts),
		newPRDiffCmd(rootOpts),
		newPRSyncCmd(rootOpts),
		newPRCitationCmd(rootOpts),
		newPRChecksCmd(rootOpts),
		newPRGatesCmd(rootOpts),
	)
	return cmd
}

func newPRCreateCmd(rootOpts *rootOptions) *cobra.Command {
	var branch string
	var title string
	var description string

	cmd := &cobra.Command{
		Use:   "create --branch <rama-origen> --title <t> [--description <d>]",
		Short: "Abre una propuesta de cambio (PR) hacia main",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			pr, err := rc.client.CreatePR(cmd.Context(), rc.orgID, repoID, apiclient.CreatePRRequest{
				SourceBranch: branch,
				Title:        title,
				Description:  description,
			})
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "pr": pr})
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "[OK] PR #%d creado: %s\n", pr.PRNumber, pr.ID)
			_, _ = fmt.Fprintf(w, "Ramas: %s → %s\n", pr.SourceBranch, pr.TargetBranch)
			_, _ = fmt.Fprintln(w, hitlWebOnlyNotice)
			return nil
		},
	}
	cmd.Flags().StringVar(&branch, "branch", "", "Rama origen con los cambios")
	cmd.Flags().StringVar(&title, "title", "", "Título de la propuesta de cambio")
	cmd.Flags().StringVar(&description, "description", "", "Descripción opcional")
	_ = cmd.MarkFlagRequired("branch")
	_ = cmd.MarkFlagRequired("title")
	return cmd
}

func newPRListCmd(rootOpts *rootOptions) *cobra.Command {
	var status string
	var limit int

	cmd := &cobra.Command{
		Use:   "list [--status open|merged|closed|all] [--limit <n>]",
		Short: "Lista las propuestas de cambio del repositorio",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			items, err := rc.client.ListPRs(cmd.Context(), rc.orgID, repoID, status, limit)
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "items": items})
			}
			w := cmd.OutOrStdout()
			if len(items) == 0 {
				_, _ = fmt.Fprintln(w, "No hay propuestas de cambio.")
				return nil
			}
			for _, p := range items {
				_, _ = fmt.Fprintf(w, "#%d  [%s]  %s  (%s → %s)  %s\n",
					p.PRNumber, p.Status, p.Title, p.SourceBranch, p.TargetBranch, p.ID)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&status, "status", "all", "Filtrar por estado: open, merged, closed o all")
	cmd.Flags().IntVar(&limit, "limit", 50, "Máximo de resultados (1..100)")
	return cmd
}

func newPRViewCmd(rootOpts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "view <pr-id>",
		Short: "Muestra el detalle de un PR y el estado de las 4 Compuertas de Fusión",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			detail, err := rc.client.GetPR(cmd.Context(), rc.orgID, repoID, args[0])
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "pr": detail})
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "PR #%d: %s (%s)\n", detail.PRNumber, detail.Title, detail.ID)
			_, _ = fmt.Fprintf(w, "Estado: %s | %s → %s\n", detail.Status, detail.SourceBranch, detail.TargetBranch)
			_, _ = fmt.Fprintf(w, "Head:   %s\n", shortHash(detail.HeadCommitHash))
			if detail.Gates != nil {
				renderGates(w, detail.Gates)
			}
			_, _ = fmt.Fprintln(w, hitlWebOnlyNotice)
			return nil
		},
	}
}

func newPRUpdateCmd(rootOpts *rootOptions) *cobra.Command {
	var title string
	var description string
	var closePR bool

	cmd := &cobra.Command{
		Use:   "update <pr-id> [--title <t>] [--description <d>] [--close]",
		Short: "Actualiza título/descripción o cierra un PR abierto",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := apiclient.UpdatePRRequest{}
			if cmd.Flags().Changed("title") {
				req.Title = &title
			}
			if cmd.Flags().Changed("description") {
				req.Description = &description
			}
			if closePR {
				s := "closed"
				req.Status = &s
			}
			if req.Title == nil && req.Description == nil && req.Status == nil {
				return newExitError(2, "INVALID_ARGUMENTS", "Indique al menos --title, --description o --close", nil)
			}
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			updated, err := rc.client.UpdatePR(cmd.Context(), rc.orgID, repoID, args[0], req)
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "pr": updated})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[OK] PR #%d actualizado (estado: %s).\n", updated.PRNumber, updated.Status)
			return nil
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "Nuevo título del PR")
	cmd.Flags().StringVar(&description, "description", "", "Nueva descripción del PR")
	cmd.Flags().BoolVar(&closePR, "close", false, "Cerrar el PR abierto")
	return cmd
}

func newPRDiffCmd(rootOpts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "diff <pr-id>",
		Short: "Muestra cambios estructurales, conflictos potenciales y target_keys que exigen cita",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			diff, err := rc.client.GetPRDiff(cmd.Context(), rc.orgID, repoID, args[0])
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "diff": diff})
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "Diff del PR %s (LCA %s):\n", diff.PRID, shortHash(diff.LCACommitHash))
			for _, d := range diff.AddedDocs {
				_, _ = fmt.Fprintf(w, "  [+] documento %s\n", d)
			}
			for _, d := range diff.RemovedDocs {
				_, _ = fmt.Fprintf(w, "  [-] documento %s\n", d)
			}
			for _, md := range diff.ModifiedDocs {
				_, _ = fmt.Fprintf(w, "  [~] documento %s\n", md.DocKey)
				for _, c := range md.Clauses {
					flags := make([]string, 0, 5)
					if c.Added {
						flags = append(flags, "+")
					}
					if c.Removed {
						flags = append(flags, "-")
					}
					if c.Modified {
						flags = append(flags, "~")
					}
					if c.Moved {
						flags = append(flags, "↔")
					}
					if c.LevelChanged {
						flags = append(flags, "↕")
					}
					_, _ = fmt.Fprintf(w, "      [%s] #%s\n", strings.Join(flags, ","), c.ID)
				}
			}
			if diff.RulesChanged {
				_, _ = fmt.Fprintln(w, "  [~] .lexdag/rules.yaml")
			}
			if diff.HasConflicts {
				_, _ = fmt.Fprintf(w, "Conflictos detectados (%d):\n", len(diff.Conflicts))
				for _, c := range diff.Conflicts {
					_, _ = fmt.Fprintf(w, "  [CONFLICTO] doc=%s tipo=%s objetivo=%s\n", c.DocKey, c.Kind, c.Target)
				}
			}
			_, _ = fmt.Fprintf(w, "Cambios sustantivos que requieren cita (G1): %d\n", len(diff.SubstantiveChanges))
			for _, sc := range diff.SubstantiveChanges {
				_, _ = fmt.Fprintf(w, "  - %s (%s)\n", sc.TargetKey, sc.ChangeType)
			}
			return nil
		},
	}
}

func newPRSyncCmd(rootOpts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "sync <pr-id>",
		Short: "Sincroniza la rama origen del PR con main (detecta conflictos 3-way)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			res, err := rc.client.SyncPR(cmd.Context(), rc.orgID, repoID, args[0])
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "sync": res})
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "[OK] Sincronización completada (estado: %s).\n", res.Status)
			_, _ = fmt.Fprintf(w, "commit_hash:  %s\n", res.CommitHash)
			_, _ = fmt.Fprintf(w, "is_pure_sync: %v\n", res.IsPureSync)
			return nil
		},
	}
}

func newPRCitationCmd(rootOpts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "citation",
		Short: "Gestiona citas verificables para la Compuerta 1",
		RunE:  unknownSubcommandRunE,
	}
	cmd.AddCommand(
		newPRCitationAddCmd(rootOpts),
		newPRCitationListCmd(rootOpts),
		newPRCitationRemoveCmd(rootOpts),
	)
	return cmd
}

func newPRCitationAddCmd(rootOpts *rootOptions) *cobra.Command {
	var targetKey string
	var evidenceID string
	var note string

	cmd := &cobra.Command{
		Use:   "add <pr-id> --target <target_key> --evidence <evidence-id> [--note <texto>]",
		Short: "Vincula una evidencia a un cambio sustantivo del PR",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			cit, err := rc.client.AddPRCitation(cmd.Context(), rc.orgID, repoID, args[0], apiclient.AddCitationRequest{
				TargetKey:  strings.TrimSpace(targetKey),
				EvidenceID: strings.TrimSpace(evidenceID),
				Note:       note,
			})
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "citation": cit})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[OK] Cita creada (%s): %s → %s\n", cit.ID, cit.TargetKey, cit.EvidenceID)
			return nil
		},
	}
	cmd.Flags().StringVar(&targetKey, "target", "", "Clave canónica del cambio sustantivo")
	cmd.Flags().StringVar(&evidenceID, "evidence", "", "UUID de la evidencia en el repositorio")
	cmd.Flags().StringVar(&note, "note", "", "Nota opcional de respaldo")
	_ = cmd.MarkFlagRequired("target")
	_ = cmd.MarkFlagRequired("evidence")
	return cmd
}

func newPRCitationListCmd(rootOpts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "list <pr-id>",
		Short: "Lista las citas verificables de un PR",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			items, err := rc.client.ListPRCitations(cmd.Context(), rc.orgID, repoID, args[0])
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "items": items})
			}
			w := cmd.OutOrStdout()
			if len(items) == 0 {
				_, _ = fmt.Fprintln(w, "No hay citas registradas en este PR.")
				return nil
			}
			for _, c := range items {
				_, _ = fmt.Fprintf(w, "%s  %s → %s (%s)\n", c.ID, c.TargetKey, c.EvidenceID, c.EvidenceKind)
			}
			return nil
		},
	}
}

func newPRCitationRemoveCmd(rootOpts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <pr-id> <citation-id>",
		Short: "Elimina una cita de un PR abierto",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			if err := rc.client.DeletePRCitation(cmd.Context(), rc.orgID, repoID, args[0], args[1]); err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "deleted": args[1]})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[OK] Cita %s eliminada.\n", args[1])
			return nil
		},
	}
}

func newPRChecksCmd(rootOpts *rootOptions) *cobra.Command {
	var retry bool

	cmd := &cobra.Command{
		Use:   "checks <pr-id> [--retry]",
		Short: "Consulta checks del PR (solo lectura) o re-ejecuta con --retry",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			if retry {
				res, err := rc.client.RetryPRChecks(cmd.Context(), rc.orgID, repoID, args[0])
				if err != nil {
					return mapClientError(err)
				}
				if rootOpts.jsonOutput {
					return writeJSONOrErr(cmd, map[string]any{"ok": true, "checks": res})
				}
				renderChecks(cmd.OutOrStdout(), res.PRChecksSnapshot)
				return nil
			}
			snap, err := rc.client.GetPRChecks(cmd.Context(), rc.orgID, repoID, args[0])
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "checks": snap})
			}
			renderChecks(cmd.OutOrStdout(), snap)
			return nil
		},
	}
	cmd.Flags().BoolVar(&retry, "retry", false, "Re-ejecutar explícitamente las verificaciones determinísticas")
	return cmd
}

func newPRGatesCmd(rootOpts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "gates <pr-id>",
		Short: "Evalúa las 4 Compuertas de Fusión (solo lectura, fail-closed)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			gates, err := rc.client.GetPRGates(cmd.Context(), rc.orgID, repoID, args[0])
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "gates": gates})
			}
			w := cmd.OutOrStdout()
			renderGates(w, &gates)
			_, _ = fmt.Fprintln(w, hitlWebOnlyNotice)
			return nil
		},
	}
}

func gateTag(passed bool) string {
	if passed {
		return "[OK]"
	}
	return "[BLOQUEADO]"
}

func renderGates(w io.Writer, g *apiclient.MergeGatesReport) {
	_, _ = fmt.Fprintf(w, "Compuertas de Fusión (listo para fusión: %v):\n", g.ReadyToMerge)
	_, _ = fmt.Fprintf(w, "  %s G1 Citas (faltantes: %d)\n", gateTag(g.Gate1.Passed), len(g.Gate1.MissingTargetKeys))
	_, _ = fmt.Fprintf(w, "  %s G2 Aprobación humana (válidas: %d, cambios solicitados: %d)\n",
		gateTag(g.Gate2.Passed), len(g.Gate2.ValidApprovers), len(g.Gate2.ChangesRequestedBy))
	_, _ = fmt.Fprintf(w, "  %s G3 Conflictos 3-way merge (%d)\n", gateTag(g.Gate3.Passed), g.Gate3.ConflictCount)
	_, _ = fmt.Fprintf(w, "  %s G4 Verificaciones (sin resolver: %d, fallidas: %d, críticos: %d)\n",
		gateTag(g.Gate4.Passed), len(g.Gate4.UnresolvedChecks), len(g.Gate4.FailedChecks), g.Gate4.TotalCriticalHits)
	for _, fg := range g.FailedGates {
		_, _ = fmt.Fprintf(w, "    - %s (%s): %s\n", fg.Gate, fg.Code, fg.Detail)
	}
}

func renderChecks(w io.Writer, snap apiclient.PRChecksSnapshot) {
	_, _ = fmt.Fprintf(w, "Verificaciones (G4: %s, resueltas: %v):\n", snap.Gate4Status, snap.AllResolved)
	for _, ch := range snap.Checks {
		tag := "[PENDIENTE]"
		switch ch.Status {
		case "passed":
			tag = "[OK]"
		case "failed", "error":
			tag = "[BLOQUEADO]"
		}
		_, _ = fmt.Fprintf(w, "  %s %s (críticos=%d, advertencias=%d) %s\n",
			tag, ch.CheckType, ch.CriticalCount, ch.WarningCount, ch.Summary)
	}
}
