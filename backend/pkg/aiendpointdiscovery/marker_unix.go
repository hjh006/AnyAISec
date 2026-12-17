//go:build unix

package aiendpointdiscovery

import (
	"os"
	"syscall"
)

func singleLink(file *os.File) bool {
	info, err := file.Stat()
	if err != nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}

// O_NONBLOCK prevents a racing replacement with a named pipe from blocking.
const markerOpenFlags = syscall.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOFOLLOW
