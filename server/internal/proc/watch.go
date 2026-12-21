package proc

import (
	"context"
	"log/slog"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Watcher keeps the peer process alive: Dad watches the Mum on its host, Mum
// watches Dad (docs/PROCESS_MODEL.md §6). Call Check after each successful
// heartbeat of the own process: if MongoDB is unreachable, nobody restarts
// anybody.
type Watcher struct {
	DB      *mongo.Database
	PeerID  string   // record to watch: MumID(host) or DadID
	Name    string   // for log messages: "Mum" or "Dad"
	Exe     string   // the yawms binary
	Args    []string // e.g. ["mum", "-spawned"]
	Host    string
	Timeout time.Duration // heartbeat timeout
	Log     *slog.Logger

	lastStart time.Time
	stopSeen  bool
}

// Check reads the peer's record and starts the peer if it is missing or gone,
// unless a stop was requested for it. After a start it waits one heartbeat
// timeout before it may start the peer again, giving the new process time to
// take its lease.
func (w *Watcher) Check(ctx context.Context) {
	rec, found, err := Get(ctx, w.DB, w.PeerID)
	if err != nil {
		w.Log.Warn("cannot read "+w.Name+"'s record", "err", err)
		return
	}
	reason := "never started"
	if found {
		if rec.Stop {
			if !w.stopSeen {
				w.Log.Info(w.Name+" has a stop request; not restarting it", "state", rec.State)
				w.stopSeen = true
			}
			return
		}
		w.stopSeen = false
		var gone bool
		if gone, reason = rec.Gone(time.Now(), w.Timeout, w.Host); !gone {
			return
		}
	}
	if since := time.Since(w.lastStart); since < w.Timeout {
		return // the one just started is still coming up
	}

	w.lastStart = time.Now()
	pid, err := StartDetached(w.Exe, w.Args, w.Log)
	if err != nil {
		w.Log.Error("cannot start "+w.Name, "err", err)
		return
	}
	w.Log.Info("started "+w.Name, "startedPid", pid, "reason", reason)
}
