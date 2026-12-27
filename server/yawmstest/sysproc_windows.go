//go:build windows

package yawmstest

import (
	"os"
	"syscall"
)

// IsTerminal reports whether f is a console. NUL is a character device as
// well, so the mode bits alone do not tell.
func IsTerminal(f *os.File) bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}

// instanceAttr starts the instance in a process group of its own: Ctrl+C
// at the runner's prompt does not reach it; the runner stops it.
func instanceAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}
