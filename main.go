package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/orianna-ai/build-cache/cmd"
)

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		panic(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := cmd.NewCommand(home).ExecuteContext(ctx); err != nil {
		os.Exit(1)
	}
}
