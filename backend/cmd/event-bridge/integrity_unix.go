//go:build unix

package main

import "syscall"

const integrityOpenFlags = syscall.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOFOLLOW
