//go:build !windows

package yawmstest

import (
	"os"
	"syscall"
)

// IsTerminal reports whether f is a terminal.
func IsTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// instanceAttr starts the instance in a process group of its own: Ctrl+C
// at the runner's prompt does not reach it; the runner stops it.
func instanceAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }
