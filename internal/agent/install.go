package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Installer sets the agent up as a systemd service. The key lives in an
// owner-only environment file, never on the command line or in the unit,
// which anyone on the box can read.
type Installer struct {
	UnitPath, EnvPath string
	Systemctl         func(ctx context.Context, args ...string) error
	// CanReach says whether the service's user can run the binary; nil
	// skips the check.
	CanReach func(binary string) error
}

func NewInstaller() *Installer {
	return &Installer{UnitPath: "/etc/systemd/system/flare-agent.service", EnvPath: "/etc/flare/agent.env",
		Systemctl: systemctl, CanReach: ServiceCanReach}
}

// Install writes the env file and the unit, then enables and starts the
// service. Running it again replaces both and restarts.
func (installer *Installer) Install(ctx context.Context, binary string, values map[string]string) error {
	if installer.CanReach != nil {
		if err := installer.CanReach(binary); err != nil {
			return err
		}
	}
	if err := installable(values); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(installer.EnvPath), 0o755); err != nil {
		return err
	}
	if err := writeOwnerOnly(installer.EnvPath, installer.EnvFile(values)); err != nil {
		return err
	}
	if err := os.WriteFile(installer.UnitPath, []byte(installer.Unit(binary)), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "flare-agent"}, {"restart", "flare-agent"}} {
		if err := installer.Systemctl(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

// Unit runs `<binary> agent run` as a throwaway user that can read /proc
// and /sys but write nothing.
func (installer *Installer) Unit(binary string) string {
	return fmt.Sprintf(`[Unit]
Description=Flare agent: CPU, memory, swap and disk use, sent to Flare
Documentation=https://github.com/verygoodsoftwarellc/flare-cli#host-metrics-agent
After=network-online.target
Wants=network-online.target

[Service]
Type=exec
ExecStart=%s agent run
EnvironmentFile=%s
Restart=always
RestartSec=10
DynamicUser=yes
RuntimeDirectory=flare-agent
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=read-only
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX

[Install]
WantedBy=multi-user.target
`, strconv.Quote(binary), installer.EnvPath)
}

// ServiceCanReach checks the binary and every directory above it are open
// to others, since the service runs as an unprivileged throwaway user. It's
// checked before a working install is replaced.
func ServiceCanReach(binary string) error {
	// The unit's PrivateTmp gives the service its own empty /tmp.
	for _, private := range []string{"/tmp/", "/var/tmp/"} {
		if strings.HasPrefix(binary, private) {
			return fmt.Errorf("the service can't see %s (it gets its own /tmp): copy flare-cli to /usr/local/bin and run install from there", binary)
		}
	}
	for path := binary; ; path = filepath.Dir(path) {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o001 == 0 {
			return fmt.Errorf("the service's user can't reach %s (%s isn't open to others): copy flare-cli to /usr/local/bin and run install from there", binary, path)
		}
		if path == filepath.Dir(path) {
			return nil
		}
	}
}

// Each setting has to be one line systemd reads as written: line breaks
// start another variable, backslashes are escapes, and a leading quote
// starts quoting.
func installable(values map[string]string) error {
	for name, value := range values {
		if strings.ContainsAny(value, "\n\r\\") || strings.HasPrefix(strings.TrimLeft(value, " \t"), "\"") || strings.HasPrefix(strings.TrimLeft(value, " \t"), "'") {
			return errors.New(name + " can't contain a line break or backslash, or start with a quote")
		}
	}
	return nil
}

// EnvFile is what `agent run` reads, one VAR=value per line, blanks left out.
func (installer *Installer) EnvFile(values map[string]string) string {
	names := make([]string, 0, len(values))
	for name, value := range values {
		if value != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var lines strings.Builder
	for _, name := range names {
		fmt.Fprintf(&lines, "%s=%s\n", name, values[name])
	}
	return lines.String()
}

// A temp file made 0600 and renamed into place, so the key is never in a
// file anyone else can read, even for a moment, and a crash can't leave
// half of one.
func writeOwnerOnly(path, content string) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".agent.env-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.WriteString(content); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

func systemctl(ctx context.Context, args ...string) error {
	if output, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return nil
}
