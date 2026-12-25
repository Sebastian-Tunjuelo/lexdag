package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/httpapi"
)

// RunOpenAPICommand serializa el esquema OpenAPI 3.1 completo de lexdagd sin abrir
// conexiones a PostgreSQL ni a MinIO y sin exigir variables de entorno secretas.
func RunOpenAPICommand(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("openapi", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	outPath := fs.String("out", "", "ruta del archivo destino donde escribir el JSON OpenAPI 3.1")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("flags inválidos para openapi: %w", err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("argumentos inesperados para openapi: %v", fs.Args())
	}

	spec, err := httpapi.BuildOpenAPIJSON()
	if err != nil {
		return fmt.Errorf("generar esquema OpenAPI 3.1: %w", err)
	}

	if *outPath == "" {
		_, err = stdout.Write(spec)
		return err
	}

	return writeFileAtomic(*outPath, spec, 0o644)
}

func writeFileAtomic(dest string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("crear directorio padre %q: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".openapi-*.tmp")
	if err != nil {
		return fmt.Errorf("crear archivo temporal en %q: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("escribir esquema OpenAPI en temporal: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("cerrar archivo temporal: %w", err)
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return fmt.Errorf("establecer permisos de %q: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, dest); err != nil {
		return fmt.Errorf("reemplazar %q atómicamente: %w", dest, err)
	}
	cleanup = false
	return nil
}
