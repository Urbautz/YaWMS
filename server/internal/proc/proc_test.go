package proc

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestRecordGone(t *testing.T) {
	now := time.Now()
	const timeout = 10 * time.Second
	live := Record{Host: "h", PID: os.Getpid(), State: StateRunning, HeartbeatAt: now.Add(-time.Second)}

	tests := []struct {
		name string
		rec  func(Record) Record
		host string
		want bool
	}{
		{"fresh heartbeat, pid alive", func(r Record) Record { return r }, "h", false},
		{"stopping is not gone", func(r Record) Record { r.State = StateStopping; return r }, "h", false},
		{"stopped", func(r Record) Record { r.State = StateStopped; return r }, "h", true},
		{"stale heartbeat", func(r Record) Record { r.HeartbeatAt = now.Add(-11 * time.Second); return r }, "h", true},
		{"pid gone on this host", func(r Record) Record { r.PID = deadPID(t); return r }, "h", true},
		{"pid not checked on another host", func(r Record) Record { r.PID = deadPID(t); return r }, "other", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := tc.rec(live).Gone(now, timeout, tc.host)
			if got != tc.want {
				t.Errorf("Gone = %v (%q), want %v", got, reason, tc.want)
			}
			if got && reason == "" {
				t.Error("gone without a reason")
			}
		})
	}
}

func TestAlive(t *testing.T) {
	if !Alive(os.Getpid()) {
		t.Error("own process reported dead")
	}
	if Alive(0) || Alive(-1) {
		t.Error("invalid pid reported alive")
	}
	if Alive(deadPID(t)) {
		t.Error("exited process reported alive")
	}
}

// deadPID returns the pid of a process that has exited.
func deadPID(t *testing.T) int {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}
