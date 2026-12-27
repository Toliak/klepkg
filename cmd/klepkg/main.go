package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/toliak/klepkg/internal/cli"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(cli.Runner{Context: ctx, Version: version}.Run(os.Args[1:]))
}
