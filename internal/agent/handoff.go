package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// HandoffDir is the systemd unit's RuntimeDirectory: outside the unit's
// private /tmp, and writable only by the agent and root.
const HandoffDir = "/run/flare-agent"

// HandoffName is the file the agent rewrites after each minute it delivers,
// named as the flare gem names its own host lock: a digest of the key and of
// the project and environment as Flare stores them. An app on this machine
// reporting to the same place finds it fresh and leaves host metrics to the
// agent, so the box shows once, under the agent's name. An app in a
// container has its own /run and keeps reporting the container.
func HandoffName(destination Destination) string {
	sum := sha256.Sum256([]byte(destination.Key + "\x00" + normalizeKey(destination.Project) + "/" + normalizeKey(destination.Environment)))
	return "flare-system-metrics-" + hex.EncodeToString(sum[:])[:16] + ".json"
}

var (
	keyInvalid = regexp.MustCompile(`[^a-z0-9_-]`)
	keyDashes  = regexp.MustCompile(`-+`)
)

// normalizeKey is Flare's normalization of project and environment keys, so
// the gem's acme/shop (from Acme::Shop) and an agent's acme-shop match.
func normalizeKey(key string) string {
	key = strings.ToLower(strings.Trim(key, "\t\n\v\f\r \x00"))
	return strings.TrimSuffix(keyDashes.ReplaceAllString(keyInvalid.ReplaceAllString(key, "-"), "-"), "-")
}

// handoff is what the app needs to step back without losing anything: the
// name to send under, and what the agent sent (cpu, memory, swap, disk:/),
// so the app sends the rest, like a disk only it watches.
type handoff struct {
	Hostname string   `json:"hostname"`
	Targets  []string `json:"targets"`
}

func handoffFor(hostname string, metrics []Metric) handoff {
	targets := []string{}
	for _, metric := range metrics {
		if metric.Operation == "used_pct" {
			targets = append(targets, metric.Target)
		}
	}
	return handoff{Hostname: hostname, Targets: targets}
}

// writeHandoff replaces path in one rename, so an app never reads half, and
// returns what it wrote, so the agent removes only its own.
func writeHandoff(path string, value handoff) (os.FileInfo, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(temporary, path); err != nil {
		return nil, err
	}
	return os.Stat(path)
}

// removeHandoff leaves a file another agent wrote since, like the service's
// while someone tries agent run by hand.
func removeHandoff(path string, written os.FileInfo) {
	if current, err := os.Stat(path); err == nil && written != nil && os.SameFile(current, written) {
		os.Remove(path)
	}
}
