package mcpserver

import (
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ServerConfig parametriza la construcción del servidor MCP de lexdag.
type ServerConfig struct {
	Version        string
	DefaultRepoRef string
}

// NewServer construye un servidor MCP con exactamente 6 herramientas y 4 recursos/plantillas lexdag://.
// No registra herramientas de aprobación, revisión, fusión ni administración (ADR-0003).
func NewServer(backend Backend, cfg ServerConfig) (*mcp.Server, error) {
	if backend == nil {
		return nil, errors.New("mcpserver: Backend nulo")
	}
	version := strings.TrimSpace(cfg.Version)
	if version == "" {
		version = "0.3.0-dev"
	}

	srv := mcp.NewServer(
		&mcp.Implementation{
			Name:    ServerName,
			Version: version,
		},
		&mcp.ServerOptions{
			Instructions: ServerInstructions,
		},
	)

	defaultRepo := strings.TrimSpace(cfg.DefaultRepoRef)
	registerTools(srv, backend, defaultRepo)
	registerResources(srv, backend)

	return srv, nil
}
