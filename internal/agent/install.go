package agent

import (
	"fmt"
	"sort"
	"strings"
)

// The systemd files `agent install` writes. The key lives in an owner-only
// environment file, never on the command line or in the unit, which anyone
// on the box can read.
const (
	UnitPath = "/etc/systemd/system/flare-agent.service"
	EnvPath  = "/etc/flare/agent.env"
)

// Unit runs `<binary> agent run` as a throwaway user that can read /proc
// and /sys but write nothing.
func Unit(binary string) string {
	return fmt.Sprintf(`[Unit]
Description=Flare agent: CPU, memory, swap and disk use, sent to Flare
Documentation=https://flare.am/docs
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
`, binary, EnvPath)
}

// EnvFile holds what `agent run` reads, one VAR=value per line.
func EnvFile(values map[string]string) string {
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
