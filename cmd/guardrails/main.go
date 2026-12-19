package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "uso: guardrails <subcomando> [opciones]\nsubcomandos disponibles: check-spec")
		return 1
	}

	switch args[0] {
	case "check-spec":
		return runCheckSpec(args[1:], stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "subcomando desconocido: %q (disponibles: check-spec)\n", args[0])
		return 1
	}
}

func runCheckSpec(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check-spec", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "docs/specs", "directorio donde residen las especificaciones SPEC-*.md")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	violations, count, err := CheckSpecsDir(*dir)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "check-spec: error al leer %s: %v\n", *dir, err)
		return 1
	}
	if len(violations) > 0 {
		for _, v := range violations {
			_, _ = fmt.Fprintln(stderr, v.String())
		}
		return 1
	}

	_, _ = fmt.Fprintf(stdout, "check-spec: %d especificacion(es) validada(s) sin errores en %s\n", count, *dir)
	return 0
}
