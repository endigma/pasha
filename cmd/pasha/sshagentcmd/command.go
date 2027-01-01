// Package sshagentcmd has the ssh-agent command.
package sshagentcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/urfave/cli/v3"
	"golang.org/x/crypto/ssh/agent"

	"github.com/endigma/pasha/internal/op"
	"github.com/endigma/pasha/internal/sshagent"
)

const loadTimeout = 30 * time.Second

type config struct {
	Socket string   `env:"PASHA_SSH_AGENT_SOCK,required,notEmpty"`
	Keys   []string `env:"PASHA_SSH_AGENT_KEYS,required,notEmpty"`

	op.Credentials
}

// references returns the keys without spaces around them and without empty items.
func (c config) references() ([]string, error) {
	var refs []string

	for _, ref := range c.Keys {
		if ref = strings.TrimSpace(ref); ref != "" {
			refs = append(refs, ref)
		}
	}

	if len(refs) == 0 {
		return nil, errors.New("PASHA_SSH_AGENT_KEYS has no key references, such as \"op://vault/item/private key\"")
	}

	return refs, nil
}

// variable describes an environment variable of the command.
type variable struct {
	name  string
	usage string
}

var variables = []variable{
	{name: "PASHA_SSH_AGENT_SOCK", usage: "path of the agent socket (required)"},
	{name: "PASHA_SSH_AGENT_KEYS", usage: "key references, with commas between them (required)"},
	{name: "OP_SERVICE_ACCOUNT_TOKEN", usage: "service account token"},
	{name: "OP_SERVICE_ACCOUNT_TOKEN_FILE", usage: "path of a file with the token, used when no token is set"},
}

// variablesHelp lists the variables for a help text.
func variablesHelp() string {
	var out strings.Builder

	out.WriteString("Settings come from environment variables:\n")

	for _, v := range variables {
		fmt.Fprintf(&out, "\n%-30s %s", v.name, v.usage)
	}

	return out.String()
}

// noArguments refuses arguments, such as a command with a spelling error.
func noArguments(c *cli.Command) error {
	if c.Args().Present() {
		return fmt.Errorf("unexpected argument %q: %s takes its settings from environment variables", c.Args().First(), c.Name)
	}

	return nil
}

// New returns the ssh-agent command. 1Password gets the version for its logs.
func New(version string) *cli.Command {
	return &cli.Command{
		Name:  "ssh-agent",
		Usage: "serve SSH keys from 1Password on a read-only agent socket",
		Description: "A reference selects a private key, such as \"op://vault/item/private key\".\n" +
			"The command reads the keys at the start and holds them in memory.\n" +
			"Send SIGUSR1 to read them again.\n\n" + variablesHelp(),
		Commands: []*cli.Command{
			installCommand(version),
			uninstallCommand(),
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := noArguments(c); err != nil {
				return err
			}

			cfg, err := env.ParseAs[config]()
			if err != nil {
				return err
			}

			refs, err := cfg.references()
			if err != nil {
				return err
			}

			// SIGHUP is not the reload signal, because a terminal sends it when it
			// closes. The agent must stop then.
			reload := make(chan os.Signal, 1)

			signal.Notify(reload, syscall.SIGUSR1)
			defer signal.Stop(reload)

			load := func(ctx context.Context) (agent.ExtendedAgent, error) {
				return loadKeys(ctx, cfg.Credentials, version, refs)
			}

			return sshagent.ListenAndServe(ctx, cfg.Socket, load, reload)
		},
	}
}

func loadKeys(ctx context.Context, creds op.Credentials, version string, refs []string) (agent.ExtendedAgent, error) {
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()

	client, err := op.NewClient(ctx, creds, version)
	if err != nil {
		return nil, err
	}

	return sshagent.Load(ctx, client, refs)
}
