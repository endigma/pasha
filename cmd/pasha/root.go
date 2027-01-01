package main

import (
	"context"
	"fmt"
	"os"

	"github.com/caarlos0/env/v11"
	"github.com/rs/zerolog"
	"github.com/urfave/cli/v3"

	"github.com/endigma/pasha/cmd/pasha/sshagentcmd"
)

const logLevelFlag = "log-level"

func newCommand() *cli.Command {
	return &cli.Command{
		Name:    "pasha",
		Usage:   "small tools for machines that get their secrets from 1Password",
		Version: version,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: logLevelFlag, Usage: "`LEVEL` of the logs: trace, debug, info, warn or error (default: info) [$PASHA_LOG_LEVEL]"},
		},
		Before: configureLogger,
		Action: func(_ context.Context, c *cli.Command) error {
			if c.Args().Present() {
				return fmt.Errorf("unknown command %q", c.Args().First())
			}

			return cli.ShowRootCommandHelp(c)
		},
		Commands: []*cli.Command{
			sshagentcmd.New(version),
		},
	}
}

// config has the settings that all commands use.
type config struct {
	LogLevel zerolog.Level `env:"PASHA_LOG_LEVEL,notEmpty" envDefault:"info"`
}

// configureLogger sets the log level. The flag has priority over the variable.
func configureLogger(ctx context.Context, c *cli.Command) (context.Context, error) {
	vars := env.ToMap(os.Environ())
	if c.IsSet(logLevelFlag) {
		vars["PASHA_LOG_LEVEL"] = c.String(logLevelFlag)
	}

	cfg, err := env.ParseAsWithOptions[config](env.Options{Environment: vars})
	if err != nil {
		return ctx, err
	}

	return zerolog.Ctx(ctx).Level(cfg.LogLevel).WithContext(ctx), nil
}
