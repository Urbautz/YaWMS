package proc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Integration tests against a real MongoDB; they run only when
// YAWMS_TEST_MONGO_URI is set, each in its own throwaway database.

func testDB(t *testing.T) (context.Context, *mongo.Database) {
	t.Helper()
	uri := os.Getenv("YAWMS_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("set YAWMS_TEST_MONGO_URI to run MongoDB integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	client, err := store.Connect(ctx, uri, "yawms-test", 10*time.Second)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	db := client.Database(fmt.Sprintf("yawms_test_%d", time.Now().UnixNano()))
	t.Cleanup(func() {
		_ = db.Drop(context.Background())
		_ = client.Disconnect(context.Background())
	})
	return ctx, db
}

func dadOpts(clearStop bool) AcquireOptions {
	return AcquireOptions{ID: DadID, Role: RoleDad, Host: "testhost", Version: "test", Timeout: 10 * time.Second, ClearStop: clearStop}
}

func TestLeaseExclusive(t *testing.T) {
	ctx, db := testDB(t)

	a, err := Acquire(ctx, db, dadOpts(true))
	if err != nil {
		t.Fatalf("first Acquire: %v", err)
	}
	if _, err := Acquire(ctx, db, dadOpts(true)); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("second Acquire while the first is live: err = %v, want ErrLeaseHeld", err)
	}
	if _, err := a.Beat(ctx, StateRunning); err != nil {
		t.Fatalf("Beat: %v", err)
	}

	if err := a.Release(ctx); err != nil {
		t.Fatalf("Release: %v", err)
	}
	b, err := Acquire(ctx, db, dadOpts(true))
	if err != nil {
		t.Fatalf("Acquire after Release: %v", err)
	}
	if b.Record().Instance == a.Record().Instance {
		t.Fatal("new lease has the old instance id")
	}
	if _, err := a.Beat(ctx, StateRunning); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("Beat of the old instance: err = %v, want ErrLeaseLost", err)
	}
}

func TestLeaseTakeoverWhenStale(t *testing.T) {
	ctx, db := testDB(t)

	a, err := Acquire(ctx, db, dadOpts(true))
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a hung process: its heartbeat is a minute old.
	_, err = db.Collection(store.CollProcess).UpdateOne(ctx, bson.D{{Key: "_id", Value: DadID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "heartbeatAt", Value: time.Now().Add(-time.Minute)}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(ctx, db, dadOpts(true)); err != nil {
		t.Fatalf("Acquire of a stale lease: %v", err)
	}
	if _, err := a.Beat(ctx, StateRunning); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("Beat of the hung instance: err = %v, want ErrLeaseLost", err)
	}
}

func TestStopFlag(t *testing.T) {
	ctx, db := testDB(t)

	a, err := Acquire(ctx, db, dadOpts(true))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := RequestStop(ctx, db); err != nil || n != 1 {
		t.Fatalf("RequestStop = %d, %v; want 1 record", n, err)
	}
	rec, err := a.Beat(ctx, StateRunning)
	if err != nil || !rec.Stop {
		t.Fatalf("Beat after RequestStop: stop = %v, err = %v; want stop", rec.Stop, err)
	}
	if err := a.Release(ctx); err != nil {
		t.Fatal(err)
	}

	// Restarted by the peer: the stop request stays and wins.
	b, err := Acquire(ctx, db, dadOpts(false))
	if err != nil {
		t.Fatal(err)
	}
	if !b.Record().Stop {
		t.Fatal("a spawned process cleared the stop request")
	}
	if err := b.Release(ctx); err != nil {
		t.Fatal(err)
	}

	// Started by an operator: the stop request is cleared.
	c, err := Acquire(ctx, db, dadOpts(true))
	if err != nil {
		t.Fatal(err)
	}
	if c.Record().Stop {
		t.Fatal("an operator start kept the stop request")
	}
}

// TestLoopSignal: Ctrl+C / SIGTERM (ctx ends) requests a stop of every
// process, so the peer does not restart the interrupted one.
func TestLoopSignal(t *testing.T) {
	ctx, db := testDB(t)
	dad, err := Acquire(ctx, db, dadOpts(true))
	if err != nil {
		t.Fatal(err)
	}
	mumOpts := dadOpts(true)
	mumOpts.ID, mumOpts.Role = MumID("testhost"), RoleMum
	if _, err := Acquire(ctx, db, mumOpts); err != nil {
		t.Fatal(err)
	}

	lctx, cancel := context.WithCancel(ctx)
	ticks := 0
	err = Loop{
		DB: db, Lease: dad, Interval: 10 * time.Millisecond, OpTimeout: 5 * time.Second,
		OnTick: func() {
			if ticks++; ticks == 2 {
				cancel()
			}
		},
		Log: slog.New(slog.DiscardHandler),
	}.Run(lctx)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, id := range []string{DadID, MumID("testhost")} {
		rec, _, err := Get(ctx, db, id)
		if err != nil || !rec.Stop {
			t.Errorf("%s: stop = %v, err = %v; want stop requested", id, rec.Stop, err)
		}
	}
}

// TestLoopStopFlag: a stop request ends the loop without an error.
func TestLoopStopFlag(t *testing.T) {
	ctx, db := testDB(t)
	dad, err := Acquire(ctx, db, dadOpts(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RequestStop(ctx, db); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- Loop{DB: db, Lease: dad, Interval: 10 * time.Millisecond, OpTimeout: 5 * time.Second,
			Log: slog.New(slog.DiscardHandler)}.Run(ctx)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("loop did not stop on the stop flag")
	}
}
