package proc

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Loop is the main loop of Dad and Mum. On every heartbeat interval it
// writes the heartbeat, stops if a stop was requested, and otherwise checks
// the peer (Watcher) and runs OnTick.
type Loop struct {
	DB        *mongo.Database
	Lease     *Lease
	Interval  time.Duration // heartbeat interval
	OpTimeout time.Duration // timeout of one database operation
	Watcher   *Watcher      // optional: the peer to keep alive
	OnTick    func()        // optional: runs after every successful heartbeat
	Fatal     <-chan error  // optional: an error on it ends the loop with that error
	Log       *slog.Logger
}

// Run runs the loop until a stop is requested in the process record (it
// returns nil), the lease is lost (ErrLeaseLost), or an error arrives on
// Fatal. If ctx ends (Ctrl+C, SIGTERM), Run requests a stop of all YaWMS
// processes, as `yawms stop` does, and returns nil: otherwise the peer would
// simply restart this process.
func (l Loop) Run(ctx context.Context) error {
	ticker := time.NewTicker(l.Interval)
	defer ticker.Stop()

	healthy := true
	for first := true; ; first = false {
		if !first {
			select {
			case <-ctx.Done():
				l.Log.Info("signal received: requesting stop of all YaWMS processes")
				sctx, cancel := context.WithTimeout(context.Background(), l.OpTimeout)
				defer cancel()
				if _, err := RequestStop(sctx, l.DB); err != nil {
					l.Log.Error("could not request stop; the peer may restart this process", "err", err)
				}
				return nil
			case err := <-l.Fatal:
				return err
			case <-ticker.C:
			}
		}

		bctx, cancel := context.WithTimeout(ctx, l.OpTimeout)
		rec, err := l.Lease.Beat(bctx, StateRunning)
		if err == nil && !rec.Stop && l.Watcher != nil {
			l.Watcher.Check(bctx) // only after our own heartbeat write succeeded (§6)
		}
		cancel()

		switch {
		case errors.Is(err, ErrLeaseLost):
			return err
		case err != nil:
			if ctx.Err() != nil {
				continue // shutting down; the write was cut short on purpose
			}
			if healthy {
				healthy = false
				l.Log.Error("heartbeat failed: lost connection to MongoDB?", "err", err)
			}
			continue
		case !healthy:
			healthy = true
			l.Log.Info("heartbeat restored")
		}
		l.Log.Debug("heartbeat")

		if rec.Stop {
			l.Log.Info("stop requested")
			return nil
		}
		if l.OnTick != nil {
			l.OnTick()
		}
	}
}

// KeepBeating writes heartbeats with the given state in the background until
// the returned function is called (safe to call more than once). Use it
// during a slow startup or shutdown, so the peer does not take the process
// for dead.
func (l *Lease) KeepBeating(interval, opTimeout time.Duration, state string) (stop func()) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
			_, _ = l.Beat(ctx, state)
			cancel()
			select {
			case <-done:
				return
			case <-ticker.C:
			}
		}
	})
	var once sync.Once
	return func() { once.Do(func() { close(done); wg.Wait() }) }
}
