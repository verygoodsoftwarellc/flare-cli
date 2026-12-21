package agent

import (
	"path/filepath"
	"time"
)

// A statfs on a dead network mount hangs, so each waits at most this long,
// and a path that hung once isn't read again (the others still are).
const diskTimeout = 2 * time.Second

// Disks reads each configured path's filesystem under Root, labeled by the
// path you gave ("/" is the host's root when Root is a mount of it, like
// /hostfs). One that can't be read is left out.
func (reader *Reader) Disks() []Disk {
	disks := []Disk{}
	for _, path := range reader.DiskPaths {
		if reader.hung[path] {
			continue
		}
		done := make(chan Usage, 1)
		go func() {
			usage, _ := reader.statfs(filepath.Join(reader.Root, path))
			done <- usage
		}()
		select {
		case usage := <-done:
			disks = append(disks, Disk{Mount: path, Usage: usage})
		case <-time.After(diskTimeout):
			reader.hung[path] = true
		}
	}
	return disks
}
