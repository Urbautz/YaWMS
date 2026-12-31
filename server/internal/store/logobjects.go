package store

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// The link between a change and the transaction log, both ways: the history
// entry names the request that made the change (HistoryRequestID), and the
// request's entry in sys.logs names the records it changed (LogEntry.Objects).

// HistoryRequestID is the field of a history entry with the requestId of the
// request or job that made the change (sys.logs).
const HistoryRequestID = "requestId"

// Values of LogObject.Op besides those of a history entry (create, update, delete).
const (
	// LogOpNote: a comment or document of the record was added or deleted.
	LogOpNote = "note"
	// LogOpFailed: the request was about the record, but did not change it.
	LogOpFailed = "failed"
)

// LogObject is a record that a request or job changed, or tried to.
type LogObject struct {
	List    string `bson:"list"`
	Record  string `bson:"record,omitempty"` // its _id; missing if it was never created
	Key     string `bson:"key,omitempty"`    // its code, as it was then
	Op      string `bson:"op"`
	Version int64  `bson:"version,omitempty"` // after the change
}

// ChangeLog is told what is written with its context (translog.Recorder).
type ChangeLog interface {
	RequestID() string
	// Changed gets the changes of a transaction once it is committed.
	Changed(objects []LogObject)
}

type (
	changeLogKey struct{}
	pendingKey   struct{}
)

// WithChangeLog returns ctx with l: it gets the versioned changes made with it.
func WithChangeLog(ctx context.Context, l ChangeLog) context.Context {
	return context.WithValue(ctx, changeLogKey{}, l)
}

func changeLogOf(ctx context.Context) ChangeLog {
	l, _ := ctx.Value(changeLogKey{}).(ChangeLog)
	return l
}

// noteChange notes a change made inside a transaction (inTransaction), for the change log.
func noteChange(ctx context.Context, coll string, id any, op string, version int64, state bson.D) {
	pending, ok := ctx.Value(pendingKey{}).(*[]LogObject)
	if !ok {
		return
	}
	o := LogObject{List: coll, Record: idText(id), Key: logKey(state), Op: op, Version: version}
	if coll == CollComment || coll == CollDocument {
		// What counts is the record it belongs to.
		list, _ := lookup(state, "list").(string)
		o = LogObject{List: list, Record: idText(lookup(state, "record")), Op: LogOpNote}
	}
	if !slices.Contains(*pending, o) {
		*pending = append(*pending, o)
	}
}

// addRequestID adds the request of ctx to a history entry.
func addRequestID(ctx context.Context, entry bson.D) bson.D {
	if l := changeLogOf(ctx); l != nil && l.RequestID() != "" {
		entry = append(entry, e(HistoryRequestID, l.RequestID()))
	}
	return entry
}

func idText(id any) string {
	switch x := id.(type) {
	case nil:
		return ""
	case bson.ObjectID:
		return x.Hex()
	default:
		return fmt.Sprint(x)
	}
}

// logKeys are the fields that name a document, the first it has counts. They
// are the keys of the lists (package list, TestLogKeys).
var logKeys = []string{"code", "username", "sku", "collection", "upper", "run", "name", "definition"}

// LogKeys returns the fields that can name a document in the log.
func LogKeys() []string { return slices.Clone(logKeys) }

func logKey(state bson.D) string {
	for _, k := range logKeys {
		if s, ok := lookup(state, k).(string); ok && s != "" {
			return s
		}
	}
	return ""
}
