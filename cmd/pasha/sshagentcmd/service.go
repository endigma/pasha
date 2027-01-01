package sshagentcmd

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/kardianos/service"
)

const serviceName = "pasha-ssh-agent"

// serviceSpec is what the service runs. Only the install command needs it.
type serviceSpec struct {
	exe  string
	vars map[string]string
	// credential is the path of an encrypted token for systemd, or empty.
	credential string
}

// systemdUnit returns the template of the unit. The template of the library uses
// multi-user.target, which a systemd user session does not have, and does not
// quote variables with spaces.
func (s serviceSpec) systemdUnit() string {
	// The library reads {{ as the start of a template action.
	escape := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `{`, `\x7b`, "\n", `\n`)

	var settings strings.Builder

	if s.credential != "" {
		// systemd decrypts the file, and replaces %d with the folder of the result.
		fmt.Fprintf(&settings, "LoadCredentialEncrypted=%s:%s\n", credentialName, strings.ReplaceAll(s.credential, "%", "%%"))
		fmt.Fprintf(&settings, "Environment=OP_SERVICE_ACCOUNT_TOKEN_FILE=%%d/%s\n", credentialName)
	}

	for _, name := range slices.Sorted(maps.Keys(s.vars)) {
		fmt.Fprintf(&settings, "Environment=\"%s=%s\"\n", name, escape.Replace(s.vars[name]))
	}

	return `[Unit]
Description={{Description}}

[Service]
ExecStart={{Path | cmdEscape}}{{range Arguments}} {{. | cmd}}{{end}}
ExecReload=/bin/kill -USR1 $MAINPID
Restart=on-failure
RestartSec=30
` + settings.String() + `
[Install]
WantedBy=default.target
`
}

func newService(spec serviceSpec) (service.Service, error) {
	options := service.KeyValue{
		"UserService":   true,
		"SystemdScript": spec.systemdUnit(),
		"RunAtLoad":     true,
		"KeepAlive":     true,
	}

	if runtime.GOOS == "darwin" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}

		options["LogDirectory"] = filepath.Join(home, "Library", "Logs")
	}

	return service.New(nil, &service.Config{
		Name:        serviceName,
		Description: "SSH agent with keys from 1Password",
		Executable:  spec.exe,
		Arguments:   []string{"ssh-agent"},
		EnvVars:     spec.vars,
		Option:      options,
	})
}

// serviceFile returns the path that the library uses for a user service.
func serviceFile() (string, error) {
	home, err := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "LaunchAgents", serviceName+".plist"), err
	}

	return filepath.Join(home, ".config", "systemd", "user", serviceName+".service"), err
}

// removeService looks for the file, because systemd can remember the failure of
// a service that is not installed. The status of the library is wrong then.
func removeService(svc service.Service) error {
	path, err := serviceFile()
	if err != nil {
		return err
	}

	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return service.ErrNotInstalled
	}

	// The service can be stopped already.
	_ = svc.Stop()

	if err := svc.Uninstall(); err != nil {
		return fmt.Errorf("remove the service: %w", err)
	}

	return nil
}
