package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/spf13/cobra"
)

const maxTokenStdinBytes = 4096

func newAuthCmd(rootOpts *rootOptions) *cobra.Command {
	authCmd := &cobra.Command{
		Use:   "auth",
		Short: "Gestiona autenticación remota por PAT y claves Ed25519",
		Long: "Autentica el CLI contra lexdagd exclusivamente mediante Personal Access Tokens\n" +
			"(personal o agent) almacenados en el keychain del sistema operativo.",
		RunE: unknownSubcommandRunE,
	}
	authCmd.AddCommand(
		newAuthLoginCmd(rootOpts),
		newAuthStatusCmd(rootOpts),
		newAuthLogoutCmd(rootOpts),
		newAuthKeysCmd(rootOpts),
	)
	return authCmd
}

func newAuthLoginCmd(rootOpts *rootOptions) *cobra.Command {
	var serverFlag string
	var tokenStdin bool
	var defaultRepo string
	var keyPath string

	cmd := &cobra.Command{
		Use:   "login --server <url> [--token-stdin] [--repo <uuid|slug>] [--key <priv.pem>]",
		Short: "Inicia sesión remota con un PAT y lo guarda en el keychain del SO",
		Long: "El PAT nunca se acepta como flag en línea de comandos.\n" +
			"Se lee desde --token-stdin, la variable LEXDAG_TOKEN o prompt interactivo oculto.\n" +
			"En config.json solo se guardan metadatos no sensibles (permisos 0600).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfgPath, err := resolveConfigPath(rootOpts)
			if err != nil {
				return err
			}
			cfg, _, err := loadConfig(cfgPath)
			if err != nil {
				return err
			}
			profileName := resolveProfileName(rootOpts, cfg)

			serverURL := firstNonEmpty(serverFlag, rootOpts.serverURL, rootOpts.deps.Getenv("LEXDAG_SERVER"))
			if serverURL == "" {
				return newExitError(2, "INVALID_ARGUMENTS", "Debe indicar la URL del servidor mediante --server <url>", nil)
			}
			allowInsecure := resolveAllowInsecureHTTP(rootOpts)
			normalizedURL, err := apiclient.ValidateServerURL(serverURL, allowInsecure)
			if err != nil {
				return mapClientError(err)
			}

			var token string
			credSource := credSourceKeychain
			switch {
			case tokenStdin:
				raw, readErr := io.ReadAll(io.LimitReader(cmd.InOrStdin(), maxTokenStdinBytes+1))
				if readErr != nil {
					return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer el token desde stdin: %v", readErr), readErr)
				}
				if len(raw) > maxTokenStdinBytes {
					return newExitError(2, "INVALID_ARGUMENTS", "El token proporcionado excede el tamaño máximo permitido", nil)
				}
				token = strings.TrimSpace(string(raw))
			case strings.TrimSpace(rootOpts.deps.Getenv("LEXDAG_TOKEN")) != "":
				token = strings.TrimSpace(rootOpts.deps.Getenv("LEXDAG_TOKEN"))
				credSource = credSourceEnv
			default:
				prompted, promptErr := rootOpts.deps.ReadSecret(cmd.InOrStdin(), cmd.ErrOrStderr(), "PAT de lexdag: ")
				if promptErr != nil {
					return newExitError(2, "INVALID_ARGUMENTS", promptErr.Error(), promptErr)
				}
				token = strings.TrimSpace(prompted)
			}
			if token == "" {
				return newExitError(2, "INVALID_ARGUMENTS", "El token PAT no puede estar vacío", nil)
			}

			client, err := apiclient.New(normalizedURL, token, apiclient.Options{
				HTTPClient:        rootOpts.deps.HTTPClient,
				AllowInsecureHTTP: allowInsecure,
			})
			if err != nil {
				return mapClientError(err)
			}

			me, err := client.GetMe(cmd.Context())
			if err != nil {
				return mapClientError(err)
			}
			if me.AuthMethod != "pat_personal" && me.AuthMethod != "pat_agent" {
				return newExitError(1, "UNAUTHORIZED", "El CLI remoto solo admite tokens PAT (personal o agent)", nil)
			}
			if len(me.Memberships) == 0 {
				return newExitError(1, "FORBIDDEN", "El PAT autenticado no tiene membresías organizacionales activas", nil)
			}

			targetOrg := firstNonEmpty(rootOpts.orgID, rootOpts.deps.Getenv("LEXDAG_ORG"))
			selected := me.Memberships[0]
			if targetOrg != "" {
				found := false
				for _, m := range me.Memberships {
					if m.OrganizationID == targetOrg || m.OrgSlug == targetOrg {
						selected = m
						found = true
						break
					}
				}
				if !found {
					return newExitError(1, "FORBIDDEN", fmt.Sprintf("El PAT no pertenece a la organización %q", targetOrg), nil)
				}
			}

			if err := rootOpts.deps.Secrets.Set(keyringService, profileAccount(profileName), token); err != nil {
				return newExitError(2, "IO_ERROR", err.Error(), err)
			}

			prefix := me.TokenPrefix
			if prefix == "" {
				prefix = formatTokenPrefix(token)
			}
			chosenRepo := firstNonEmpty(defaultRepo, rootOpts.repoRef, rootOpts.deps.Getenv("LEXDAG_REPO"))
			cleanKey := ""
			if strings.TrimSpace(keyPath) != "" {
				cleanKey = filepath.ToSlash(filepath.Clean(strings.TrimSpace(keyPath)))
			}

			cfg.ActiveProfile = profileName
			cfg.Profiles[profileName] = ProfileConfig{
				ServerURL:      normalizedURL,
				OrgID:          selected.OrganizationID,
				OrgSlug:        selected.OrgSlug,
				UserID:         me.UserID,
				AuthMethod:     me.AuthMethod,
				TokenPrefix:    prefix,
				DefaultRepo:    chosenRepo,
				DefaultKeyPath: cleanKey,
			}
			if err := saveConfig(cfgPath, cfg); err != nil {
				return err
			}

			resp := map[string]any{
				"ok":                true,
				"profile":           profileName,
				"server_url":        normalizedURL,
				"org_id":            selected.OrganizationID,
				"org_slug":          selected.OrgSlug,
				"role":              selected.Role,
				"user_id":           me.UserID,
				"auth_method":       me.AuthMethod,
				"token_prefix":      prefix,
				"credential_source": credSource,
				"config_path":       filepath.ToSlash(cfgPath),
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, resp)
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "[OK] Sesión configurada para el perfil %q.\n", profileName)
			_, _ = fmt.Fprintf(w, "Servidor:     %s\n", normalizedURL)
			_, _ = fmt.Fprintf(w, "Organización: %s (%s)\n", selected.OrgSlug, selected.OrganizationID)
			_, _ = fmt.Fprintf(w, "Rol vivo:     %s\n", selected.Role)
			_, _ = fmt.Fprintf(w, "Método:       %s (prefijo %s)\n", me.AuthMethod, prefix)
			_, _ = fmt.Fprintf(w, "Credencial:   almacenada en keychain del SO (config.json 0600 sin secreto)\n")
			return nil
		},
	}

	cmd.Flags().StringVar(&serverFlag, "server", "", "URL base del servidor lexdagd")
	cmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, "Leer el PAT desde stdin (ideal para scripts y CI)")
	cmd.Flags().StringVar(&defaultRepo, "repo", "", "Repositorio por defecto (UUID o slug)")
	cmd.Flags().StringVar(&keyPath, "key", "", "Ruta por defecto a la clave privada Ed25519 PKCS#8 PEM")
	return cmd
}

func newAuthStatusCmd(rootOpts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Verifica en vivo el perfil autenticado contra lexdagd",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rc, err := resolveRemoteContext(rootOpts, false)
			if err != nil {
				return err
			}
			me, err := rc.client.GetMe(cmd.Context())
			if err != nil {
				return mapClientError(err)
			}
			orgID := rc.orgID
			orgSlug := rc.orgSlug
			liveRole := ""
			matchedOrg := false
			for _, m := range me.Memberships {
				if orgID == "" || m.OrganizationID == orgID {
					orgID = m.OrganizationID
					orgSlug = m.OrgSlug
					liveRole = m.Role
					matchedOrg = true
					break
				}
			}
			if orgID != "" && !matchedOrg {
				return newExitError(1, "FORBIDDEN", fmt.Sprintf("El PAT autenticado no pertenece a la organización %q", orgID), nil)
			}
			prefix := me.TokenPrefix
			if prefix == "" {
				prefix = rc.profile.TokenPrefix
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{
					"ok":                true,
					"profile":           rc.profileName,
					"server_url":        rc.serverURL,
					"org_id":            orgID,
					"org_slug":          orgSlug,
					"role":              liveRole,
					"user_id":           me.UserID,
					"display_name":      me.DisplayName,
					"auth_method":       me.AuthMethod,
					"token_prefix":      prefix,
					"credential_source": rc.credentialSource,
					"default_repo":      rc.repoRef,
				})
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "[OK] Perfil activo: %s\n", rc.profileName)
			_, _ = fmt.Fprintf(w, "Servidor:     %s\n", rc.serverURL)
			_, _ = fmt.Fprintf(w, "Organización: %s (%s)\n", orgSlug, orgID)
			_, _ = fmt.Fprintf(w, "Usuario:      %s (%s)\n", me.DisplayName, me.UserID)
			_, _ = fmt.Fprintf(w, "Rol vivo:     %s\n", liveRole)
			_, _ = fmt.Fprintf(w, "Método:       %s (prefijo %s)\n", me.AuthMethod, prefix)
			_, _ = fmt.Fprintf(w, "Origen PAT:   %s\n", rc.credentialSource)
			return nil
		},
	}
}

func newAuthLogoutCmd(rootOpts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Elimina la credencial del keychain y el perfil local de forma idempotente",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfgPath, err := resolveConfigPath(rootOpts)
			if err != nil {
				return err
			}
			cfg, existed, err := loadConfig(cfgPath)
			if err != nil {
				return err
			}
			profileName := resolveProfileName(rootOpts, cfg)

			secretDeleted := false
			if delErr := rootOpts.deps.Secrets.Delete(keyringService, profileAccount(profileName)); delErr == nil {
				secretDeleted = true
			} else if !errors.Is(delErr, ErrSecretNotFound) {
				return newExitError(2, "IO_ERROR", delErr.Error(), delErr)
			}

			_, profileExisted := cfg.Profiles[profileName]
			if profileExisted {
				delete(cfg.Profiles, profileName)
				if cfg.ActiveProfile == profileName {
					cfg.ActiveProfile = ""
					for name := range cfg.Profiles {
						cfg.ActiveProfile = name
						break
					}
				}
			}
			if existed || profileExisted {
				if err := saveConfig(cfgPath, cfg); err != nil {
					return err
				}
			}

			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{
					"ok":              true,
					"profile":         profileName,
					"secret_deleted":  secretDeleted,
					"profile_removed": profileExisted,
				})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[OK] Sesión cerrada para el perfil %q.\n", profileName)
			return nil
		},
	}
}

func newAuthKeysCmd(rootOpts *rootOptions) *cobra.Command {
	keysCmd := &cobra.Command{
		Use:   "keys",
		Short: "Administra claves públicas Ed25519 de autor en la organización",
		RunE:  unknownSubcommandRunE,
	}
	keysCmd.AddCommand(
		newAuthKeysRegisterCmd(rootOpts),
		newAuthKeysListCmd(rootOpts),
		newAuthKeysRevokeCmd(rootOpts),
	)
	return keysCmd
}

func newAuthKeysRegisterCmd(rootOpts *rootOptions) *cobra.Command {
	var pubKeyPath string
	var label string

	cmd := &cobra.Command{
		Use:   "register --public-key <pub.pem> --label <texto>",
		Short: "Registra una clave pública Ed25519 para firmar confirmaciones remotas",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rc, err := resolveRemoteContext(rootOpts, true)
			if err != nil {
				return err
			}
			raw, err := os.ReadFile(pubKeyPath) // #nosec G304 -- ruta explícita de --public-key
			if err != nil {
				return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer la clave pública %q: %v", pubKeyPath, err), err)
			}
			created, err := rc.client.RegisterUserKey(cmd.Context(), rc.orgID, string(raw), label)
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "key": created})
			}
			w := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(w, "[OK] Clave pública Ed25519 registrada.\n")
			_, _ = fmt.Fprintf(w, "key_id:   %s\n", created.KeyID)
			_, _ = fmt.Fprintf(w, "etiqueta: %s\n", created.Label)
			return nil
		},
	}
	cmd.Flags().StringVar(&pubKeyPath, "public-key", "", "Ruta al archivo PEM PKIX de la clave pública Ed25519")
	cmd.Flags().StringVar(&label, "label", "", "Etiqueta descriptiva de la clave")
	_ = cmd.MarkFlagRequired("public-key")
	_ = cmd.MarkFlagRequired("label")
	return cmd
}

func newAuthKeysListCmd(rootOpts *rootOptions) *cobra.Command {
	var all bool
	var activeOnly bool

	cmd := &cobra.Command{
		Use:   "list [--all] [--active-only]",
		Short: "Lista claves públicas Ed25519 registradas en la organización",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rc, err := resolveRemoteContext(rootOpts, true)
			if err != nil {
				return err
			}
			items, err := rc.client.ListUserKeys(cmd.Context(), rc.orgID, all, activeOnly)
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "items": items})
			}
			w := cmd.OutOrStdout()
			if len(items) == 0 {
				_, _ = fmt.Fprintln(w, "No hay claves públicas registradas.")
				return nil
			}
			for _, k := range items {
				state := "[ACTIVA]"
				if k.RevokedAt != nil {
					state = "[REVOCADA]"
				}
				_, _ = fmt.Fprintf(w, "%s %s  %s\n", state, k.KeyID, k.Label)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Incluir claves de todos los miembros de la organización")
	cmd.Flags().BoolVar(&activeOnly, "active-only", false, "Mostrar únicamente claves no revocadas")
	return cmd
}

func newAuthKeysRevokeCmd(rootOpts *rootOptions) *cobra.Command {
	var reason string

	cmd := &cobra.Command{
		Use:   "revoke <key-id> [--reason <texto>]",
		Short: "Revoca una clave pública Ed25519 sin eliminarla (preserva verificación histórica)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rc, err := resolveRemoteContext(rootOpts, true)
			if err != nil {
				return err
			}
			revoked, err := rc.client.RevokeUserKey(cmd.Context(), rc.orgID, args[0], reason)
			if err != nil {
				return mapClientError(err)
			}
			if rootOpts.jsonOutput {
				return writeJSONOrErr(cmd, map[string]any{"ok": true, "key": revoked})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[OK] Clave %s revocada.\n", revoked.KeyID)
			return nil
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "Motivo opcional de revocación")
	return cmd
}

func writeJSONOrErr(cmd *cobra.Command, v any) error {
	if err := writeJSON(cmd.OutOrStdout(), v); err != nil {
		return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo escribir la salida JSON: %v", err), err)
	}
	return nil
}

func ensureRemoteRepo(ctx context.Context, rootOpts *rootOptions, explicitRepo string) (*remoteContext, string, error) {
	rc, err := resolveRemoteContext(rootOpts, true)
	if err != nil {
		return nil, "", err
	}
	ref := firstNonEmpty(explicitRepo, rc.repoRef)
	repoID, err := resolveRepoID(ctx, rc.client, rc.orgID, ref)
	if err != nil {
		return nil, "", err
	}
	return rc, repoID, nil
}
