//go:build !windows

package main

import (
	"os"
	"syscall"
)

func lockControlFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
func publishControlFile(from, to, dir string) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func openControlFile(path string, lock bool) (*os.File, error) {
	flags := syscall.O_RDONLY
	if lock {
		flags = syscall.O_RDWR | syscall.O_CREAT
	}
	fd, err := syscall.Open(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}
func privateControlPermissions(i os.FileInfo) bool { return i.Mode().Perm()&0077 == 0 }
