package list

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Engine runs lists on MongoDB. Reads go to the database directly; writes
// and deletes only through the store's versioned methods, so every change
// gets its history entry (delete.go, history.go).
type Engine struct {
	s   *store.Store
	cat *Catalog
}

// NewEngine returns an Engine for the lists of cat on the store's database.
func NewEngine(s *store.Store, cat *Catalog) *Engine { return &Engine{s: s, cat: cat} }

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
	if l.Derived {
		return en.derivedRow(ctx, l, oid)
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

// derivedRow is Row for a list with stages.
func (en *Engine) derivedRow(ctx context.Context, l *List, id bson.ObjectID) (Row, error) {
	p := append(slices.Clone(l.stages),
		bson.D{{Key: "$match", Value: bson.D{{Key: "_id", Value: id}}}},
		bson.D{{Key: "$project", Value: l.projection()}})
	cur, err := en.s.DB().Collection(l.Collection).Aggregate(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("list %s row %s: %w", l.ID, id.Hex(), err)
	}
	var docs []bson.D
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("list %s row %s: %w", l.ID, id.Hex(), err)
	}
	if len(docs) == 0 {
		return nil, store.ErrNotFound
	}
	return EncodeRow(docs[0]), nil
}

// Save creates or changes a document and returns it as saved. Errors:
// *ValidationError, store.ErrVersionConflict, store.ErrNotFound (also for a
// derived list, which has nothing to save).
func (en *Engine) Save(ctx context.Context, l *List, req SaveRequest, actor string) (Row, error) {
	if l.Derived {
		return nil, store.ErrNotFound
	}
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
		target, ok := en.cat.Get(f.RefersTo)
		if !ok { // a disabled individual collection
			errs[f.Name] = ReasonNoReference
			continue
		}
		exists := func(filter bson.D) (bool, error) {
			n, err := en.s.DB().Collection(target.Collection).CountDocuments(ctx, filter, options.Count().SetLimit(1))
			if err != nil {
				return false, fmt.Errorf("list %s: check %s: %w", l.ID, f.Name, err)
			}
			return n > 0, nil
		}
		key := bson.D{{Key: target.Key, Value: e.Value}}
		found, err := exists(and(key, f.targetFilter))
		if err != nil {
			return err
		}
		if found {
			continue
		}
		errs[f.Name] = ReasonNoReference
		if len(f.targetFilter) > 0 {
			if found, err = exists(key); err != nil {
				return err
			} else if found {
				errs[f.Name] = ReasonFiltered
			}
		}
	}
	if len(errs) > 0 {
		return &ValidationError{Fields: errs}
	}
	return nil
}

// Target is a document that a reference field may name.
type Target struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// maxTargets bounds the documents a targets request returns.
const maxTargets = 50

// Targets returns the documents that the reference field name of l may get
// and whose code or name contains search, by code. Documents that are
// inactive are not offered. Errors: *FilterError if it is no such field.
func (en *Engine) Targets(ctx context.Context, l *List, name, search string) ([]Target, error) {
	out := []Target{}
	f, ok := l.Field(name)
	if !ok || f.RefersTo == "" || f.ReadOnly {
		return nil, &FilterError{Path: []int{}, Field: name, Reason: ReasonUnknownField}
	}
	target, ok := en.cat.Get(f.RefersTo)
	if !ok {
		return out, nil
	}
	if len([]rune(search)) > maxSearchLen {
		return nil, &FilterError{Path: []int{}, Field: name, Reason: ReasonSearch}
	}
	var match, active bson.D
	if search != "" {
		re := bson.Regex{Pattern: LikePattern(search), Options: "i"}
		match = bson.D{{Key: "$or", Value: bson.A{bson.D{{Key: target.Key, Value: re}}, bson.D{{Key: target.Label, Value: re}}}}}
	}
	if a, ok := target.Field("active"); ok && a.Type == TypeBool {
		active = bson.D{{Key: "active", Value: bson.D{{Key: "$ne", Value: false}}}}
	}
	cur, err := en.s.DB().Collection(target.Collection).Find(ctx, and(f.targetFilter, match, active),
		options.Find().SetSort(bson.D{{Key: target.Key, Value: 1}}).SetLimit(maxTargets).
			SetProjection(bson.D{{Key: target.Key, Value: 1}, {Key: target.Label, Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list %s targets of %s: %w", l.ID, name, err)
	}
	var docs []bson.D
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("list %s targets of %s: %w", l.ID, name, err)
	}
	for _, d := range docs {
		code, _ := lookup(d, target.Key).(string)
		label, _ := lookup(d, target.Label).(string)
		out = append(out, Target{Code: code, Name: label})
	}
	return out, nil
}

// writeError maps database errors of a save to what the user can fix.
func (en *Engine) writeError(l *List, set bson.D, err error) error {
	var se *store.StatusError
	if errors.As(err, &se) {
		reason := ReasonTransition
		if se.From == "" {
			reason = ReasonInitial
		}
		return &ValidationError{Fields: map[string]string{se.Field: reason}}
	}
	if mongo.IsDuplicateKeyError(err) {
		// The index in the message names the field; else the first unique field written.
		field := ""
		for _, u := range l.Unique {
			if strings.Contains(err.Error(), store.UniqueIndexName(u)+" ") {
				field = u
				break
			}
		}
		for _, u := range l.Unique {
			if field == "" && slices.ContainsFunc(set, func(e bson.E) bool { return e.Key == u }) {
				field = u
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
