package yawmstest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// TestLockTest: a second run is refused while the first runs; the lock of a
// run that is gone is taken over, and released at the end.
func TestLockTest(t *testing.T) {
	t.Setenv("TMP", t.TempDir())
	t.Setenv("TEMP", os.Getenv("TMP"))
	t.Setenv("TMPDIR", os.Getenv("TMP"))
	test := &Test{Name: "LockTest"}
	path := filepath.Join(os.TempDir(), test.DatabaseName("")+".lock")

	// Held by a live process (the one that runs the tests): refused.
	if err := os.WriteFile(path, []byte(strconv.Itoa(os.Getppid())), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := lockTest(test); err == nil {
		t.Error("lock held by a live process: taken")
	}

	// Held by a process that is gone: taken over, with our pid, and released.
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strconv.Itoa(cmd.Process.Pid)), 0o644); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockTest(test)
	if err != nil {
		t.Fatalf("stale lock: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != strconv.Itoa(os.Getpid()) {
		t.Errorf("lock holds %q", b)
	}
	unlock()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("after unlock: %v", err)
	}
}
