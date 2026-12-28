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
		_, _ = fmt.Fprintln(stderr, "uso: guardrails <subcomando> [opciones]\nsubcomandos disponibles: check-spec, check-guardrails, check-e2e-quality")
		return 1
	}

	switch args[0] {
	case "check-spec":
		return runCheckSpec(args[1:], stdout, stderr)
	case "check-guardrails":
		return runCheckGuardrails(args[1:], stdout, stderr)
	case "check-e2e-quality":
		return runCheckE2EQuality(args[1:], stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "subcomando desconocido: %q (disponibles: check-spec, check-guardrails, check-e2e-quality)\n", args[0])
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

func runCheckGuardrails(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check-guardrails", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "directorio raíz del repositorio lexdag")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	violations, err := CheckGuardrails(*root)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "check-guardrails: error al analizar %s: %v\n", *root, err)
		return 1
	}
	if len(violations) > 0 {
		for _, v := range violations {
			_, _ = fmt.Fprintln(stderr, v.String())
		}
		return 1
	}

	_, _ = fmt.Fprintf(stdout, "check-guardrails: todas las compuertas de arquitectura pasaron sin violaciones en %s\n", *root)
	return 0
}

func runCheckE2EQuality(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check-e2e-quality", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "directorio raíz del repositorio lexdag")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	violations, err := CheckE2EQuality(*root)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "check-e2e-quality: error al analizar %s: %v\n", *root, err)
		return 1
	}
	if len(violations) > 0 {
		for _, v := range violations {
			_, _ = fmt.Fprintln(stderr, v.String())
		}
		return 1
	}

	_, _ = fmt.Fprintf(stdout, "check-e2e-quality: todas las reglas de calidad E2E pasaron sin violaciones en %s\n", *root)
	return 0
}
