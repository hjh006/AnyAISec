//go:build !windows

package privatefile

import (
	"os"
	"syscall"
)

// LockExclusive obtains an OS-owned, nonblocking writer lock. Hold f
// open for the entire protected section. The lock is released on close.
func LockExclusive(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

// OwnerOnly checks the current account and platform-specific access rules.
// Callers must also reject symlinks and compare the open file with Lstat.
func OwnerOnly(_ string, st os.FileInfo) bool {
	n, ok := st.Sys().(*syscall.Stat_t)
	return ok && n.Uid == uint32(os.Geteuid()) && st.Mode().Perm()&0077 == 0
}
