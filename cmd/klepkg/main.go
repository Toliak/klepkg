package main

import (
	"os"

	"github.com/toliak/klepkg/internal/cli"
)

var version = "dev"

func main() {
	os.Exit(cli.Runner{Version: version}.Run(os.Args[1:]))
}
