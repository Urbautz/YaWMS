package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Versioned writes (docs/DATA_MODEL.md, "Versioning and history").
//
// A versioned collection holds only the current state of each document. Its
// "version" field starts at 1 and increases by one with every change. Every
// change also writes a snapshot of the new state to <collection>.history, in
// the same transaction: there is never a change without a history entry, or
// the other way round.
//
// These methods are the ONLY way to write to versioned collections.

// ActorDad identifies changes made by Dad itself (initial data, migrations).
const ActorDad = "system:dad"

const historySuffix = ".history"

// HistoryOf returns the name of the history collection of coll.
func HistoryOf(coll string) string { return coll + historySuffix }

var (
	ErrNotFound        = errors.New("document not found")
	ErrVersionConflict = errors.New("document was changed by someone else in the meantime (version conflict)")
	// ErrInvalidRight: no such right on a collection (SetCollectionRights).
	ErrInvalidRight = errors.New("invalid right")
	// ErrLockedRole: the ADMIN role cannot be changed (SetCollectionRights).
	ErrLockedRole   = errors.New("the ADMIN role cannot be changed")
	ErrNotVersioned = errors.New("collection is not versioned")
)

// managedFields are set by the store and must not be written by callers.
var managedFields = map[string]bool{"_id": true, "createdAt": true, "updatedAt": true, "version": true}

// InsertVersioned creates a document with version 1 and writes its "create"
// history entry. doc must not contain createdAt, updatedAt or version. If it
// contains _id, that is used; otherwise a new ObjectID is generated. Returns
// the _id.
func (s *Store) InsertVersioned(ctx context.Context, coll string, doc bson.D, actor string) (any, error) {
	d, err := s.versioned(coll, actor)
	if err != nil {
		return nil, err
	}
	now := nowMillis()
	id, full, fields, err := d.newDocument(doc, now, actor)
	if err != nil {
		return nil, err
	}
	err = s.inTransaction(ctx, func(ctx context.Context) error {
		return s.insertOne(ctx, d, id, full, fields, now, actor, "")
	})
	if err != nil {
		return nil, fmt.Errorf("insert into %s: %w", coll, err)
	}
	return id, nil
}

// newDocument returns the _id (doc's, else a new one) and the full document
// that inserting doc at now writes, with the fields given (all but _id).
func (d Collection) newDocument(doc bson.D, now time.Time, actor string) (any, bson.D, bson.D, error) {
	var id any = bson.NewObjectID()
	var fields bson.D
	for _, f := range doc {
		switch {
		case f.Key == "_id":
			id = f.Value
		case managedFields[f.Key]:
			return nil, nil, nil, fmt.Errorf("%s: field %q is managed by the store", d.Name, f.Key)
		default:
			fields = append(fields, f)
		}
	}
	if err := d.checkStatus(nil, fields, nil, actor); err != nil {
		return nil, nil, nil, err
	}
	full := append(append(bson.D{e("_id", id)}, fields...),
		e("createdAt", now), e("updatedAt", now), e("version", int64(1)))
	return id, full, fields, nil
}

// insertOne is the body of InsertVersioned, inside a transaction; run is
// the workflow run that makes the change (VersionedOp.Run), if any.
func (s *Store) insertOne(ctx context.Context, d Collection, id any, full, fields bson.D, now time.Time, actor, run string) error {
	if _, err := s.db.Collection(d.Name).InsertOne(ctx, full); err != nil {
		return err
	}
	return s.insertHistory(ctx, d, id, 1, "create", now, actor, run, full, topLevelKeys(fields))
}

// VersionedOp is one write of WriteVersioned on a versioned collection:
// with Insert a new document (as InsertVersioned), else, with Delete, the
// delete of the document ID (as DeleteVersioned), else the change Set and
// Unset of it (as UpdateVersionedUnset); the latter two only if it is still
// at Version.
type VersionedOp struct {
	Coll    string
	Insert  bson.D
	ID      any
	Version int64
	Set     bson.D
	Unset   []string
	Delete  bool
	// Run is the code of the workflow run (workflow.run) whose system
	// action makes the write: its history entry names it (workflowRun).
	Run string
}

// WriteVersioned makes the writes ops, in order, in one transaction and at
// the same time, each with its history entry: all of them or none. Errors
// as those of the single writes (ErrVersionConflict, ErrNotFound, a
// *StatusError, a duplicate key), of the first that fails.
func (s *Store) WriteVersioned(ctx context.Context, ops []VersionedOp, actor string) error {
	if len(ops) == 0 {
		return nil
	}
	now := nowMillis()
	type insert struct {
		id           any
		full, fields bson.D
	}
	defs := make([]Collection, len(ops))
	inserts := make([]insert, len(ops))
	for i, op := range ops {
		d, err := s.versioned(op.Coll, actor)
		if err != nil {
			return err
		}
		defs[i] = d
		if op.Insert != nil {
			id, full, fields, err := d.newDocument(op.Insert, now, actor)
			if err != nil {
				return err
			}
			inserts[i] = insert{id, full, fields}
		}
	}
	err := s.inTransaction(ctx, func(ctx context.Context) error {
		for i, op := range ops {
			var err error
			switch {
			case op.Insert != nil:
				err = s.insertOne(ctx, defs[i], inserts[i].id, inserts[i].full, inserts[i].fields, now, actor, op.Run)
			case op.Delete:
				err = s.deleteOneRun(ctx, defs[i], op.ID, op.Version, now, actor, op.Run)
			default:
				_, err = s.updateOneRun(ctx, defs[i], op.ID, op.Version, op.Set, op.Unset, now, actor, op.Run)
			}
			if err != nil {
				return fmt.Errorf("%s %v: %w", op.Coll, op.ID, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}

// UpdateVersioned applies set ($set semantics; dotted paths are allowed) to
// the document with the given _id, but only if its version is still
// expectedVersion. It writes an "update" history entry and returns the new
// version.
//
// Errors: ErrVersionConflict if someone else changed the document since the
// caller read it (reload and retry), ErrNotFound if it does not exist, a
// *StatusError if a status field may not change that way.
func (s *Store) UpdateVersioned(ctx context.Context, coll string, id any, expectedVersion int64, set bson.D, actor string) (int64, error) {
	return s.UpdateVersionedUnset(ctx, coll, id, expectedVersion, set, nil, actor)
}

// UpdateVersionedUnset is UpdateVersioned that also removes the fields in
// unset ($unset semantics). The history entry records the state after both.
func (s *Store) UpdateVersionedUnset(ctx context.Context, coll string, id any, expectedVersion int64, set bson.D, unset []string, actor string) (int64, error) {
	d, err := s.versioned(coll, actor)
	if err != nil {
		return 0, err
	}
	var newVersion int64
	now := nowMillis()
	err = s.inTransaction(ctx, func(ctx context.Context) error {
		newVersion, err = s.updateOne(ctx, d, id, expectedVersion, set, unset, now, actor)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("update %s %v: %w", coll, id, err)
	}
	return newVersion, nil
}

// updateOne is the body of UpdateVersionedUnset, inside a transaction.
func (s *Store) updateOne(ctx context.Context, d Collection, id any, expectedVersion int64, set bson.D, unset []string, now time.Time, actor string) (int64, error) {
	return s.updateOneRun(ctx, d, id, expectedVersion, set, unset, now, actor, "")
}

// updateOneRun is updateOne by the workflow run run ("": none).
func (s *Store) updateOneRun(ctx context.Context, d Collection, id any, expectedVersion int64, set bson.D, unset []string, now time.Time, actor, run string) (int64, error) {
	coll := d.Name
	if len(set) == 0 && len(unset) == 0 {
		return 0, fmt.Errorf("%s: nothing to update", coll)
	}
	unsetDoc := bson.D{}
	for _, k := range unset {
		unsetDoc = append(unsetDoc, e(k, ""))
	}
	for _, f := range append(append(bson.D{}, set...), unsetDoc...) {
		top, _, _ := strings.Cut(f.Key, ".")
		if managedFields[top] || strings.HasPrefix(f.Key, "$") {
			return 0, fmt.Errorf("%s: field %q cannot be updated", coll, f.Key)
		}
	}
	update := bson.D{
		e("$set", append(append(bson.D{}, set...), e("updatedAt", now))),
		e("$inc", bson.D{e("version", 1)}),
	}
	if len(unsetDoc) > 0 {
		update = append(update, e("$unset", unsetDoc))
	}

	c := s.db.Collection(coll)
	match := bson.D{e("_id", id), e("version", expectedVersion)}
	if d.touchesStatus(set, unset) {
		// The version in match makes sure that this is the state the change
		// applies to.
		var before bson.D
		err := c.FindOne(ctx, match).Decode(&before)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return 0, notFoundOrConflict(ctx, c, id)
		}
		if err != nil {
			return 0, err
		}
		if err := d.checkStatus(before, set, unset, actor); err != nil {
			return 0, err
		}
	}
	var after bson.D
	err := c.FindOneAndUpdate(ctx, match, update,
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&after)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return 0, notFoundOrConflict(ctx, c, id)
	}
	if err != nil {
		return 0, err
	}
	newVersion := versionOf(after)
	return newVersion, s.insertHistory(ctx, d, id, newVersion, "update", now, actor, run, after, append(topLevelKeys(set), unset...))
}

// DeleteVersioned removes the document if its version is still
// expectedVersion, and writes a "delete" history entry with its last state.
// For master data, prefer deactivating (active: false) over deleting.
func (s *Store) DeleteVersioned(ctx context.Context, coll string, id any, expectedVersion int64, actor string) error {
	d, err := s.versioned(coll, actor)
	if err != nil {
		return err
	}
	now := nowMillis()
	err = s.inTransaction(ctx, func(ctx context.Context) error {
		return s.deleteOne(ctx, d, id, expectedVersion, now, actor)
	})
	if err != nil {
		return fmt.Errorf("delete %s %v: %w", coll, id, err)
	}
	return nil
}

// deleteOne is the body of DeleteVersioned, inside a transaction.
func (s *Store) deleteOne(ctx context.Context, d Collection, id any, expectedVersion int64, now time.Time, actor string) error {
	return s.deleteOneRun(ctx, d, id, expectedVersion, now, actor, "")
}

// deleteOneRun is deleteOne by the workflow run run ("": none).
func (s *Store) deleteOneRun(ctx context.Context, d Collection, id any, expectedVersion int64, now time.Time, actor, run string) error {
	c := s.db.Collection(d.Name)
	var before bson.D
	err := c.FindOneAndDelete(ctx, bson.D{e("_id", id), e("version", expectedVersion)}).Decode(&before)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return notFoundOrConflict(ctx, c, id)
	}
	if err != nil {
		return err
	}
	return s.insertHistory(ctx, d, id, versionOf(before)+1, "delete", now, actor, run, before, nil)
}

func (s *Store) versioned(coll, actor string) (Collection, error) {
	d, ok := s.defs[coll]
	if !ok || (!d.History && !d.Versioned) {
		return d, fmt.Errorf("%w: %s", ErrNotVersioned, coll)
	}
	if actor == "" {
		return d, fmt.Errorf("%s: actor is required", coll)
	}
	return d, nil
}

func (s *Store) inTransaction(ctx context.Context, fn func(ctx context.Context) error) error {
	sess, err := s.db.Client().StartSession()
	if err != nil {
		return err
	}
	defer sess.EndSession(context.WithoutCancel(ctx))
	var changes []LogObject // of the last try
	// WithTransaction retries the whole function on transient errors, so fn
	// must not have side effects outside the database.
	_, err = sess.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		changes = nil
		return nil, fn(context.WithValue(ctx, pendingKey{}, &changes))
	})
	if l := changeLogOf(ctx); err == nil && l != nil && len(changes) > 0 {
		l.Changed(changes)
	}
	return err
}

func notFoundOrConflict(ctx context.Context, c *mongo.Collection, id any) error {
	n, err := c.CountDocuments(ctx, bson.D{e("_id", id)}, options.Count().SetLimit(1))
	if err != nil {
		return err
	}
	if n > 0 {
		return ErrVersionConflict
	}
	return ErrNotFound
}

func (s *Store) insertHistory(ctx context.Context, d Collection, id any, version int64, op string, at time.Time, actor, run string, state bson.D, changed []string) error {
	noteChange(ctx, d.Name, id, op, version, state)
	if !d.History {
		return nil
	}
	entry := historyEntry(id, version, op, at, actor, state, d.HistoryExclude, changed)
	if run != "" {
		entry = append(entry, e(HistoryWorkflowRun, run))
	}
	entry = addRequestID(ctx, entry)
	if _, err := s.db.Collection(d.Name+historySuffix).InsertOne(ctx, entry); err != nil {
		return fmt.Errorf("write history: %w", err)
	}
	return nil
}

// historyEntry builds a history document. data is the state without _id and
// without excluded fields. Excluded fields that this change set are listed
// in "redacted" (name only, never the value).
func historyEntry(id any, version int64, op string, at time.Time, actor string, state bson.D, exclude, changed []string) bson.D {
	data := bson.D{}
	for _, f := range state {
		if f.Key != "_id" && !slices.Contains(exclude, f.Key) {
			data = append(data, f)
		}
	}
	entry := bson.D{
		e("docId", id),
		e("version", version),
		e("op", op),
		e("changedAt", at),
		e("changedBy", actor),
		e("data", data),
	}
	var redacted bson.A
	for _, x := range exclude {
		if slices.Contains(changed, x) {
			redacted = append(redacted, x)
		}
	}
	if len(redacted) > 0 {
		entry = append(entry, e("redacted", redacted))
	}
	return entry
}

// HistoryWorkflowRun is the field of a history entry that names the
// workflow run (workflow.run) whose system action made the change.
const HistoryWorkflowRun = "workflowRun"

// topLevelKeys returns the first path segment of each key ("a.b" → "a").
func topLevelKeys(d bson.D) []string {
	keys := make([]string, 0, len(d))
	for _, f := range d {
		top, _, _ := strings.Cut(f.Key, ".")
		keys = append(keys, top)
	}
	return keys
}
