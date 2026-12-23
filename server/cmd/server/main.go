package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"stone-links/server/internal/app"
	"stone-links/server/internal/assembly"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cmd := "serve"
	if len(os.Args) > 2 {
		fmt.Fprintln(os.Stderr, "unexpected arguments")
		os.Exit(2)
	}
	if len(os.Args) == 2 {
		cmd = os.Args[1]
	}
	if err := app.RunWith(ctx, cmd, assembly.Selected()); err != nil {
		fmt.Fprintln(os.Stderr, "stone-links:", err)
		os.Exit(1)
	}
}
