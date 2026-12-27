package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultHealthcheckTimeout = 3 * time.Second

// RunHealthcheckCommand implementa `lexdagd healthcheck [--url <url>] [--timeout 3s]`
// para habilitar HEALTHCHECK en imágenes distroless sin curl ni shell.
func RunHealthcheckCommand(args []string, getenv func(string) string, stderr io.Writer) error {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if stderr == nil {
		stderr = io.Discard
	}

	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	urlFlag := fs.String("url", "", "URL completa de verificación (por defecto http://127.0.0.1:<puerto>/healthz)")
	timeoutFlag := fs.Duration("timeout", defaultHealthcheckTimeout, "Timeout máximo de la petición HTTP")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *timeoutFlag <= 0 {
		return errors.New("healthcheck: --timeout debe ser > 0")
	}

	targetURL := strings.TrimSpace(*urlFlag)
	if targetURL == "" {
		addr, err := resolveListenAddr(getenv)
		if err != nil {
			return err
		}
		targetURL, err = deriveLocalHealthzURL(addr)
		if err != nil {
			return err
		}
	}

	u, err := url.Parse(targetURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("healthcheck: URL inválida %q", targetURL)
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeoutFlag)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return fmt.Errorf("healthcheck: error al construir petición: %w", err)
	}
	client := &http.Client{Timeout: *timeoutFlag}
	resp, err := client.Do(req) // #nosec G107 -- targetURL es derivado de localhost o flag explícito del operador
	if err != nil {
		return fmt.Errorf("healthcheck: fallo al consultar %s: %w", targetURL, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck: estado HTTP inesperado %d en %s", resp.StatusCode, targetURL)
	}
	return nil
}

func deriveLocalHealthzURL(listenAddr string) (string, error) {
	trimmed := strings.TrimSpace(listenAddr)
	if strings.HasPrefix(trimmed, ":") {
		port, err := strconv.Atoi(trimmed[1:])
		if err != nil || port < 1 || port > 65535 {
			return "", fmt.Errorf("healthcheck: puerto inválido en LEXDAG_LISTEN_ADDR %q", listenAddr)
		}
		return fmt.Sprintf("http://127.0.0.1:%d/healthz", port), nil
	}
	_, portStr, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "", fmt.Errorf("healthcheck: dirección inválida en LEXDAG_LISTEN_ADDR %q", listenAddr)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("healthcheck: puerto inválido en LEXDAG_LISTEN_ADDR %q", listenAddr)
	}
	return fmt.Sprintf("http://127.0.0.1:%d/healthz", port), nil
}
