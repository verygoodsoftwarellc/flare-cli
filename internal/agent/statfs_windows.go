//go:build windows

package agent

import "errors"

func statfs(string) (Usage, error) {
	return Usage{}, errors.New("disks aren't read on Windows")
}
