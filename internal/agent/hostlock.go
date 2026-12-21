package agent

import (
	"crypto/sha256"
	"encoding/hex"
)

// HostLockDir is the systemd unit's RuntimeDirectory: outside the unit's
// private /tmp, so apps on this machine can see it.
const HostLockDir = "/run/flare-agent"

// HostLockName is the file the agent holds while it runs, named as the flare
// gem names its own host lock (a digest of the key and where metrics go).
// An app on this machine reporting to the same place finds it held and stops
// sending host metrics, so the box shows once, under the agent's name. An
// app in a container has its own /run and keeps reporting the container.
func HostLockName(destination Destination) string {
	sum := sha256.Sum256([]byte(destination.Key + "\x00" + destination.Project + "/" + destination.Environment))
	return "flare-system-metrics-" + hex.EncodeToString(sum[:])[:16] + ".lock"
}
