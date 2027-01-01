# pasha

Small tools for machines that get their secrets from 1Password.

## Install

Each release has archives for Linux and macOS, and a signed `packslip.sigstore.json` that describes them. [Packslip](https://packslip.dev) verifies the release and installs it:

```sh
packslip install github.com/endigma/pasha
```

mise can install the same signed release:

```sh
mise use -g packslip:endigma/pasha
```

You can also build from source:

```sh
go install github.com/endigma/pasha/cmd/pasha@latest
```

## Settings

Settings come from environment variables. `pasha` writes logs to stderr: text on a terminal, and JSON lines for all other outputs.

| Variable | Default | Use |
| --- | --- | --- |
| `PASHA_LOG_LEVEL` | `info` | `trace`, `debug`, `info`, `warn` or `error`. The `--log-level` flag has priority |

## pasha ssh-agent

This command serves SSH keys from 1Password on a Unix socket. Clients can list the keys and sign with them, but cannot change them.

A [service account](https://www.1password.dev/service-accounts) reads the keys. Give it read access to a vault that has only the keys that the agent needs. It cannot read your built-in Private vault.

### Set up the service

```sh
pasha ssh-agent install
```

This command asks for the service account token, shows the SSH keys that the account can read, and asks for the socket path. It checks the answers with 1Password. Then it makes a systemd or launchd service for your user, and starts it now and at each login. Use an installed program, not `go run`.

On Linux, `systemd-creds` encrypts the token, and only this machine can decrypt it. This needs systemd 256 or later. On other systems, the token is in a file that only your user can read. Both are in the `pasha` folder of your configuration folder. Programs that run as your user can still get the token.

The service uses a path of the program that stays the same after an upgrade, when there is one. With mise, that is the `latest` folder. Restart the service to use a new version.

Run `install` again to change the settings. Leave the token empty to keep the saved one. `pasha ssh-agent uninstall` removes the service and the token.

### Use it in coding agents

`install` does not change your SSH, Git or shell configuration. It offers to set up Claude Code and Codex, which can then use the keys without you:

- `SSH_AUTH_SOCK` has the socket.
- Git uses the socket for SSH, also when your SSH configuration has an `IdentityAgent`. jj runs Git for its remotes, so this applies to jj too.
- If you select a signing key, Git and jj sign with that key and `ssh-keygen`. This does not turn on signing: `commit.gpgsign` and `signing.behavior` do not change. Add the public key to GitHub as a signing key.

These are all the files that `install` changes for this:

| File | Content |
| --- | --- |
| `gitconfig`, next to the saved token | The Git settings. Only `pasha` uses this file |
| `~/.config/jj/conf.d/zz-pasha.toml` | The jj signing settings, with a condition that is true only in these coding agents. Only if you use jj and select a key |
| `~/.claude/settings.json` | `SSH_AUTH_SOCK` and three `GIT_CONFIG` variables that include the `gitconfig` file |
| `~/.codex/config.toml` | The same variables, in `shell_environment_policy.set` |

To remove them, run `install` again and clear the selection, or run `uninstall`.

If your SSH configuration has an `IdentityAgent`, a direct `ssh` command uses that one. Use `ssh -o IdentityAgent=SSH_AUTH_SOCK` to use this agent.

The sandboxes of Claude Code and Codex can still block the socket or the network. If a command fails there, run it outside the sandbox. The agent does not ask before it signs, so each program that can connect to the socket can use all the keys.

### Use it in all programs

`install` never changes your SSH or shell configuration. To use the agent outside the coding agents too, change them yourself. These examples use the default socket on Linux. On macOS, the default is `~/.ssh/pasha.sock`.

For `ssh`, and for Git over SSH, add this to `~/.ssh/config`. `ssh` replaces `%i` with your user ID:

```
Host *
  IdentityAgent /run/user/%i/pasha.sock
```

SSH uses the first value that it finds. Put this after the hosts that have their own `IdentityAgent`, and before any other `Host *` that has one. To use the agent for one host only, write its name in place of `*`.

For `ssh-add`, and for programs that sign with `ssh-keygen`, set the variable in your shell:

```sh
# bash and zsh
export SSH_AUTH_SOCK="$XDG_RUNTIME_DIR/pasha.sock"

# fish
set -gx SSH_AUTH_SOCK "$XDG_RUNTIME_DIR/pasha.sock"
```

`uninstall` does not remove these changes.

### Control the service

With systemd, use these commands:

```sh
systemctl --user reload pasha-ssh-agent   # read the keys again
systemctl --user restart pasha-ssh-agent
journalctl --user -u pasha-ssh-agent
```

On macOS, the logs are in `~/Library/Logs`. Send `SIGUSR1` to read the keys again.

### Run it without the service

`pasha ssh-agent` has no flags or arguments for its settings:

| Variable | Use |
| --- | --- |
| `PASHA_SSH_AGENT_SOCK` | Path of the agent socket. Required |
| `PASHA_SSH_AGENT_KEYS` | References of the keys, with commas between them. Required |
| `OP_SERVICE_ACCOUNT_TOKEN` | 1Password service account token |
| `OP_SERVICE_ACCOUNT_TOKEN_FILE` | Path of a file with the token, used when no token is set |

The command reads the keys at the start and holds them in memory. Send `SIGUSR1` to read them again. If that fails, the agent keeps the keys that it has.

Put the token in a file that only your user can read, with mode 0600. On a desktop, you can also [keep the token in 1Password](#desktop-keep-the-token-in-1password).

```sh
export OP_SERVICE_ACCOUNT_TOKEN_FILE="$HOME/.config/pasha/op-token"
export PASHA_SSH_AGENT_SOCK="$XDG_RUNTIME_DIR/pasha.sock"
export PASHA_SSH_AGENT_KEYS="op://Agent/GitHub/private key,op://Agent/Work/private key"
pasha ssh-agent
```

In a different terminal, list the keys:

```sh
SSH_AUTH_SOCK="$XDG_RUNTIME_DIR/pasha.sock" ssh-add -l
```

### Desktop: keep the token in 1Password

With the 1Password app and its CLI, `op`, the token does not have to be on your disk. 1Password asks for approval at the start. After that, the agent does not need the app, also when 1Password locks.

1. In the 1Password app, turn on **Settings > Developer > Integrate with 1Password CLI**.
2. Save the token in your Private vault. Do not save it in the vault that the service account reads, because all users of that vault would get the token.
3. Get the token with `op read` when you start the agent:

   ```sh
   # bash and zsh
   OP_SERVICE_ACCOUNT_TOKEN="$(op read 'op://Private/pasha token/credential')" pasha ssh-agent

   # fish
   OP_SERVICE_ACCOUNT_TOKEN=(op read "op://Private/pasha token/credential") pasha ssh-agent
   ```

Do not use `op run`. It stays as the parent process, so the agent does not get the signals that you send to the service.

### System service

`install` makes only user services. For a server, write a systemd unit and give the token as a credential. systemd replaces `%d` with the credentials folder:

```ini
[Service]
LoadCredential=op-token:/etc/pasha/op-token
Environment=OP_SERVICE_ACCOUNT_TOKEN_FILE=%d/op-token
```

## Development

Run `mise run ci` to do all checks. Run `mise run snapshot` to build the release archives in `dist`. To add a command, add a package in `cmd/pasha`, such as `cmd/pasha/sshagentcmd`, and add it to `cmd/pasha/root.go`. Put its logic in a package in `internal`.

## License

[MIT](LICENSE)
