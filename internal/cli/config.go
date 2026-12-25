package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/google/uuid"
)

const (
	configVersion       = 1
	defaultProfileName  = "default"
	credSourceKeychain  = "keychain"
	credSourceEnv       = "env"
	errCodeAuthNotCfg   = "AUTH_NOT_CONFIGURED"
	errCodeNetworkError = "NETWORK_ERROR"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ConfigFile persiste únicamente metadatos no sensibles de perfiles remotos (0600).
// Jamás almacena PATs ni claves privadas Ed25519.
type ConfigFile struct {
	Version       int                      `json:"version"`
	ActiveProfile string                   `json:"active_profile"`
	Profiles      map[string]ProfileConfig `json:"profiles"`
}

// ProfileConfig contiene la configuración no sensible de un perfil remoto.
type ProfileConfig struct {
	ServerURL      string `json:"server_url"`
	OrgID          string `json:"org_id"`
	OrgSlug        string `json:"org_slug,omitempty"`
	UserID         string `json:"user_id,omitempty"`
	AuthMethod     string `json:"auth_method,omitempty"`
	TokenPrefix    string `json:"token_prefix,omitempty"`
	DefaultRepo    string `json:"default_repo,omitempty"`
	DefaultKeyPath string `json:"default_key_path,omitempty"`
}

type remoteContext struct {
	profileName       string
	configPath        string
	serverURL         string
	orgID             string
	orgSlug           string
	userID            string
	repoRef           string
	defaultKeyPath    string
	allowInsecureHTTP bool
	token             string
	credentialSource  string
	client            *apiclient.Client
	profile           ProfileConfig
	hasProfile        bool
}

func resolveConfigPath(rootOpts *rootOptions) (string, error) {
	if p := strings.TrimSpace(rootOpts.configPath); p != "" {
		return filepath.Clean(p), nil
	}
	if p := strings.TrimSpace(rootOpts.deps.Getenv("LEXDAG_CONFIG")); p != "" {
		return filepath.Clean(p), nil
	}
	if p := strings.TrimSpace(rootOpts.deps.ConfigPath); p != "" {
		return filepath.Clean(p), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo determinar el directorio de configuración del usuario: %v", err), err)
	}
	return filepath.Join(dir, "lexdag", "config.json"), nil
}

func resolveProfileName(rootOpts *rootOptions, cfg *ConfigFile) string {
	if p := strings.TrimSpace(rootOpts.profile); p != "" {
		return p
	}
	if p := strings.TrimSpace(rootOpts.deps.Getenv("LEXDAG_PROFILE")); p != "" {
		return p
	}
	if cfg != nil && strings.TrimSpace(cfg.ActiveProfile) != "" {
		return strings.TrimSpace(cfg.ActiveProfile)
	}
	return defaultProfileName
}

func loadConfig(path string) (*ConfigFile, bool, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- ruta de config.json controlada por usuario o UserConfigDir
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &ConfigFile{
				Version:       configVersion,
				ActiveProfile: defaultProfileName,
				Profiles:      make(map[string]ProfileConfig),
			}, false, nil
		}
		return nil, false, newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo leer la configuración %q: %v", filepath.ToSlash(path), err), err)
	}
	var cfg ConfigFile
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, true, newExitError(2, "IO_ERROR", fmt.Sprintf("Archivo de configuración %q inválido: %v", filepath.ToSlash(path), err), err)
	}
	if cfg.Profiles == nil {
		cfg.Profiles = make(map[string]ProfileConfig)
	}
	if cfg.Version == 0 {
		cfg.Version = configVersion
	}
	return &cfg, true, nil
}

func saveConfig(path string, cfg *ConfigFile) error {
	if cfg.Profiles == nil {
		cfg.Profiles = make(map[string]ProfileConfig)
	}
	cfg.Version = configVersion
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo crear el directorio de configuración %q: %v", filepath.ToSlash(dir), err), err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo serializar la configuración: %v", err), err)
	}
	data = append(data, '\n')
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo guardar la configuración %q: %v", filepath.ToSlash(path), err), err)
	}
	return nil
}

func envAllowsInsecureHTTP(getenv func(string) string) bool {
	raw := strings.TrimSpace(getenv("LEXDAG_ALLOW_INSECURE_HTTP"))
	if raw == "" {
		return false
	}
	b, err := strconv.ParseBool(raw)
	return err == nil && b
}

func resolveAllowInsecureHTTP(rootOpts *rootOptions) bool {
	return rootOpts.insecureHTTP || envAllowsInsecureHTTP(rootOpts.deps.Getenv)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func resolveRemoteContext(rootOpts *rootOptions, requireOrg bool) (*remoteContext, error) {
	cfgPath, err := resolveConfigPath(rootOpts)
	if err != nil {
		return nil, err
	}
	cfg, _, err := loadConfig(cfgPath)
	if err != nil {
		return nil, err
	}

	profileName := resolveProfileName(rootOpts, cfg)
	profile, hasProfile := cfg.Profiles[profileName]

	allowInsecure := resolveAllowInsecureHTTP(rootOpts)
	serverURL := firstNonEmpty(rootOpts.serverURL, rootOpts.deps.Getenv("LEXDAG_SERVER"), profile.ServerURL)
	if serverURL == "" {
		return nil, newExitError(2, errCodeAuthNotCfg, "No hay servidor configurado. Ejecute 'lexdag auth login --server <url>' o defina --server / LEXDAG_SERVER", nil)
	}

	token := strings.TrimSpace(rootOpts.deps.Getenv("LEXDAG_TOKEN"))
	credSource := credSourceEnv
	if token == "" {
		credSource = credSourceKeychain
		stored, getErr := rootOpts.deps.Secrets.Get(keyringService, profileAccount(profileName))
		if getErr != nil {
			if errors.Is(getErr, ErrSecretNotFound) {
				return nil, newExitError(2, errCodeAuthNotCfg,
					fmt.Sprintf("No hay PAT guardado para el perfil %q. Ejecute 'lexdag auth login --server %s' o defina LEXDAG_TOKEN", profileName, serverURL),
					getErr,
				)
			}
			return nil, newExitError(2, "IO_ERROR", getErr.Error(), getErr)
		}
		token = strings.TrimSpace(stored)
	}
	if token == "" {
		return nil, newExitError(2, errCodeAuthNotCfg, "El token PAT está vacío. Vuelva a autenticarse con 'lexdag auth login'", nil)
	}

	client, err := apiclient.New(serverURL, token, apiclient.Options{
		HTTPClient:        rootOpts.deps.HTTPClient,
		AllowInsecureHTTP: allowInsecure,
	})
	if err != nil {
		return nil, mapClientError(err)
	}

	orgID := firstNonEmpty(rootOpts.orgID, rootOpts.deps.Getenv("LEXDAG_ORG"), profile.OrgID)
	if requireOrg && orgID == "" {
		return nil, newExitError(2, errCodeAuthNotCfg, "No hay organización configurada. Ejecute 'lexdag auth login' o defina --org / LEXDAG_ORG", nil)
	}
	repoRef := firstNonEmpty(rootOpts.repoRef, rootOpts.deps.Getenv("LEXDAG_REPO"), profile.DefaultRepo)

	return &remoteContext{
		profileName:       profileName,
		configPath:        cfgPath,
		serverURL:         client.BaseURL(),
		orgID:             orgID,
		orgSlug:           profile.OrgSlug,
		userID:            profile.UserID,
		repoRef:           repoRef,
		defaultKeyPath:    profile.DefaultKeyPath,
		allowInsecureHTTP: allowInsecure,
		token:             token,
		credentialSource:  credSource,
		client:            client,
		profile:           profile,
		hasProfile:        hasProfile,
	}, nil
}

func resolveRepoID(ctx context.Context, client *apiclient.Client, orgID, repoRef string) (string, error) {
	ref := strings.TrimSpace(repoRef)
	if ref == "" {
		return "", newExitError(2, "INVALID_ARGUMENTS", "Debe indicar un repositorio mediante --repo <uuid|slug>, LEXDAG_REPO o default_repo", nil)
	}
	if parsed, err := uuid.Parse(ref); err == nil {
		return parsed.String(), nil
	}
	if !slugPattern.MatchString(ref) {
		return "", newExitError(2, "INVALID_ARGUMENTS", fmt.Sprintf("Identificador de repositorio inválido %q (use UUID o slug)", ref), nil)
	}
	repos, err := client.ListRepos(ctx, orgID, true)
	if err != nil {
		return "", mapClientError(err)
	}
	for _, r := range repos {
		if r.Slug == ref {
			return r.ID, nil
		}
	}
	return "", newExitError(1, "RESOURCE_NOT_FOUND", fmt.Sprintf("Repositorio %q no encontrado en la organización", ref), nil)
}

func mapClientError(err error) error {
	if err == nil {
		return nil
	}
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		return exitErr
	}
	var apiErr *apiclient.APIError
	if errors.As(err, &apiErr) {
		code := apiErr.Code
		if code == "" {
			code = "INTERNAL_ERROR"
		}
		detail := apiErr.Detail
		if detail == "" {
			detail = fmt.Sprintf("Error HTTP %d del servidor", apiErr.Status)
		}
		return &ExitError{
			Code:        1,
			ErrCode:     code,
			Message:     detail,
			Cause:       apiErr,
			Conflicts:   apiErr.Conflicts,
			FailedGates: apiErr.FailedGates,
		}
	}
	var localErr *apiclient.LocalError
	if errors.As(err, &localErr) {
		exitCode := 2
		if localErr.Code == apiclient.ErrCodeHashMismatch || localErr.Code == "UNAUTHORIZED" {
			exitCode = 1
		}
		return newExitError(exitCode, localErr.Code, localErr.Message, localErr)
	}
	return newExitError(2, errCodeNetworkError, err.Error(), err)
}

func formatTokenPrefix(token string) string {
	trimmed := strings.TrimSpace(token)
	const maxPrefix = 12
	if len(trimmed) <= maxPrefix {
		if len(trimmed) <= 4 {
			return "***"
		}
		return trimmed[:4]
	}
	return trimmed[:maxPrefix]
}
