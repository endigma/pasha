// Command pasha is a set of small tools for machines that get their secrets
// from 1Password.
package main

import (
	"context"
	stdlog "log"
	"os"
	"os/signal"
	"syscall"

	"github.com/mattn/go-isatty"
)

// version is set by GoReleaser.
var version = "dev"

func main() {
	log := newLogger(os.Stderr, isatty.IsTerminal(os.Stderr.Fd()))

	// The SSH agent library writes refused requests to the standard logger.
	stdlog.SetFlags(0)
	stdlog.SetOutput(log)

	ctx, stop := signal.NotifyContext(log.WithContext(context.Background()), os.Interrupt, syscall.SIGTERM)
	// A second signal stops the process immediately.
	context.AfterFunc(ctx, stop)

	err := newCommand().Run(ctx, os.Args)

	stop()

	if err != nil {
		log.Error().Err(err).Msg("pasha failed")
		os.Exit(1)
	}
}
