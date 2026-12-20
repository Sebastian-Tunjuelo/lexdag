package cli

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/spf13/cobra"
)

type keygenResultJSON struct {
	OK             bool   `json:"ok"`
	KeyID          string `json:"key_id"`
	PrivateKeyPath string `json:"private_key_path"`
	PublicKeyPath  string `json:"public_key_path"`
}

func newKeygenCmd(rootOpts *rootOptions) *cobra.Command {
	var out string
	var force bool

	cmd := &cobra.Command{
		Use:   "keygen --out <dir-o-prefijo> [--force]",
		Short: "Genera un par de claves Ed25519 en formato PEM estándar",
		Long: "Genera un par de claves Ed25519 local. La clave privada se guarda en PEM PKCS#8\n" +
			"con permisos restrictivos (0600) y la clave pública en PEM PKIX (0644).\n" +
			"Nunca imprime material privado en pantalla.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runKeygen(cmd, rootOpts, out, force)
		},
	}

	cmd.Flags().StringVar(&out, "out", "", "Directorio destino o prefijo de archivo para las claves PEM")
	cmd.Flags().BoolVar(&force, "force", false, "Permitir sobrescribir archivos de clave existentes")
	_ = cmd.MarkFlagRequired("out")

	return cmd
}

func resolveKeyPaths(out string) (privPath, pubPath string) {
	if strings.HasSuffix(out, "/") || strings.HasSuffix(out, `\`) {
		dir := filepath.Clean(out)
		return filepath.Join(dir, "lexdag_ed25519.pem"), filepath.Join(dir, "lexdag_ed25519.pub.pem")
	}
	if info, err := os.Stat(out); err == nil && info.IsDir() {
		dir := filepath.Clean(out)
		return filepath.Join(dir, "lexdag_ed25519.pem"), filepath.Join(dir, "lexdag_ed25519.pub.pem")
	}
	clean := filepath.Clean(out)
	return clean + ".pem", clean + ".pub.pem"
}

func runKeygen(cmd *cobra.Command, rootOpts *rootOptions, out string, force bool) error {
	if strings.TrimSpace(out) == "" {
		return newExitError(2, "INVALID_ARGUMENTS", "El flag --out no puede estar vacío", nil)
	}

	privPath, pubPath := resolveKeyPaths(out)
	privDir := filepath.Dir(privPath)
	if err := os.MkdirAll(privDir, 0o750); err != nil {
		return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo crear el directorio %q: %v", privDir, err), err)
	}

	kp, err := dag.GenerateKeyPair(nil)
	if err != nil {
		code, msg := extractDomainError(err)
		return newExitError(2, code, msg, err)
	}

	privDER, err := x509.MarshalPKCS8PrivateKey(kp.PrivateKey)
	if err != nil {
		return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo serializar la clave privada PKCS#8: %v", err), err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(kp.PublicKey)
	if err != nil {
		return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo serializar la clave pública PKIX: %v", err), err)
	}

	privPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER})
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})

	if !force {
		if _, statErr := os.Stat(pubPath); statErr == nil {
			return newExitError(2, "KEY_ALREADY_EXISTS", fmt.Sprintf("La clave pública %q ya existe (use --force para sobrescribir)", filepath.ToSlash(pubPath)), nil)
		}
		f, openErr := os.OpenFile(privPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- ruta explícita de --out
		if openErr != nil {
			if errors.Is(openErr, os.ErrExist) {
				return newExitError(2, "KEY_ALREADY_EXISTS", fmt.Sprintf("La clave privada %q ya existe (use --force para sobrescribir)", filepath.ToSlash(privPath)), openErr)
			}
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo crear la clave privada %q: %v", filepath.ToSlash(privPath), openErr), openErr)
		}
		if _, writeErr := f.Write(privPEM); writeErr != nil {
			_ = f.Close()
			_ = os.Remove(privPath)
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo escribir la clave privada %q: %v", filepath.ToSlash(privPath), writeErr), writeErr)
		}
		if syncErr := f.Sync(); syncErr != nil {
			_ = f.Close()
			_ = os.Remove(privPath)
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo sincronizar la clave privada %q: %v", filepath.ToSlash(privPath), syncErr), syncErr)
		}
		if closeErr := f.Close(); closeErr != nil {
			_ = os.Remove(privPath)
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo cerrar la clave privada %q: %v", filepath.ToSlash(privPath), closeErr), closeErr)
		}

		pubFile, pubOpenErr := os.OpenFile(pubPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) // #nosec G302,G304 -- clave pública PEM PKIX intencionalmente legible
		if pubOpenErr != nil {
			_ = os.Remove(privPath)
			if errors.Is(pubOpenErr, os.ErrExist) {
				return newExitError(2, "KEY_ALREADY_EXISTS", fmt.Sprintf("La clave pública %q ya existe (use --force para sobrescribir)", filepath.ToSlash(pubPath)), pubOpenErr)
			}
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo crear la clave pública %q: %v", filepath.ToSlash(pubPath), pubOpenErr), pubOpenErr)
		}
		if _, writeErr := pubFile.Write(pubPEM); writeErr != nil {
			_ = pubFile.Close()
			_ = os.Remove(pubPath)
			_ = os.Remove(privPath)
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo escribir la clave pública %q: %v", filepath.ToSlash(pubPath), writeErr), writeErr)
		}
		if syncErr := pubFile.Sync(); syncErr != nil {
			_ = pubFile.Close()
			_ = os.Remove(pubPath)
			_ = os.Remove(privPath)
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo sincronizar la clave pública %q: %v", filepath.ToSlash(pubPath), syncErr), syncErr)
		}
		if closeErr := pubFile.Close(); closeErr != nil {
			_ = os.Remove(pubPath)
			_ = os.Remove(privPath)
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo cerrar la clave pública %q: %v", filepath.ToSlash(pubPath), closeErr), closeErr)
		}
	} else {
		if err := writeFileAtomic(privPath, privPEM, 0o600); err != nil {
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo guardar la clave privada %q: %v", filepath.ToSlash(privPath), err), err)
		}
		if err := writeFileAtomic(pubPath, pubPEM, 0o644); err != nil {
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo guardar la clave pública %q: %v", filepath.ToSlash(pubPath), err), err)
		}
	}

	privSlash := filepath.ToSlash(privPath)
	pubSlash := filepath.ToSlash(pubPath)

	if rootOpts.jsonOutput {
		if err := writeJSON(cmd.OutOrStdout(), keygenResultJSON{
			OK:             true,
			KeyID:          kp.KeyID,
			PrivateKeyPath: privSlash,
			PublicKeyPath:  pubSlash,
		}); err != nil {
			return newExitError(2, "IO_ERROR", fmt.Sprintf("No se pudo escribir la salida JSON: %v", err), err)
		}
		return nil
	}

	w := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(w, "Par de claves Ed25519 generado.\n")
	_, _ = fmt.Fprintf(w, "key_id: %s\n", kp.KeyID)
	_, _ = fmt.Fprintf(w, "Clave privada (0600): %s\n", privSlash)
	_, _ = fmt.Fprintf(w, "Clave pública (0644): %s\n", pubSlash)
	return nil
}
