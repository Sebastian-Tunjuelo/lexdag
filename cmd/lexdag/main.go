package main

import (
	"os"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/cli"
)

var version = "0.3.0-dev"

func main() {
	os.Exit(cli.Execute(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, version))
}
