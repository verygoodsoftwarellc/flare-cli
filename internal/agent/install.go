package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Installer sets the agent up as a systemd service. The key lives in an
// owner-only environment file, never on the command line or in the unit,
// which anyone on the box can read.
type Installer struct {
	UnitPath, EnvPath string
	Systemctl         func(ctx context.Context, args ...string) error
}

func NewInstaller() *Installer {
	return &Installer{UnitPath: "/etc/systemd/system/flare-agent.service", EnvPath: "/etc/flare/agent.env", Systemctl: systemctl}
}

// Install writes the env file and the unit, then enables and starts the
// service. Running it again replaces both and restarts.
func (installer *Installer) Install(ctx context.Context, binary string, values map[string]string) error {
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

// Uninstall stops the service and removes both files. Anything already gone
// is fine.
func (installer *Installer) Uninstall(ctx context.Context) error {
	installer.Systemctl(ctx, "disable", "--now", "flare-agent")
	for _, path := range []string{installer.UnitPath, installer.EnvPath} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return installer.Systemctl(ctx, "daemon-reload")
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
ExecStart=%s agent run
EnvironmentFile=%s
Restart=always
RestartSec=10
DynamicUser=yes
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
`, binary, installer.EnvPath)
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
