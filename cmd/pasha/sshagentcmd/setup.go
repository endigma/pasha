package sshagentcmd

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"charm.land/huh/v2"
	"github.com/rs/zerolog"
	"golang.org/x/crypto/ssh/agent"

	"github.com/endigma/pasha/internal/op"
	"github.com/endigma/pasha/internal/sshagent"
)

// The library hides the options of a list that has no height.
const headerLines, maxOptions = 2, 15

// setup has the answers of the user.
type setup struct {
	token  string
	keys   []string
	socket string
	// targets has the names of the coding agents that use the SSH agent.
	targets []string
	// signingKey is a public key for commits by coding agents, or empty
	// to not change the key.
	signingKey string
}

// askSetup asks for the settings. It checks the token and the keys with
// 1Password before it returns.
func askSetup(ctx context.Context, savedToken, savedSocket, gitConfig, version string, all []target) (setup, error) {
	var answers setup

	client, err := askToken(ctx, &answers, savedToken, version)
	if err != nil {
		return setup{}, err
	}

	refs, err := withTimeout(ctx, client.SSHKeys)
	if err != nil {
		return setup{}, err
	}

	if len(refs) == 0 {
		return setup{}, errors.New("the service account cannot read any SSH key: give it access to a vault that has one")
	}

	if err := askKeys(ctx, &answers, refs); err != nil {
		return setup{}, err
	}

	if answers.socket = savedSocket; answers.socket == "" {
		if answers.socket, err = defaultSocket(); err != nil {
			return setup{}, err
		}
	}

	if err := askSocket(ctx, &answers); err != nil {
		return setup{}, err
	}

	ring, err := withTimeout(ctx, func(ctx context.Context) (agent.ExtendedAgent, error) {
		return sshagent.Load(ctx, client, answers.keys)
	})
	if err != nil {
		return setup{}, err
	}

	if err := askTargets(ctx, &answers, all); err != nil {
		return setup{}, err
	}

	if len(answers.targets) > 0 {
		err = askSigningKey(ctx, &answers, ring, gitConfig)
	}

	return answers, err
}

// askToken asks until 1Password accepts the token.
func askToken(ctx context.Context, answers *setup, saved, version string) (*op.Client, error) {
	description := "1Password shows it when you make the service account. It starts with ops_."
	if saved != "" {
		description = "Leave this empty to keep the saved token."
	}

	for {
		answers.token = ""

		err := run(ctx, huh.NewInput().
			Title("Service account token").
			Description(description).
			EchoMode(huh.EchoModePassword).
			Value(&answers.token).
			Validate(func(token string) error {
				if saved == "" && strings.TrimSpace(token) == "" {
					return errors.New("the token is necessary")
				}

				return nil
			}))
		if err != nil {
			return nil, err
		}

		if answers.token = strings.TrimSpace(answers.token); answers.token == "" {
			answers.token = saved
		}

		log := zerolog.Ctx(ctx)
		log.Info().Msg("connecting to 1Password")

		client, err := withTimeout(ctx, func(ctx context.Context) (*op.Client, error) {
			return op.NewClient(ctx, op.Credentials{Token: answers.token}, version)
		})
		if err == nil || ctx.Err() != nil {
			return client, err
		}

		log.Error().Err(err).Msg("1Password did not accept the token, try again")
	}
}

func askKeys(ctx context.Context, answers *setup, refs []string) error {
	options := make([]huh.Option[string], 0, len(refs))
	for _, ref := range refs {
		options = append(options, huh.NewOption(keyLabel(ref), ref).Selected(len(refs) == 1))
	}

	// The library validates a list before the user selects anything, so we do it
	// here.
	for {
		err := run(ctx, huh.NewMultiSelect[string]().
			Title("SSH keys").
			Description("Press space or x to select, and enter to continue.").
			Options(options...).
			Height(min(len(options), maxOptions)+headerLines).
			Value(&answers.keys))
		if err != nil {
			return err
		}

		if len(answers.keys) > 0 {
			return nil
		}

		zerolog.Ctx(ctx).Error().Msg("select one or more keys")
	}
}

func askSocket(ctx context.Context, answers *setup) error {
	return run(ctx, huh.NewInput().
		Title("Agent socket").
		Value(&answers.socket).
		Validate(func(path string) error {
			if !filepath.IsAbs(path) {
				return errors.New("use an absolute path")
			}

			// Each target has its own rules for these characters.
			if strings.ContainsAny(path, "\"'`\\$%\r\n") {
				return errors.New("use a path without quotes, backslashes, $ and %")
			}

			return nil
		}))
}

// askTargets selects the coding agents that an earlier run set.
func askTargets(ctx context.Context, answers *setup, all []target) error {
	var options []huh.Option[string]

	for _, t := range all {
		set := t.isSet()
		if !t.offer && !set {
			continue
		}

		options = append(options, huh.NewOption(t.name+" ("+t.path+")", t.name))

		if set {
			answers.targets = append(answers.targets, t.name)
		}
	}

	if len(options) == 0 {
		return nil
	}

	return run(ctx, huh.NewMultiSelect[string]().
		Title("Coding agents that use this SSH agent").
		Description("This is optional. It changes only the files in this list, and no global settings.").
		Options(options...).
		Height(len(options)+headerLines).
		Value(&answers.targets))
}

// askSigningKey offers the loaded keys, and selects the one of an earlier run.
func askSigningKey(ctx context.Context, answers *setup, ring agent.Agent, gitConfig string) error {
	keys, err := ring.List()
	if err != nil {
		return err
	}

	old, err := readFile(gitConfig)
	if err != nil {
		return err
	}

	options := []huh.Option[string]{huh.NewOption("Do not change the key", "")}

	for _, key := range keys {
		public := key.Format + " " + base64.StdEncoding.EncodeToString(key.Blob)
		options = append(options, huh.NewOption(keyLabel(key.Comment), public))

		if strings.Contains(old, public) {
			answers.signingKey = public
		}
	}

	return run(ctx, huh.NewSelect[string]().
		Title("Git and jj signing key for these coding agents").
		Description("They use this key when they sign. This does not turn on signing.").
		Options(options...).
		Height(min(len(options), maxOptions)+headerLines).
		Value(&answers.signingKey))
}

func keyLabel(ref string) string {
	return strings.TrimSuffix(strings.TrimPrefix(ref, "op://"), "/private key")
}

func run(ctx context.Context, field huh.Field) error {
	err := huh.NewForm(huh.NewGroup(field)).RunWithContext(ctx)
	if errors.Is(err, huh.ErrUserAborted) {
		return errors.New("stopped, nothing changed")
	}

	return err
}

func withTimeout[T any](ctx context.Context, call func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()

	return call(ctx)
}

func defaultSocket() (string, error) {
	if folder := os.Getenv("XDG_RUNTIME_DIR"); folder != "" {
		return filepath.Join(folder, "pasha.sock"), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find a folder for the socket: %w", err)
	}

	return filepath.Join(home, ".ssh", "pasha.sock"), nil
}

// spec returns the service for the answers.
func (s setup) spec(exe string, store tokenStore, encrypted bool) serviceSpec {
	spec := serviceSpec{
		exe: exe,
		vars: map[string]string{
			"PASHA_SSH_AGENT_SOCK": s.socket,
			"PASHA_SSH_AGENT_KEYS": strings.Join(s.keys, ","),
		},
	}

	if encrypted {
		spec.credential = store.encrypted()
	} else {
		spec.vars["OP_SERVICE_ACCOUNT_TOKEN_FILE"] = store.plain()
	}

	return spec
}
