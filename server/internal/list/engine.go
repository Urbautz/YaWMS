package list

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Engine runs lists on MongoDB. Reads go to the database directly; writes
// and deletes only through the store's versioned methods, so every change
// gets its history entry (delete.go, history.go).
type Engine struct {
	s *store.Store
}

// NewEngine returns an Engine on the store's database.
func NewEngine(s *store.Store) *Engine { return &Engine{s: s} }

// Query runs a list request. Errors: *FilterError for an invalid request.
func (en *Engine) Query(ctx context.Context, l *List, q Query) (Result, error) {
	c, err := l.Compile(q)
	if err != nil {
		return Result{}, err
	}
	cur, err := en.s.DB().Collection(l.source(c.History)).Aggregate(ctx, c.Pipeline)
	if err != nil {
		return Result{}, fmt.Errorf("list %s: %w", l.ID, err)
	}
	var out []facetResult
	if err := cur.All(ctx, &out); err != nil {
		return Result{}, fmt.Errorf("list %s: %w", l.ID, err)
	}
	if len(out) == 0 {
		return l.decodeResult(c, facetResult{}), nil
	}
	return l.decodeResult(c, out[0]), nil
}

// Values returns the distinct values of a field with their counts.
func (en *Engine) Values(ctx context.Context, l *List, q ValuesQuery) ([]Value, error) {
	p, f, err := l.CompileValues(q)
	if err != nil {
		return nil, err
	}
	loc, _ := location(q.TimeZone) // checked by CompileValues
	cur, err := en.s.DB().Collection(l.source(q.AsOf != "")).Aggregate(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("list %s values: %w", l.ID, err)
	}
	var docs []bson.D
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("list %s values: %w", l.ID, err)
	}
	out := make([]Value, 0, len(docs))
	for _, d := range docs {
		out = append(out, Value{Value: encodeKey(f, lookup(d, "_id"), loc), Count: toInt64(lookup(d, "count"))})
	}
	return out, nil
}

// Row returns one document by its id (hex). Errors: store.ErrNotFound.
func (en *Engine) Row(ctx context.Context, l *List, id string) (Row, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, store.ErrNotFound
	}
	var d bson.D
	err = en.s.DB().Collection(l.Collection).FindOne(ctx, bson.D{{Key: "_id", Value: oid}},
		options.FindOne().SetProjection(l.projection())).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("list %s row %s: %w", l.ID, id, err)
	}
	return EncodeRow(d), nil
}

// Save creates or changes a document and returns it as saved. Errors:
// *ValidationError, store.ErrVersionConflict, store.ErrNotFound.
func (en *Engine) Save(ctx context.Context, l *List, req SaveRequest, actor string) (Row, error) {
	create := req.ID == ""
	ch, err := l.Validate(req.Values, create)
	if err != nil {
		return nil, err
	}
	if err := en.checkReferences(ctx, l, ch.Set); err != nil {
		return nil, err
	}
	if create {
		id, err := en.s.InsertVersioned(ctx, l.Collection, ch.Set, actor)
		if err != nil {
			return nil, en.writeError(l, ch.Set, err)
		}
		return en.Row(ctx, l, id.(bson.ObjectID).Hex())
	}

	oid, err := bson.ObjectIDFromHex(req.ID)
	if err != nil {
		return nil, store.ErrNotFound
	}
	if len(ch.Set) == 0 && len(ch.Unset) == 0 {
		// Nothing changed: no new version. The document must still be the
		// version the client edited.
		row, err := en.Row(ctx, l, req.ID)
		if err != nil {
			return nil, err
		}
		if v, _ := row["version"].(int64); v != req.Version {
			return nil, store.ErrVersionConflict
		}
		return row, nil
	}
	if _, err := en.s.UpdateVersionedUnset(ctx, l.Collection, oid, req.Version, ch.Set, ch.Unset, actor); err != nil {
		return nil, en.writeError(l, ch.Set, err)
	}
	return en.Row(ctx, l, req.ID)
}

// checkReferences refuses values of RefersTo fields that name no document
// of the list referred to. Like the reference check of Delete, it runs
// before the write, not in its transaction (see there).
func (en *Engine) checkReferences(ctx context.Context, l *List, set bson.D) error {
	errs := map[string]string{}
	for _, e := range set {
		f, ok := l.Field(e.Key)
		if !ok || f.RefersTo == "" {
			continue
		}
		target, ok := Get(f.RefersTo)
		if !ok {
			return fmt.Errorf("list %s: field %s refers to unknown list %s", l.ID, f.Name, f.RefersTo)
		}
		n, err := en.s.DB().Collection(target.Collection).CountDocuments(ctx,
			bson.D{{Key: target.Key, Value: e.Value}}, options.Count().SetLimit(1))
		if err != nil {
			return fmt.Errorf("list %s: check %s: %w", l.ID, f.Name, err)
		}
		if n == 0 {
			errs[f.Name] = ReasonNoReference
		}
	}
	if len(errs) > 0 {
		return &ValidationError{Fields: errs}
	}
	return nil
}

// writeError maps database errors of a save to what the user can fix.
func (en *Engine) writeError(l *List, set bson.D, err error) error {
	if mongo.IsDuplicateKeyError(err) {
		field := ""
		for _, u := range l.Unique {
			if slices.ContainsFunc(set, func(e bson.E) bool { return e.Key == u }) {
				field = u
				break
			}
		}
		return &ValidationError{Fields: map[string]string{field: ReasonDuplicate}}
	}
	var we mongo.WriteException
	if errors.As(err, &we) {
		for _, e := range we.WriteErrors {
			if e.Code == 121 { // DocumentValidationFailure
				return &ValidationError{Fields: map[string]string{"": ReasonRejected}}
			}
		}
	}
	var ce mongo.CommandError
	if errors.As(err, &ce) && ce.Code == 121 {
		return &ValidationError{Fields: map[string]string{"": ReasonRejected}}
	}
	return err
}
