package list

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// DeleteRequest deletes the document id, if it is still at version.
type DeleteRequest struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

// Use is a reference that keeps a document from being deleted.
type Use struct {
	Title string `json:"title"`
	// Count is how many documents refer to it (at most maxUseCount).
	Count int64 `json:"count"`
}

// maxUseCount bounds the counting of references.
const maxUseCount = 1000

// InUseError: the document is still referred to (List.References).
type InUseError struct {
	Uses []Use
}

func (e *InUseError) Error() string {
	parts := make([]string, len(e.Uses))
	for i, u := range e.Uses {
		parts[i] = fmt.Sprintf("%d %s", u.Count, u.Title)
	}
	return "still in use by " + strings.Join(parts, ", ")
}

// Delete removes a document for good, with its comments and attached files;
// the history keeps the last state of all of them.
// A document that other documents still refer to is not deleted.
//
// Errors: *InUseError, store.ErrVersionConflict, store.ErrNotFound, ErrLocked,
// ErrLastAdmin.
//
// The reference check runs just before the delete, not in its transaction:
// a reference added in between is not caught. That is acceptable for
// master data, which is rarely deleted; it needs a lock or a check inside
// the transaction once deletes become frequent.
func (en *Engine) Delete(ctx context.Context, l *List, req DeleteRequest, actor string) error {
	if l.Derived || l.ReadOnly {
		return store.ErrNotFound
	}
	oid, err := bson.ObjectIDFromHex(req.ID)
	if err != nil {
		return store.ErrNotFound
	}
	var doc bson.D
	fields := bson.D{{Key: l.Key, Value: 1}, {Key: "version", Value: 1}}
	for _, f := range []string{l.scopeField(), l.WarehouseField} {
		if f != "" && !hasKey(fields, f) {
			fields = append(fields, bson.E{Key: f, Value: 1})
		}
	}
	for _, ref := range l.References {
		for _, here := range ref.With {
			if !hasKey(fields, here) {
				fields = append(fields, bson.E{Key: here, Value: 1})
			}
		}
	}
	err = en.s.DB().Collection(l.Collection).FindOne(ctx, bson.D{{Key: "_id", Value: oid}},
		options.FindOne().SetProjection(fields)).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return store.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("list %s delete %s: %w", l.ID, req.ID, err)
	}
	if !l.inScope(ctx, l.encode(doc)) {
		return store.ErrNotFound
	}
	if toInt64(lookup(doc, "version")) != req.Version {
		return store.ErrVersionConflict
	}
	if err := en.checkLocks(ctx, l, oid, true); err != nil {
		return err
	}
	if l.guard != nil {
		if err := l.guard(ctx, en.s.DB(), oid, nil, true); err != nil {
			return err
		}
	}
	if key := lookup(doc, l.Key); key != nil {
		var uses []Use
		for _, ref := range l.References {
			if ref.Siblings {
				continue
			}
			filter := bson.D{{Key: ref.Field, Value: key}}
			for _, there := range slices.Sorted(maps.Keys(ref.With)) {
				filter = append(filter, bson.E{Key: there, Value: lookup(doc, ref.With[there])})
			}
			n, err := en.s.DB().Collection(ref.Collection).CountDocuments(ctx, filter, options.Count().SetLimit(maxUseCount))
			if err != nil {
				return fmt.Errorf("list %s delete %s: count %s: %w", l.ID, req.ID, ref.Collection, err)
			}
			if n > 0 {
				uses = append(uses, Use{Title: ref.Title, Count: n})
			}
		}
		if len(uses) > 0 {
			return &InUseError{Uses: uses}
		}
	}
	last, err := en.row(ctx, l, req.ID)
	if err != nil {
		return err
	}
	if err := en.s.DeleteRecord(ctx, store.RecordRef{List: l.ID, Collection: l.Collection, ID: oid}, req.Version, actor); err != nil {
		return err
	}
	en.afterDelete(ctx, l, oid, last, actor)
	return nil
}

// afterDelete starts the runs of the delete triggers of l for the record id
// (last: its last state), and advances the runs it concerns
// (workflow_engine.go). Errors are logged: the delete is done.
func (en *Engine) afterDelete(ctx context.Context, l *List, id bson.ObjectID, last Row, actor string) {
	_, ops, err := en.newRuns(ctx, l, store.EventDelete, id, nil, last, actor)
	if err == nil && len(ops) > 0 {
		err = en.s.WriteVersioned(ctx, ops, actor)
	}
	if err != nil {
		slog.WarnContext(ctx, "workflow: runs of a delete", "list", l.ID, "id", id.Hex(), "err", err)
	}
	en.afterWrite(ctx, l, id, last, newCall())
}
