//go:build !linux

package agent

import "errors"

// The agent reads Linux's /proc and /sys; elsewhere it reads nothing, disks
// included, so `agent check` says so instead of sending half a host.
func statfs(string) (Usage, error) {
	return Usage{}, errors.New("disks are read on Linux only")
}
