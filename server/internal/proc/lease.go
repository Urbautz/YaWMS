package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// A process record doubles as the process's lease: whoever's instance id is
// in the record owns it, and only the owner may write the heartbeat. Taking
// it over is a conditional write on the previous owner's instance id, so two
// processes can never both own it, even if they start at the same moment.

// ErrLeaseHeld means another live process owns the record.
var ErrLeaseHeld = errors.New("another instance is running")

// ErrLeaseLost means another process took the lease over, because this one
// missed its heartbeats for too long. The process must stop at once.
var ErrLeaseLost = errors.New("lease lost to another instance")

// Lease is a held process record.
type Lease struct {
	coll *mongo.Collection
	rec  Record
}

// AcquireOptions describe the process taking a lease.
type AcquireOptions struct {
	ID      string // DadID or MumID(host)
	Role    string // RoleDad or RoleMum
	Host    string
	Version string
	// Timeout is the heartbeat timeout: a record whose heartbeat is older
	// belongs to a process that is gone.
	Timeout time.Duration
	// ClearStop resets the record's stop flag. Set it when an operator starts
	// the process; leave it unset when the peer restarts it, so that a stop
	// requested in the meantime wins.
	ClearStop bool
}

// Acquire takes the record opts.ID if it is free: missing, stopped, or owned
// by a process that is gone (Record.Gone). If a live process owns it, Acquire
// returns ErrLeaseHeld at once (wrapped, naming the owner).
//
// The caller must check Lease.Record().Stop: if it is set, a stop was
// requested and the process must not start its work.
func Acquire(ctx context.Context, db *mongo.Database, opts AcquireOptions) (*Lease, error) {
	coll := db.Collection(store.CollProcess)
	now := time.Now().UTC().Truncate(time.Millisecond)
	l := &Lease{coll: coll, rec: Record{
		ID:          opts.ID,
		Role:        opts.Role,
		Host:        opts.Host,
		PID:         os.Getpid(),
		Instance:    NewID(16),
		Version:     opts.Version,
		State:       StateRunning,
		StartedAt:   now,
		HeartbeatAt: now,
	}}

	// A few rounds cover the case where another process changes the record
	// between our read and our conditional write.
	for range 5 {
		var cur Record
		err := coll.FindOne(ctx, bson.D{{Key: "_id", Value: opts.ID}}).Decode(&cur)
		if errors.Is(err, mongo.ErrNoDocuments) {
			if _, err := coll.InsertOne(ctx, l.rec); err == nil {
				return l, nil
			} else if !mongo.IsDuplicateKeyError(err) {
				return nil, fmt.Errorf("create %s: %w", opts.ID, err)
			}
			continue // someone else created it first
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", opts.ID, err)
		}

		if gone, _ := cur.Gone(now, opts.Timeout, opts.Host); !gone {
			return nil, fmt.Errorf("%w: %s is %s, pid %d on %s, heartbeat %s ago",
				ErrLeaseHeld, opts.ID, cur.State, cur.PID, cur.Host, now.Sub(cur.HeartbeatAt).Round(time.Second))
		}

		set := bson.D{
			{Key: "role", Value: l.rec.Role},
			{Key: "host", Value: l.rec.Host},
			{Key: "pid", Value: l.rec.PID},
			{Key: "instance", Value: l.rec.Instance},
			{Key: "version", Value: l.rec.Version},
			{Key: "state", Value: l.rec.State},
			{Key: "startedAt", Value: l.rec.StartedAt},
			{Key: "heartbeatAt", Value: l.rec.HeartbeatAt},
		}
		if opts.ClearStop {
			set = append(set, bson.E{Key: "stop", Value: false})
		}
		var got Record
		err = coll.FindOneAndUpdate(ctx,
			bson.D{{Key: "_id", Value: opts.ID}, {Key: "instance", Value: cur.Instance}},
			bson.D{{Key: "$set", Value: set}},
			options.FindOneAndUpdate().SetReturnDocument(options.After),
		).Decode(&got)
		if errors.Is(err, mongo.ErrNoDocuments) {
			continue // taken over by someone else in the meantime
		}
		if err != nil {
			return nil, fmt.Errorf("take over %s: %w", opts.ID, err)
		}
		l.rec = got
		return l, nil
	}
	return nil, fmt.Errorf("%w: %s keeps changing", ErrLeaseHeld, opts.ID)
}

// Record returns the record as last read or written by this lease.
func (l *Lease) Record() Record { return l.rec }

// Beat writes the heartbeat with the given state and returns the record as
// stored, including the stop flag. It returns ErrLeaseLost if another
// instance owns the record now.
func (l *Lease) Beat(ctx context.Context, state string) (Record, error) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	var got Record
	err := l.coll.FindOneAndUpdate(ctx,
		bson.D{{Key: "_id", Value: l.rec.ID}, {Key: "instance", Value: l.rec.Instance}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "heartbeatAt", Value: now}, {Key: "state", Value: state}}}},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	).Decode(&got)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return l.rec, ErrLeaseLost
	}
	if err != nil {
		return l.rec, err
	}
	l.rec = got
	return got, nil
}

// Release marks the record stopped, which frees the lease at once. It is a
// no-op if the lease was lost.
func (l *Lease) Release(ctx context.Context) error {
	_, err := l.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: l.rec.ID}, {Key: "instance", Value: l.rec.Instance}},
		bson.D{{Key: "$set", Value: bson.D{
			{Key: "state", Value: StateStopped},
			{Key: "heartbeatAt", Value: time.Now().UTC().Truncate(time.Millisecond)},
		}}})
	return err
}

// RequestStop sets the stop flag on every process record: each process stops
// within one heartbeat interval, and none restarts another. It returns the
// number of records found.
func RequestStop(ctx context.Context, db *mongo.Database) (int64, error) {
	res, err := db.Collection(store.CollProcess).UpdateMany(ctx, bson.D{},
		bson.D{{Key: "$set", Value: bson.D{{Key: "stop", Value: true}}}})
	if err != nil {
		return 0, fmt.Errorf("request stop: %w", err)
	}
	return res.MatchedCount, nil
}

// ClearStop resets the stop flag of record id, if it exists, so its process
// may be started again.
func ClearStop(ctx context.Context, db *mongo.Database, id string) error {
	_, err := db.Collection(store.CollProcess).UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "stop", Value: false}}}})
	return err
}

// Get reads record id. found is false if it does not exist.
func Get(ctx context.Context, db *mongo.Database, id string) (rec Record, found bool, err error) {
	err = db.Collection(store.CollProcess).FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&rec)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return rec, false, nil
	}
	return rec, err == nil, err
}

// List reads all process records, ordered by _id.
func List(ctx context.Context, db *mongo.Database) ([]Record, error) {
	cur, err := db.Collection(store.CollProcess).Find(ctx, bson.D{},
		options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return nil, err
	}
	var out []Record
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}
