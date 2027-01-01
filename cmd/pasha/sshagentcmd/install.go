package sshagentcmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kardianos/service"
	"github.com/mattn/go-isatty"
	"github.com/rs/zerolog"
	"github.com/urfave/cli/v3"
)

func installCommand(version string) *cli.Command {
	return &cli.Command{
		Name:  "install",
		Usage: "set up the agent as a service of the current user",
		Description: "The command asks for the service account token, the SSH keys and the socket. Then it makes\n" +
			"a systemd or launchd service, and starts it now and at each login. It can also make\n" +
			"Claude Code and Codex use the agent. Run it again to change the settings.",
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := noArguments(c); err != nil {
				return err
			}

			if !isatty.IsTerminal(os.Stdin.Fd()) {
				return errors.New("install asks questions: run it in a terminal")
			}

			exe, err := os.Executable()
			if err != nil {
				return err
			}

			// "go run" keeps the program in the build cache, which Go cleans.
			if strings.Contains(exe, "go-build") {
				return errors.New("install needs a program that stays on the disk: run \"go install ./cmd/pasha\" first")
			}

			exe, err = stableProgram(exe)
			if err != nil {
				return fmt.Errorf("find the path of the program: %w", err)
			}

			return install(ctx, exe, version)
		},
	}
}

func install(ctx context.Context, exe, version string) error {
	log := zerolog.Ctx(ctx)

	store, err := newTokenStore()
	if err != nil {
		return err
	}

	saved, err := store.load(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("cannot read the saved token")
	}

	oldSocket, err := store.loadSocket()
	if err != nil {
		return fmt.Errorf("read the saved socket path: %w", err)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	all := targets(home, store.gitConfig())

	answers, err := askSetup(ctx, saved, oldSocket, store.gitConfig(), version, all)
	if err != nil {
		return err
	}

	old, err := newService(serviceSpec{})
	if err != nil {
		return err
	}

	if err := removeService(old); err != nil && !errors.Is(err, service.ErrNotInstalled) {
		return err
	}

	if isListening(ctx, answers.socket) {
		return fmt.Errorf("a different agent uses %s: stop it, and run install again", answers.socket)
	}

	encrypted, err := store.save(ctx, answers.token)
	if err != nil {
		return fmt.Errorf("save the token: %w", err)
	}

	if !encrypted {
		log.Warn().Str("file", store.plain()).Msg("systemd cannot encrypt the token here, so it is in a file that only you can read")
	}

	targetsErr := applyTargets(ctx, all, store.gitConfig(), jjFile(home), answers)

	if err := store.saveSocket(answers.socket); err != nil {
		return fmt.Errorf("save the socket path: %w", err)
	}

	svc, err := newService(answers.spec(exe, store, encrypted))
	if err != nil {
		return err
	}

	if err := svc.Install(); err != nil {
		return fmt.Errorf("install the service: %w", err)
	}

	if err := svc.Start(); err != nil {
		return fmt.Errorf("start the service: %w", err)
	}

	if err := waitForAgent(ctx, answers.socket); err != nil {
		return err
	}

	log.Info().Str("program", exe).Str("SSH_AUTH_SOCK", answers.socket).Msg("the agent runs")

	return targetsErr
}

// applyTargets changes the files of the selected coding agents, and removes our
// changes from the others. An error in one file does not stop the others.
func applyTargets(ctx context.Context, all []target, gitConfig, jjConfig string, answers setup) error {
	errs := make([]error, 0, len(all)+1)

	// The Git settings are first, so that no variable names a missing file.
	if len(answers.targets) > 0 {
		if _, err := replaceFile(gitConfig, gitSettings(answers)); err != nil {
			return err
		}

		jj := ""
		if answers.signingKey != "" && isFolder(filepath.Dir(filepath.Dir(jjConfig))) {
			jj = jjSettings(answers, gitConfig)
		}

		errs = append(errs, replaceJJ(jjConfig, jj))
	}

	for _, t := range all {
		use := slices.Contains(answers.targets, t.name)

		changed, err := t.edit(func(content string) (string, error) {
			if !use {
				return content, nil
			}

			return t.set(content, agentVariables(answers.socket, gitConfig))
		})
		errs = append(errs, err)

		if changed && err == nil {
			zerolog.Ctx(ctx).Info().Str("file", t.path).Bool("uses_agent", use).Msg("changed the settings of " + t.name)
		}
	}

	if err := errors.Join(errs...); err != nil || len(answers.targets) > 0 {
		return err
	}

	_, err := replaceFile(gitConfig, "")

	return errors.Join(err, replaceJJ(jjConfig, ""))
}

func uninstallCommand() *cli.Command {
	return &cli.Command{
		Name:  "uninstall",
		Usage: "remove the service, its saved token, and the settings that install added",
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := noArguments(c); err != nil {
				return err
			}

			svc, err := newService(serviceSpec{})
			if err != nil {
				return err
			}

			serviceErr := removeService(svc)
			if serviceErr != nil && !errors.Is(serviceErr, service.ErrNotInstalled) {
				return serviceErr
			}

			store, err := newTokenStore()
			if err != nil {
				return err
			}

			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}

			if err := applyTargets(ctx, targets(home, store.gitConfig()), store.gitConfig(), jjFile(home), setup{}); err != nil {
				return err
			}

			// A failed install can leave a token without a service.
			if err := store.remove(); err != nil {
				return fmt.Errorf("remove the token: %w", err)
			}

			if serviceErr != nil {
				return serviceErr
			}

			zerolog.Ctx(ctx).Info().Msg("removed the service and its token")

			return nil
		},
	}
}

// waitForAgent returns when the agent accepts clients, which is after it loaded
// its keys.
func waitForAgent(ctx context.Context, socket string) error {
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()

	for !isListening(ctx, socket) {
		select {
		case <-ctx.Done():
			return fmt.Errorf("the service does not answer on %s: read its log, as the README explains", socket)
		case <-time.After(200 * time.Millisecond):
		}
	}

	return nil
}

func isListening(ctx context.Context, socket string) bool {
	var d net.Dialer

	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return false
	}

	_ = conn.Close()

	return true
}
