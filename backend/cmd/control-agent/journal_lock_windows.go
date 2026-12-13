package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func lockControlFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}
func publishControlFile(from, to, _ string) error {
	src, e := windows.UTF16PtrFromString(from)
	if e != nil {
		return e
	}
	dst, e := windows.UTF16PtrFromString(to)
	if e != nil {
		return e
	}
	return windows.MoveFileEx(src, dst, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

func openControlFile(path string, lock bool) (*os.File, error) {
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, invalidJournal
	}
	if lock {
		return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	}
	return os.Open(path)
}

// Windows uses ACLs rather than POSIX mode bits.
func privateControlPermissions(os.FileInfo) bool { return true }
