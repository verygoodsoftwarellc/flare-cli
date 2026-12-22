package agent

import (
	"path/filepath"
	"time"
)

// A statfs on a dead network mount hangs, so all of them together wait at
// most this long, and a path that hung isn't read again (the others are).
const diskTimeout = 2 * time.Second

// Disks reads each configured path's filesystem under Root at once, labeled
// by the path you gave ("/" is the host's root when Root is a mount of it,
// like /hostfs). One that can't be read is left out.
func (reader *Reader) Disks() []Disk {
	results := make([]chan Usage, len(reader.DiskPaths))
	for i, path := range reader.DiskPaths {
		if reader.hung[path] {
			continue
		}
		results[i] = make(chan Usage, 1)
		go func(done chan<- Usage) {
			usage, _ := reader.statfs(filepath.Join(reader.Root, path))
			done <- usage
		}(results[i])
	}
	deadline := time.NewTimer(diskTimeout)
	defer deadline.Stop()
	expired := false
	disks := []Disk{}
	for i, path := range reader.DiskPaths {
		if results[i] == nil {
			continue
		}
		if !expired {
			select {
			case usage := <-results[i]:
				disks = append(disks, Disk{Mount: path, Usage: usage})
				continue
			case <-deadline.C:
				expired = true
			}
		}
		// Past the deadline: take what's already done, never wait again.
		select {
		case usage := <-results[i]:
			disks = append(disks, Disk{Mount: path, Usage: usage})
		default:
			reader.hung[path] = true
		}
	}
	return disks
}
