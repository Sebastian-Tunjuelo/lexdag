package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/observability"
)

// version se inyecta en tiempo de compilación mediante -ldflags="-X main.version=...".
var version = "1.0.0-dev"

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "healthcheck" {
		if err := RunHealthcheckCommand(os.Args[2:], os.Getenv, os.Stderr); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
		return
	}

	logger := observability.NewLogger(os.Stderr, slog.LevelInfo, nil)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) >= 2 && os.Args[1] == "openapi" {
		if err := RunOpenAPICommand(os.Args[2:], os.Stdout); err != nil {
			logger.Error("comando openapi falló", slog.String("error", err.Error()))
			os.Exit(1)
		}
		return
	}

	if len(os.Args) >= 2 && os.Args[1] == "server-keys" {
		if err := RunServerKeysCommand(ctx, os.Args[2:], os.Getenv, os.Stdout); err != nil {
			logger.Error("comando server-keys falló", slog.String("error", err.Error()))
			os.Exit(1)
		}
		return
	}

	if len(os.Args) >= 2 && os.Args[1] == "seed" {
		if err := RunSeedCommand(ctx, os.Args[2:], os.Getenv, os.Stdout); err != nil {
			logger.Error("comando seed falló", slog.String("error", err.Error()))
			os.Exit(1)
		}
		return
	}

	if len(os.Args) >= 2 && os.Args[1] == "eval-rag" {
		if err := RunEvalRAGCommand(ctx, os.Args[2:], os.Getenv, os.Stdout); err != nil {
			logger.Error("comando eval-rag falló", slog.String("error", err.Error()))
			os.Exit(1)
		}
		return
	}

	cfg, err := LoadConfig(os.Getenv)
	if err != nil {
		logger.Error("configuración inválida de arranque", slog.String("error", err.Error()))
		os.Exit(1)
	}

	if err := Run(ctx, cfg, nil, nil); err != nil {
		logger.Error("lexdagd terminó con error", slog.String("error", err.Error()))
		os.Exit(1)
	}
}
