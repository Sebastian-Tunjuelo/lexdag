package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

const (
	defaultWarmupTimeout = 10 * time.Second
	minWarmupTimeout     = 1 * time.Second
	maxWarmupTimeout     = 60 * time.Second
	warmupRetryDelay     = 250 * time.Millisecond
)

func newMCPCmd(rootOpts *rootOptions) *cobra.Command {
	mcpCmd := &cobra.Command{
		Use:   "mcp",
		Short: "Servidor Model Context Protocol (MCP) en modo stdio local",
		Args:  cobra.ArbitraryArgs,
		RunE:  unknownSubcommandRunE,
	}

	var skipWarmup bool
	var warmupTimeout time.Duration

	serveCmd := &cobra.Command{
		Use:   "serve [--skip-warmup] [--warmup-timeout 10s]",
		Short: "Inicia el servidor MCP por stdin/stdout (JSON-RPC 2.0 exclusivo en stdout)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if warmupTimeout < minWarmupTimeout || warmupTimeout > maxWarmupTimeout {
				return newExitError(2, "INVALID_ARGUMENTS",
					fmt.Sprintf("El flag --warmup-timeout debe estar entre %s y %s", minWarmupTimeout, maxWarmupTimeout),
					nil)
			}

			rc, err := resolveRemoteContext(rootOpts, true)
			if err != nil {
				return err
			}

			stderr := cmd.ErrOrStderr()
			if strings.HasPrefix(rc.token, "lxd_pat_") {
				_, _ = fmt.Fprintln(stderr, "Aviso [lexdag mcp]: está usando un PAT personal (lxd_pat_). Para mayor aislamiento con agentes de IA, se recomienda emitir un PAT kind=agent (lxd_agt_) con permisos mínimos.")
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			if !skipWarmup {
				if err := warmupHealthz(ctx, rc.client, warmupTimeout, stderr); err != nil {
					return newExitError(1, "SERVICE_UNAVAILABLE", fmt.Sprintf("No se pudo calentar /healthz en %s: %v", rc.serverURL, err), err)
				}
			}

			backend := mcpserver.NewRemoteBackend(rc.client, rc.orgID)
			srv, err := mcpserver.NewServer(backend, mcpserver.ServerConfig{
				Version:        cmd.Root().Version,
				DefaultRepoRef: rc.repoRef,
			})
			if err != nil {
				return newExitError(1, "INTERNAL_ERROR", fmt.Sprintf("No se pudo inicializar el servidor MCP: %v", err), err)
			}

			transport := rootOpts.deps.MCPTransport
			if transport == nil {
				transport = &mcp.StdioTransport{}
			}

			if err := srv.Run(ctx, transport); err != nil && !errors.Is(err, context.Canceled) {
				return newExitError(1, "MCP_SERVER_ERROR", fmt.Sprintf("Error del servidor MCP: %v", err), err)
			}
			return nil
		},
	}

	serveCmd.Flags().BoolVar(&skipWarmup, "skip-warmup", false, "Omitir el ping inicial GET /healthz antes de iniciar JSON-RPC")
	serveCmd.Flags().DurationVar(&warmupTimeout, "warmup-timeout", defaultWarmupTimeout, "Tiempo máximo para el ping inicial GET /healthz (1s..60s)")

	mcpCmd.AddCommand(serveCmd)
	return mcpCmd
}

func warmupHealthz(ctx context.Context, client *apiclient.Client, timeout time.Duration, stderr io.Writer) error {
	wCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var lastErr error
	for attempt := 0; ; attempt++ {
		if err := client.Healthz(wCtx); err == nil {
			if attempt > 0 {
				_, _ = fmt.Fprintf(stderr, "Aviso [lexdag mcp]: servidor disponible tras %d reintento(s) de calentamiento.\n", attempt)
			}
			return nil
		} else {
			lastErr = err
			if !isRetryableWarmupError(err) {
				return err
			}
		}

		delay := warmupRetryDelay * time.Duration(1<<min(attempt, 3))
		timer := time.NewTimer(delay)
		select {
		case <-wCtx.Done():
			timer.Stop()
			if lastErr != nil {
				return fmt.Errorf("%w (último error: %w)", wCtx.Err(), lastErr)
			}
			return wCtx.Err()
		case <-timer.C:
		}
	}
}

func isRetryableWarmupError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *apiclient.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Status {
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return true
		default:
			return false
		}
	}
	var localErr *apiclient.LocalError
	if errors.As(err, &localErr) {
		return localErr.Code == apiclient.ErrCodeNetworkError && !strings.Contains(strings.ToLower(localErr.Message), "x509:") && !strings.Contains(strings.ToLower(localErr.Message), "tls:")
	}
	return false
}
