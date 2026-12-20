//go:build windows

package proc

import (
	"errors"
	"syscall"
)

const (
	processQueryLimitedInformation = 0x1000            // PROCESS_QUERY_LIMITED_INFORMATION
	stillActive                    = 259               // STILL_ACTIVE
	errorInvalidParameter          = syscall.Errno(87) // ERROR_INVALID_PARAMETER: no such process
)

func detachedAttr() *syscall.SysProcAttr {
	// A new process group: Ctrl+C in the console reaches only the process
	// that was started there, not the processes it started.
	return &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// Alive reports whether a process with this pid exists on this host. If that
// cannot be determined (e.g. access denied), it reports true.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return !errors.Is(err, errorInvalidParameter) // no such process
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return true
	}
	return code == stillActive
}
