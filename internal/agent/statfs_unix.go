//go:build !windows

package agent

import "syscall"

// Used against used + available, the way df's Capacity is: blocks reserved
// for root are neither, so used / size never reaches 100% on a disk that's
// full for everyone else.
func statfs(path string) (Usage, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return Usage{}, err
	}
	size := uint64(stat.Bsize)
	used := (uint64(stat.Blocks) - uint64(stat.Bfree)) * size
	available := uint64(stat.Bavail) * size
	return Usage{Used: used, Total: used + available}, nil
}
