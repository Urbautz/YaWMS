package yawmstest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The leases, heartbeats and stop flags of Dad and Mum (internal/proc,
// docs/PROCESS_MODEL.md §6), in-process on an empty database per step.

func init() {
	register("proc.leaseExclusive", procLeaseExclusive)
	register("proc.leaseTakeoverWhenStale", procLeaseTakeoverWhenStale)
	register("proc.stopFlag", procStopFlag)
	register("proc.loopSignal", procLoopSignal)
	register("proc.loopStopFlag", procLoopStopFlag)
}

func dadOpts(clearStop bool) proc.AcquireOptions {
	return proc.AcquireOptions{ID: proc.DadID, Role: proc.RoleDad, Host: "testhost", Version: "test", Timeout: 10 * time.Second, ClearStop: clearStop}
}

// procLeaseExclusive: one lease at a time; a released one can be taken by a
// new instance, and the old one has lost it.
func procLeaseExclusive(ctx context.Context, t *T) error {
	db := t.DB()
	a, err := proc.Acquire(ctx, db, dadOpts(true))
	if err != nil {
		return fmt.Errorf("first Acquire: %w", err)
	}
	_, err = proc.Acquire(ctx, db, dadOpts(true))
	t.Expect(errors.Is(err, proc.ErrLeaseHeld), "a second Acquire while the first is live is refused (ErrLeaseHeld): %v", err)
	_, err = a.Beat(ctx, proc.StateRunning)
	t.Expect(err == nil, "the holder beats: %v", err)
	if err := a.Release(ctx); err != nil {
		return fmt.Errorf("Release: %w", err)
	}
	b, err := proc.Acquire(ctx, db, dadOpts(true))
	if err != nil {
		return fmt.Errorf("Acquire after Release: %w", err)
	}
	t.Expect(b.Record().Instance != a.Record().Instance, "the new lease has a new instance id")
	_, err = a.Beat(ctx, proc.StateRunning)
	t.Expect(errors.Is(err, proc.ErrLeaseLost), "the old instance's beat fails (ErrLeaseLost): %v", err)
	return nil
}

// procLeaseTakeoverWhenStale: a lease whose heartbeat is too old is taken
// over; the hung holder has lost it.
func procLeaseTakeoverWhenStale(ctx context.Context, t *T) error {
	db := t.DB()
	a, err := proc.Acquire(ctx, db, dadOpts(true))
	if err != nil {
		return err
	}
	// A hung process: its heartbeat is a minute old.
	if _, err := db.Collection(store.CollProcess).UpdateOne(ctx, bson.D{{Key: "_id", Value: proc.DadID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "heartbeatAt", Value: time.Now().Add(-time.Minute)}}}}); err != nil {
		return err
	}
	_, err = proc.Acquire(ctx, db, dadOpts(true))
	t.Expect(err == nil, "a stale lease is taken over: %v", err)
	_, err = a.Beat(ctx, proc.StateRunning)
	t.Expect(errors.Is(err, proc.ErrLeaseLost), "the hung instance's beat fails (ErrLeaseLost): %v", err)
	return nil
}

// procStopFlag: a stop request reaches the holder; a process restarted by
// its peer keeps it, one started by an operator clears it.
func procStopFlag(ctx context.Context, t *T) error {
	db := t.DB()
	a, err := proc.Acquire(ctx, db, dadOpts(true))
	if err != nil {
		return err
	}
	n, err := proc.RequestStop(ctx, db)
	t.Expect(err == nil && n == 1, "RequestStop marks the one record: %d, %v", n, err)
	rec, err := a.Beat(ctx, proc.StateRunning)
	t.Expect(err == nil && rec.Stop, "the next beat sees the stop request: stop %v, %v", rec.Stop, err)
	if err := a.Release(ctx); err != nil {
		return err
	}
	b, err := proc.Acquire(ctx, db, dadOpts(false))
	if err != nil {
		return err
	}
	t.Expect(b.Record().Stop, "a process restarted by its peer keeps the stop request")
	if err := b.Release(ctx); err != nil {
		return err
	}
	c, err := proc.Acquire(ctx, db, dadOpts(true))
	if err != nil {
		return err
	}
	t.Expect(!c.Record().Stop, "a start by an operator clears the stop request")
	return nil
}

// procLoopSignal: Ctrl+C / SIGTERM (ctx ends) requests a stop of every
// process, so the peer does not restart the interrupted one.
func procLoopSignal(ctx context.Context, t *T) error {
	db := t.DB()
	dad, err := proc.Acquire(ctx, db, dadOpts(true))
	if err != nil {
		return err
	}
	mumOpts := dadOpts(true)
	mumOpts.ID, mumOpts.Role = proc.MumID("testhost"), proc.RoleMum
	if _, err := proc.Acquire(ctx, db, mumOpts); err != nil {
		return err
	}
	lctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ticks := 0
	err = proc.Loop{
		DB: db, Lease: dad, Interval: 10 * time.Millisecond, OpTimeout: 5 * time.Second,
		OnTick: func() {
			if ticks++; ticks == 2 {
				cancel()
			}
		},
		Log: slog.New(slog.DiscardHandler),
	}.Run(lctx)
	t.Expect(err == nil, "the loop ends without an error when interrupted: %v", err)
	for _, id := range []string{proc.DadID, proc.MumID("testhost")} {
		rec, _, err := proc.Get(ctx, db, id)
		t.Expect(err == nil && rec.Stop, "%s has a stop request: %v, %v", id, rec.Stop, err)
	}
	return nil
}

// procLoopStopFlag: a stop request ends the loop without an error.
func procLoopStopFlag(ctx context.Context, t *T) error {
	db := t.DB()
	dad, err := proc.Acquire(ctx, db, dadOpts(true))
	if err != nil {
		return err
	}
	if _, err := proc.RequestStop(ctx, db); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		done <- proc.Loop{DB: db, Lease: dad, Interval: 10 * time.Millisecond, OpTimeout: 5 * time.Second,
			Log: slog.New(slog.DiscardHandler)}.Run(ctx)
	}()
	select {
	case err := <-done:
		t.Expect(err == nil, "the loop ends without an error on the stop flag: %v", err)
	case <-time.After(5 * time.Second):
		t.Expect(false, "the loop stops on the stop flag within 5 s")
	}
	return nil
}
