package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The transaction log (sys.logs). Package translog collects the entries.

// Values of LogEntry Result and Kind.
const (
	LogOK      = "ok"
	LogError   = "error"
	LogRequest = "request"
	LogJob     = "job"
)

// LogResult is the Result of an entry.
func LogResult(ok bool) string {
	if ok {
		return LogOK
	}
	return LogError
}

// LogEntry is a document of sys.logs. The fields are described in
// server/schema/collections/sys.logs.json.
type LogEntry struct {
	ID           bson.ObjectID `bson:"_id"`
	At           time.Time     `bson:"at"`
	Result       string        `bson:"result"`
	Kind         string        `bson:"kind"`
	Action       string        `bson:"action"`
	RequestID    string        `bson:"requestId,omitempty"`
	SessionID    string        `bson:"sessionId,omitempty"`
	User         string        `bson:"user,omitempty"`
	Role         string        `bson:"role,omitempty"`
	Child        string        `bson:"child,omitempty"`
	RemoteAddr   string        `bson:"remoteAddr,omitempty"`
	Status       int           `bson:"status,omitempty"`
	WaitMs       int64         `bson:"waitMs"`
	ProcessMs    int64         `bson:"processMs"`
	RequestSize  int64         `bson:"requestSize,omitempty"`
	ResponseSize int64         `bson:"responseSize,omitempty"`
	Truncated    bool          `bson:"truncated,omitempty"`
	Error        string        `bson:"error,omitempty"`
	Request      string        `bson:"request,omitempty"`
	Response     string        `bson:"response,omitempty"`
	ErrorDetail  string        `bson:"errorDetail,omitempty"`
	Stack        string        `bson:"stack,omitempty"`
	Debug        string        `bson:"debug,omitempty"`
	// Objects are the records it changed (Changes: how many), and the one it
	// failed to change.
	Objects []LogObject `bson:"objects,omitempty"`
	Changes int64       `bson:"changes,omitempty"`
}

// InsertLogs writes entries, each on its own: one that MongoDB refuses does
// not keep the others out. It returns how many were not written.
func InsertLogs(ctx context.Context, db *mongo.Database, entries []LogEntry) (lost int, err error) {
	if len(entries) == 0 {
		return 0, nil
	}
	_, err = db.Collection(CollLogs).InsertMany(ctx, entries, options.InsertMany().SetOrdered(false))
	if err == nil {
		return 0, nil
	}
	lost = len(entries)
	var bulk mongo.BulkWriteException
	if errors.As(err, &bulk) && len(bulk.WriteErrors) > 0 {
		lost = len(bulk.WriteErrors)
	}
	return lost, fmt.Errorf("write %s: %w", CollLogs, err)
}

// LogCleanup says how many entries CleanupLogs deleted: of transactions that
// changed records, and of the others that were successful or failed.
type LogCleanup struct{ Changed, Good, Failed int64 }

// CleanupLogs deletes the entries of sys.logs that were kept as long as
// base.config says at now.
func CleanupLogs(ctx context.Context, db *mongo.Database, now time.Time) (n LogCleanup, err error) {
	c, err := LoadSystemConfig(ctx, db)
	if err != nil {
		return n, err
	}
	remove := func(what bson.D, minutes int64) (int64, error) {
		if minutes < 1 { // never delete everything because a setting is missing
			return 0, fmt.Errorf("%s: no retention for %v", CollConfig, what)
		}
		res, err := db.Collection(CollLogs).DeleteMany(ctx, append(what, e("at", bson.D{e("$lt", now.Add(-time.Duration(minutes)*time.Minute))})))
		if err != nil {
			return 0, fmt.Errorf("clean up %s: %w", CollLogs, err)
		}
		return res.DeletedCount, nil
	}
	unchanged := e("changes", bson.D{e("$exists", false)})
	if n.Good, err = remove(bson.D{e("result", LogOK), unchanged}, c.LogKeepGoodMinutes); err != nil {
		return n, err
	}
	if n.Failed, err = remove(bson.D{e("result", LogError), unchanged}, c.LogKeepErrorMinutes); err != nil {
		return n, err
	}
	n.Changed, err = remove(bson.D{e("changes", bson.D{e("$gt", 0)})}, c.LogKeepChangeMinutes)
	return n, err
}
