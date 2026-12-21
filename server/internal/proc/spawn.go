package proc

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
)

// StartDetached starts exe with args as a detached process (Unix: its own
// session; Windows: its own process group), so that it survives the death of
// the process that started it. It shares this process's stdout and stderr,
// so its log lines appear in the same stream. It does not wait for the
// process, but reaps it in the background and logs its exit.
func StartDetached(exe string, args []string, log *slog.Logger) (pid int, err error) {
	cmd := exec.Command(exe, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = detachedAttr()
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start %s: %w", exe, err)
	}
	pid = cmd.Process.Pid
	go func() {
		err := cmd.Wait()
		var exit *exec.ExitError
		switch {
		case err == nil:
			log.Debug("started process exited", "startedPid", pid, "args", args)
		case errors.As(err, &exit):
			log.Warn("started process exited", "startedPid", pid, "args", args, "exitCode", exit.ExitCode())
		default:
			log.Warn("started process exited", "startedPid", pid, "args", args, "err", err)
		}
	}()
	return pid, nil
}
