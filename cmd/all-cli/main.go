package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/oldwinter/all-cli/internal/cli"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := cli.Execute(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Getenv); err != nil {
		return 1
	}
	return 0
}
