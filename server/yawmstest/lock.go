package yawmstest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/proc"
)

// Two runs of the same test would share its databases: the second would
// reset them and take the lease from the first one's instance. A lock per
// test keeps a second run out.

// lockTest takes the lock of test t: a file in the temp folder with the pid
// of the run. The lock of a run that no longer runs is taken over.
func lockTest(t *Test) (unlock func(), err error) {
	path := filepath.Join(os.TempDir(), t.DatabaseName("")+".lock")
	for attempt := 0; ; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_, err = f.WriteString(strconv.Itoa(os.Getpid()))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				_ = os.Remove(path)
				return nil, err
			}
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) || attempt > 0 {
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		b, _ := os.ReadFile(path)
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid != os.Getpid() && proc.Alive(pid) {
			return nil, fmt.Errorf("test %s is already running (yawmstest pid %d); wait for it or stop it", t.Name, pid)
		}
		_ = os.Remove(path) // left by a run that is gone
	}
}

// checkNoInstance refuses a database on which a yawms process still runs.
func checkNoInstance(ctx context.Context, db *mongo.Database, heartbeatTimeout time.Duration) error {
	recs, err := proc.List(ctx, db)
	if err != nil {
		return err
	}
	host, err := proc.Host()
	if err != nil {
		return err
	}
	for _, r := range recs {
		if gone, _ := r.Gone(time.Now(), heartbeatTimeout, host); !gone {
			return fmt.Errorf("database %s is in use: yawms %s (pid %d on %s) runs on it; stop it first", db.Name(), r.Role, r.PID, r.Host)
		}
	}
	return nil
}
