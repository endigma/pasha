package sshagentcmd

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// target is the configuration file of a coding agent. install changes only the
// commands that the coding agent runs, and not the other programs of the user.
type target struct {
	name string
	path string
	// offer is true when the user has the program.
	offer bool
	// set adds the variables to content that unset returned.
	set func(content string, vars []envVar) (string, error)
	// unset removes what set added, and nothing else.
	unset func(content string) (string, error)
}

type envVar struct{ name, value string }

// agentVariables returns the variables for a coding agent. Git reads the file
// gitConfig after all other files, so its values have priority.
func agentVariables(socket, gitConfig string) []envVar {
	return []envVar{
		{"SSH_AUTH_SOCK", socket},
		{"GIT_CONFIG_COUNT", "1"},
		{"GIT_CONFIG_KEY_0", "include.path"},
		{"GIT_CONFIG_VALUE_0", gitConfig},
	}
}

// gitSettings returns the content of the Git configuration for coding agents.
// An IdentityAgent in the SSH configuration has priority over SSH_AUTH_SOCK, so
// Git must give the socket to ssh. It does not turn on signing.
func gitSettings(s setup) string {
	text := fmt.Sprintf("[core]\n\tsshCommand = \"ssh -o 'IdentityAgent=\\\"%s\\\"'\"\n", s.socket)

	if s.signingKey != "" {
		text += "[gpg]\n\tformat = ssh\n[gpg \"ssh\"]\n\tprogram = ssh-keygen\n" +
			fmt.Sprintf("[user]\n\tsigningkey = \"key::%s\"\n", s.signingKey)
	}

	return text
}

// jjFile returns the path of our jj configuration. jj reads all files in this
// folder in the order of their names, and the last value has priority. So our
// name must sort after the names that users choose. The condition in our file
// limits it to the coding agents.
func jjFile(home string) string {
	config := cmp.Or(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config"))

	return filepath.Join(config, "jj", "conf.d", "zz-pasha.toml")
}

const jjHeader = "# Added by pasha ssh-agent install, only for coding agents\n"

// jjSettings matches the variable that only our coding agents have. It does not
// turn on signing. jj runs Git for a remote, so Git gives the socket to ssh.
func jjSettings(s setup, gitConfig string) string {
	return fmt.Sprintf(jjHeader+"--when.environments = [\"GIT_CONFIG_VALUE_0=%s\"]\n\n"+
		"[signing]\nbackend = \"ssh\"\nkey = \"%s\"\nbackends.ssh.program = \"ssh-keygen\"\n", gitConfig, s.signingKey)
}

var jjOwn = regexp.MustCompile(`^(` + jjHeader + `--when\.environments = .*\n\n\[signing\]\nbackend = .*\nkey = .*\nbackends\.ssh\.program = .*\n)?$`)

// replaceJJ fails when the file has other settings, because "jj config set" can
// write to it.
func replaceJJ(path, content string) error {
	old, err := readFile(path)
	if err != nil {
		return err
	}

	if !jjOwn.MatchString(old) {
		return fmt.Errorf("%s has settings that install did not add: move them to a different file", path)
	}

	_, err = replaceFile(path, content)

	return err
}

// targets returns the coding agents that install can change. gitConfig is the
// path of our Git configuration.
func targets(home, gitConfig string) []target {
	return []target{
		claudeTarget(cmp.Or(os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude")), gitConfig),
		codexTarget(cmp.Or(os.Getenv("CODEX_HOME"), filepath.Join(home, ".codex"))),
	}
}

func claudeTarget(folder, gitConfig string) target {
	const env = "env"

	return target{
		name:  "Claude Code",
		path:  filepath.Join(folder, "settings.json"),
		offer: isFolder(folder),
		set: func(content string, vars []envVar) (string, error) {
			if strings.TrimSpace(content) == "" {
				content = "{}"
			}

			if !gjson.Valid(content) || !gjson.Parse(content).IsObject() {
				return "", errors.New("the file is not a JSON object")
			}

			for _, v := range vars {
				name := env + "." + v.name
				if gjson.Get(content, name).Exists() {
					return "", fmt.Errorf("%s has a value already: remove it first", name)
				}

				var err error
				if content, err = sjson.Set(content, name, v.value); err != nil {
					return "", err
				}
			}

			return indent(content)
		},
		// JSON has no comments for a marker, so the path of our file shows that
		// the variables are ours.
		unset: func(content string) (string, error) {
			if !gjson.Valid(content) || gjson.Get(content, env+".GIT_CONFIG_VALUE_0").String() != gitConfig {
				return content, nil
			}

			for _, v := range agentVariables("", "") {
				var err error
				if content, err = sjson.Delete(content, env+"."+v.name); err != nil {
					return "", err
				}
			}

			if len(gjson.Get(content, env).Map()) == 0 {
				var err error
				if content, err = sjson.Delete(content, env); err != nil {
					return "", err
				}
			}

			return indent(content)
		},
	}
}

// codexMarker is the line before the table that install adds.
const codexMarker = "# Added by pasha ssh-agent install\n"

// codexTable matches our table. There is no end marker, because Codex can add
// text before it, and we would remove that text too.
var codexTable = regexp.MustCompile(`(?m)^` + codexMarker + `\[shell_environment_policy\.set\]\n(?:(?:SSH_AUTH_SOCK|GIT_CONFIG_\w+) = "[^"\n]*"\n)+`)

func codexTarget(folder string) target {
	return target{
		name:  "Codex",
		path:  filepath.Join(folder, "config.toml"),
		offer: isFolder(folder),
		set: func(content string, vars []envVar) (string, error) {
			if content != "" && !strings.HasSuffix(content, "\n") {
				content += "\n"
			}

			var table strings.Builder
			for _, v := range vars {
				fmt.Fprintf(&table, "%s = \"%s\"\n", v.name, v.value)
			}

			content += codexMarker + "[shell_environment_policy.set]\n" + table.String()

			// A table that the user made already is a duplicate, which is an error.
			if err := toml.Unmarshal([]byte(content), &map[string]any{}); err != nil {
				return "", fmt.Errorf("cannot add the table shell_environment_policy.set: %w", err)
			}

			return content, nil
		},
		unset: func(content string) (string, error) {
			at := codexTable.FindStringIndex(content)
			if at == nil {
				if strings.Contains(content, codexMarker) {
					return "", errors.New("the table that install added is different now: remove it by hand")
				}

				return content, nil
			}

			// Without our header, more keys would go into the table before it.
			for line := range strings.Lines(content[at[1]:]) {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}

				if !strings.HasPrefix(line, "[") {
					return "", errors.New("the table that install added has more keys now: remove it by hand")
				}

				break
			}

			return content[:at[0]] + content[at[1]:], nil
		},
	}
}

// isSet tells if install changed the file before.
func (t target) isSet() bool {
	content, err := readFile(t.path)
	if err != nil {
		return false
	}

	without, err := t.unset(content)

	return err == nil && without != content
}

// edit removes the old text from the file and then calls add.
func (t target) edit(add func(content string) (string, error)) (bool, error) {
	content, err := readFile(t.path)
	if err != nil {
		return false, err
	}

	content, err = t.unset(content)
	if err == nil {
		content, err = add(content)
	}

	if err != nil {
		return false, fmt.Errorf("%s: %w", t.path, err)
	}

	return replaceFile(t.path, content)
}

// readFile returns an empty string for a file that does not exist.
func readFile(path string) (string, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}

	return string(content), err
}

// replaceFile writes a file in one step, and returns false when it has the
// content already. It keeps the mode, and a symbolic link. It removes a file
// that becomes empty.
func replaceFile(path, content string) (bool, error) {
	old, err := readFile(path)
	if err != nil || old == content {
		return false, err
	}

	target, mode := path, fs.FileMode(0o600)

	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		target = resolved
	}

	if info, err := os.Stat(target); err == nil {
		mode = info.Mode().Perm()
	}

	if content == "" && target == path {
		return true, os.Remove(path)
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return false, err
	}

	file, err := os.CreateTemp(filepath.Dir(target), ".pasha-*")
	if err != nil {
		return false, err
	}

	defer func() { _ = os.Remove(file.Name()) }()

	_, err = file.WriteString(content)
	if err := errors.Join(err, file.Chmod(mode), file.Close()); err != nil {
		return false, err
	}

	return true, os.Rename(file.Name(), target)
}

func indent(content string) (string, error) {
	var out bytes.Buffer

	err := json.Indent(&out, []byte(strings.TrimSpace(content)), "", "  ")

	return out.String() + "\n", err
}

func isFolder(path string) bool {
	info, err := os.Stat(path) //nolint:gosec // The user gives the path of their own folder.

	return err == nil && info.IsDir()
}
