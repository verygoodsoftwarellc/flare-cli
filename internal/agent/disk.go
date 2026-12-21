package agent

import (
	"path/filepath"
	"time"
)

// A statfs on a dead network mount hangs, so each waits at most this long,
// and after one hangs disks aren't read again.
const diskTimeout = 2 * time.Second

// Disks reads each configured path's filesystem under Root, labeled by the
// path ("/" is the host's root when Root is a mount of it, like /hostfs).
func (reader *Reader) Disks() []Disk {
	if reader.diskHung {
		return nil
	}
	disks := []Disk{}
	for _, path := range reader.DiskPaths {
		result := make(chan Usage, 1)
		failed := make(chan struct{}, 1)
		go func() {
			if usage, err := reader.statfs(filepath.Join(reader.Root, path)); err == nil {
				result <- usage
			} else {
				failed <- struct{}{}
			}
		}()
		select {
		case usage := <-result:
			if usage.Total > 0 {
				disks = append(disks, Disk{Mount: path, Usage: usage})
			}
		case <-failed:
		case <-time.After(diskTimeout):
			reader.diskHung = true
			return disks
		}
	}
	return disks
}
