package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/spf13/cobra"
)

func newEvidenceCmd(rootOpts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "evidence",
		Short: "Gestiona evidencias trazables (clause_ref, attachment, external_url)",
		RunE:  unknownSubcommandRunE,
	}
	cmd.AddCommand(
		newEvidenceAddClauseRefCmd(rootOpts),
		newEvidenceUploadCmd(rootOpts),
		newEvidenceListCmd(rootOpts),
		newEvidenceViewCmd(rootOpts),
		newEvidenceDownloadCmd(rootOpts),
	)
	return cmd
}

func newEvidenceAddClauseRefCmd(rootOpts *rootOptions) *cobra.Command {
	var title string
	var description string
	var commitHash string
	var docKey string
	var clauseID string

	cmd := &cobra.Command{
		Use:   "add-clause-ref --title <t> --commit <hash> --doc <doc_key> --clause <clause_id> [--description <d>]",
		Short: "Registra una evidencia clause_ref apuntando a un commit inmutable",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			ev, err := rc.client.CreateClauseRefEvidence(cmd.Context(), rc.orgID, repoID, apiclient.CreateClauseRefRequest{
				Title:         title,
				Description:   description,
				RefCommitHash: strings.TrimSpace(commitHash),
				RefDocKey:     strings.TrimSpace(docKey),
				RefClauseID:   strings.TrimPrefix(strings.TrimSpace(clauseID), "#"),
			})
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "evidence": ev})
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "[OK] Evidencia clause_ref registrada: %s\n", ev.ID)
			_, _ = fmt.Fprintf(w, "content_sha256: %s\n", ev.ContentSHA256)
			return nil
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "Título descriptivo de la evidencia")
	cmd.Flags().StringVar(&description, "description", "", "Descripción opcional")
	cmd.Flags().StringVar(&commitHash, "commit", "", "Hash SHA-256 del commit referenciado")
	cmd.Flags().StringVar(&docKey, "doc", "", "doc_key del documento referenciado")
	cmd.Flags().StringVar(&clauseID, "clause", "", "ID de cláusula o 'preambulo'")
	_ = cmd.MarkFlagRequired("title")
	_ = cmd.MarkFlagRequired("commit")
	_ = cmd.MarkFlagRequired("doc")
	_ = cmd.MarkFlagRequired("clause")
	return cmd
}

func newEvidenceUploadCmd(rootOpts *rootOptions) *cobra.Command {
	var title string
	var description string
	var kind string
	var sourceURL string

	cmd := &cobra.Command{
		Use:   "upload <archivo> --title <t> [--kind attachment|external_url] [--source-url <https://...>] [--description <d>]",
		Short: "Sube una evidencia binaria verificada por SHA-256",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			filePath := args[0]
			expectedSHA, err := computeFileSHA256(filePath)
			if err != nil {
				return err
			}

			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			ev, err := rc.client.UploadEvidenceFile(cmd.Context(), rc.orgID, repoID, apiclient.UploadEvidenceRequest{
				Kind:           kind,
				Title:          title,
				Description:    description,
				SourceURL:      sourceURL,
				ExpectedSHA256: expectedSHA,
				FilePath:       filePath,
			})
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "evidence": ev})
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "[OK] Evidencia subida: %s (%s)\n", ev.ID, ev.Kind)
			_, _ = fmt.Fprintf(w, "content_sha256: %s\n", ev.ContentSHA256)
			if ev.ByteSize != nil {
				_, _ = fmt.Fprintf(w, "byte_size:      %d\n", *ev.ByteSize)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "Título descriptivo de la evidencia")
	cmd.Flags().StringVar(&description, "description", "", "Descripción opcional")
	cmd.Flags().StringVar(&kind, "kind", "attachment", "Tipo de evidencia: attachment o external_url")
	cmd.Flags().StringVar(&sourceURL, "source-url", "", "URL HTTPS de origen (requerida para external_url)")
	_ = cmd.MarkFlagRequired("title")
	return cmd
}

func newEvidenceListCmd(rootOpts *rootOptions) *cobra.Command {
	var kind string
	var limit int

	cmd := &cobra.Command{
		Use:   "list [--kind clause_ref|attachment|external_url] [--limit <n>]",
		Short: "Lista evidencias trazables del repositorio",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			items, err := rc.client.ListEvidence(cmd.Context(), rc.orgID, repoID, kind, limit)
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "items": items})
			}
			w := cmd.OutOrStdout()
			if len(items) == 0 {
				_, _ = fmt.Fprintln(w, "No hay evidencias registradas.")
				return nil
			}
			for _, ev := range items {
				_, _ = fmt.Fprintf(w, "%s  [%s]  %s  sha256=%s\n", ev.ID, ev.Kind, ev.Title, shortHash(ev.ContentSHA256))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "Filtrar por tipo: clause_ref, attachment o external_url")
	cmd.Flags().IntVar(&limit, "limit", 50, "Máximo de resultados (1..100)")
	return cmd
}

func newEvidenceViewCmd(rootOpts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "view <evidence-id>",
		Short: "Muestra los metadatos verificables de una evidencia (sin exponer blob_key)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}
			ev, err := rc.client.GetEvidence(cmd.Context(), rc.orgID, repoID, args[0])
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "evidence": ev})
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "Evidencia:      %s (%s)\n", ev.ID, ev.Kind)
			_, _ = fmt.Fprintf(w, "Título:         %s\n", ev.Title)
			if ev.Description != "" {
				_, _ = fmt.Fprintf(w, "Descripción:    %s\n", ev.Description)
			}
			_, _ = fmt.Fprintf(w, "content_sha256: %s\n", ev.ContentSHA256)
			if ev.OriginalFilename != nil {
				_, _ = fmt.Fprintf(w, "Archivo:        %s\n", *ev.OriginalFilename)
			}
			if ev.ByteSize != nil {
				_, _ = fmt.Fprintf(w, "byte_size:      %d\n", *ev.ByteSize)
			}
			if ev.SourceURL != nil {
				_, _ = fmt.Fprintf(w, "source_url:     %s\n", *ev.SourceURL)
			}
			if ev.RefCommitHash != nil && ev.RefDocKey != nil && ev.RefClauseID != nil {
				_, _ = fmt.Fprintf(w, "Referencia:     %s %s#%s\n", shortHash(*ev.RefCommitHash), *ev.RefDocKey, *ev.RefClauseID)
			}
			return nil
		},
	}
}

func newEvidenceDownloadCmd(rootOpts *rootOptions) *cobra.Command {
	var outPath string
	var force bool

	cmd := &cobra.Command{
		Use:   "download <evidence-id> --out <ruta> [--force]",
		Short: "Descarga una evidencia verificando su SHA-256 antes de moverla al destino",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dest := filepath.Clean(outPath)
			if !force {
				if _, statErr := os.Stat(dest); statErr == nil {
					return newExitError(2, "IO_ERROR", fmt.Sprintf("El archivo destino %q ya existe (use --force para sobrescribir)", filepath.ToSlash(dest)), nil)
				} else if !errors.Is(statErr, os.ErrNotExist) {
					return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo comprobar el destino %q: %v", filepath.ToSlash(dest), statErr), statErr)
				}
			}

			rc, repoID, err := ensureRemoteRepo(cmd.Context(), rootOpts, "")
			if err != nil {
				return err
			}

			dir := filepath.Dir(dest)
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo crear el directorio %q: %v", filepath.ToSlash(dir), err), err)
			}

			tmpFile, err := os.CreateTemp(dir, ".lexdag-ev-*")
			if err != nil {
				return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo crear archivo temporal en %q: %v", filepath.ToSlash(dir), err), err)
			}
			tmpPath := tmpFile.Name()
			cleanup := true
			defer func() {
				if cleanup {
					_ = os.Remove(tmpPath)
				}
			}()

			dl, dlErr := rc.client.DownloadEvidenceFile(cmd.Context(), rc.orgID, repoID, args[0], tmpFile)
			if dlErr != nil {
				_ = tmpFile.Close()
				return mapClientError(dlErr)
			}
			if err := tmpFile.Sync(); err != nil {
				_ = tmpFile.Close()
				return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo sincronizar la descarga temporal: %v", err), err)
			}
			if err := tmpFile.Chmod(0o600); err != nil {
				_ = tmpFile.Close()
				return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudieron aplicar permisos al archivo descargado: %v", err), err)
			}
			if err := tmpFile.Close(); err != nil {
				return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo cerrar la descarga temporal: %v", err), err)
			}
			if err := os.Rename(tmpPath, dest); err != nil {
				return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo mover la evidencia descargada a %q: %v", filepath.ToSlash(dest), err), err)
			}
			cleanup = false

			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{
					"ok":             true,
					"output_path":    filepath.ToSlash(dest),
					"content_sha256": dl.ContentSHA256,
					"content_type":   dl.ContentType,
					"byte_size":      dl.ByteSize,
				})
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "[OK] Evidencia descargada y verificada en %s.\n", filepath.ToSlash(dest))
			_, _ = fmt.Fprintf(w, "content_sha256: %s\n", dl.ContentSHA256)
			_, _ = fmt.Fprintf(w, "byte_size:      %d\n", dl.ByteSize)
			return nil
		},
	}
	cmd.Flags().StringVar(&outPath, "out", "", "Ruta de archivo destino")
	cmd.Flags().BoolVar(&force, "force", false, "Permitir sobrescribir el archivo destino si ya existe")
	_ = cmd.MarkFlagRequired("out")
	return cmd
}

func computeFileSHA256(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- ruta explícita proporcionada por el usuario
	if err != nil {
		return "", newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo abrir %q: %v", path, err), err)
	}
	defer func() {
		_ = f.Close()
	}()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo calcular SHA-256 de %q: %v", path, err), err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
