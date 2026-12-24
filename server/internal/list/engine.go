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
	q.scope = l.scopeFilter(ctx)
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
	q.scope = l.scopeFilter(ctx)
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

// Row returns one document by its id (hex). Errors: store.ErrNotFound, also
// for a document of a company that ctx may not see (scope.go).
func (en *Engine) Row(ctx context.Context, l *List, id string) (Row, error) {
	row, err := en.row(ctx, l, id)
	if err == nil && !l.inScope(ctx, row) {
		return nil, store.ErrNotFound
	}
	return row, err
}

// row is Row without the scope.
func (en *Engine) row(ctx context.Context, l *List, id string) (Row, error) {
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
	return l.encode(d), nil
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
	return l.encode(docs[0]), nil
}

// ErrLocked: the document is locked (List.Locks) against the change or the
// delete.
var ErrLocked = errors.New("the record is locked")

// Save creates or changes a document and returns it as saved, with the
// secret of a new document, if its list has one (List.onCreate). Errors:
// *ValidationError, store.ErrVersionConflict, store.ErrNotFound (also for a
// derived list, which has nothing to save), ErrLocked.
func (en *Engine) Save(ctx context.Context, l *List, req SaveRequest, actor string) (Row, string, error) {
	if l.Derived {
		return nil, "", store.ErrNotFound
	}
	create := req.ID == ""
	ch, err := l.Validate(req.Values, create)
	if err != nil {
		return nil, "", err
	}
	if err := en.checkReferences(ctx, l, ch.Set); err != nil {
		return nil, "", err
	}
	if create {
		if err := en.verify(ctx, l, bson.ObjectID{}, Row{}, ch); err != nil {
			return nil, "", err
		}
		set, secret := ch.Set, ""
		if l.onCreate != nil {
			more, s, err := l.onCreate()
			if err != nil {
				return nil, "", err
			}
			set, secret = append(slices.Clone(set), more...), s
		}
		id, err := en.s.InsertVersioned(ctx, l.Collection, nest(set), actor)
		if err != nil {
			return nil, "", en.writeError(l, ch.Set, err)
		}
		// Not limited to ctx's companies: a new company is not yet one of them.
		row, err := en.row(ctx, l, id.(bson.ObjectID).Hex())
		return row, secret, err
	}

	oid, err := bson.ObjectIDFromHex(req.ID)
	if err != nil {
		return nil, "", store.ErrNotFound
	}
	// Only a document ctx may see; unchanged: it must still be the version
	// the client edited.
	row, err := en.Row(ctx, l, req.ID)
	if err != nil {
		return nil, "", err
	}
	if len(ch.Set) == 0 && len(ch.Unset) == 0 {
		if v, _ := row["version"].(int64); v != req.Version {
			return nil, "", store.ErrVersionConflict
		}
		return row, "", nil
	}
	if err := en.checkLocks(ctx, l, oid, false); err != nil {
		return nil, "", err
	}
	if l.guard != nil {
		if err := l.guard(ctx, en.s.DB(), oid, ch.Set, false); err != nil {
			return nil, "", err
		}
	}
	if err := en.verify(ctx, l, oid, row, ch); err != nil {
		return nil, "", err
	}
	if _, err := en.s.UpdateVersionedUnset(ctx, l.Collection, oid, req.Version, ch.Set, ch.Unset, actor); err != nil {
		return nil, "", en.writeError(l, ch.Set, err)
	}
	row, err = en.Row(ctx, l, req.ID)
	return row, "", err
}

// verify runs the list's verify on row, the record as it is (empty for a new
// one), with the changes ch: a *ValidationError if it refuses them.
func (en *Engine) verify(ctx context.Context, l *List, id bson.ObjectID, row Row, ch Changes) error {
	if l.verify == nil {
		return nil
	}
	errs, err := l.verify(ctx, en.s.DB(), id, row.with(ch))
	if err != nil {
		return fmt.Errorf("list %s: verify: %w", l.ID, err)
	}
	if len(errs) > 0 {
		return &ValidationError{Fields: errs}
	}
	return nil
}

// checkLocks returns ErrLocked if the document id is locked against a
// change, or with deleting against its delete. The fields of locks never
// change through the list (keys, read-only fields), so this need not run in
// the transaction of the write.
func (en *Engine) checkLocks(ctx context.Context, l *List, id bson.ObjectID, deleting bool) error {
	var or bson.A
	for _, lk := range l.Locks {
		if deleting || !lk.DeleteOnly {
			or = append(or, bson.D{{Key: lk.Field, Value: bson.D{{Key: "$in", Value: lk.Values}}}})
		}
	}
	if len(or) == 0 {
		return nil
	}
	n, err := en.s.DB().Collection(l.Collection).CountDocuments(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "$or", Value: or}}, options.Count().SetLimit(1))
	if err != nil {
		return fmt.Errorf("list %s: check locks of %s: %w", l.ID, id.Hex(), err)
	}
	if n > 0 {
		return ErrLocked
	}
	return nil
}

// ActionRequest runs an action on the document ID, if it is still at Version.
type ActionRequest struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

// Action runs the action name on a document and returns the document
// afterwards, with the secret the action gave, if any. Errors:
// store.ErrNotFound (also for an unknown action), store.ErrVersionConflict,
// ErrLocked.
func (en *Engine) Action(ctx context.Context, l *List, name string, req ActionRequest, actor string) (Row, string, error) {
	a, ok := l.Action(name)
	oid, err := bson.ObjectIDFromHex(req.ID)
	if !ok || err != nil {
		return nil, "", store.ErrNotFound
	}
	if _, err := en.Row(ctx, l, req.ID); err != nil {
		return nil, "", err
	}
	if err := en.checkLocks(ctx, l, oid, false); err != nil {
		return nil, "", err
	}
	secret, err := a.run(ctx, en.s, oid, req.Version, actor)
	if err != nil {
		return nil, "", err
	}
	row, err := en.Row(ctx, l, req.ID)
	return row, secret, err
}

// checkReferences refuses values of RefersTo fields that name no document
// of the list referred to (in a codes field: every one of its codes, but
// "*"). Like the reference check of Delete, it runs before the write, not in
// its transaction (see there).
func (en *Engine) checkReferences(ctx context.Context, l *List, set bson.D) error {
	errs := map[string]string{}
	for _, e := range set {
		f, ok := l.Field(e.Key)
		if !ok || f.RefersTo == "" {
			continue
		}
		target, ok := en.cat.Get(f.RefersTo)
		codes := bson.A{e.Value}
		if f.Type == TypeCodes {
			given := codeList(e.Value)
			codes = slices.DeleteFunc(slices.Clone(given), func(c any) bool { return c == store.AccessAll && f.All })
			if len(codes) < len(given) && ok && !target.mayAll(ctx) {
				errs[f.Name] = ReasonFiltered // all of them: only who may see all
				continue
			}
			if len(codes) == 0 {
				continue
			}
		}
		if !ok { // a disabled individual collection
			errs[f.Name] = ReasonNoReference
			continue
		}
		// exists: every code names a document (codes are unique).
		exists := func(filter bson.D) (bool, error) {
			n, err := en.s.DB().Collection(target.Collection).CountDocuments(ctx, filter)
			if err != nil {
				return false, fmt.Errorf("list %s: check %s: %w", l.ID, f.Name, err)
			}
			return n >= int64(len(codes)), nil
		}
		key := bson.D{{Key: target.Key, Value: bson.D{{Key: "$in", Value: codes}}}}
		scope := target.scopeFilter(ctx)
		found, err := exists(and(key, f.targetFilter, scope))
		if err != nil {
			return err
		}
		if found {
			continue
		}
		errs[f.Name] = ReasonNoReference
		if len(f.targetFilter) > 0 || len(scope) > 0 {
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

// codeList returns the values of a codes field, parsed (bson.A) or its
// default ([]string), as a new slice.
func codeList(v any) bson.A {
	out := bson.A{}
	switch x := v.(type) {
	case bson.A:
		out = append(out, x...)
	case []string:
		for _, s := range x {
			out = append(out, s)
		}
	}
	return out
}

// Target is a document that a reference field may name.
type Target struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// Bounds of the documents a targets request returns: by default (the
// suggestions while typing), and at most (a picker that lists them).
const (
	maxTargets     = 50
	MaxPickTargets = 500
)

// Targets returns the documents that the reference field name of l may get
// and whose code or name contains search, by code, at most maxTargets.
// Documents that are inactive are not offered. Errors: *FilterError if it is
// no such field.
func (en *Engine) Targets(ctx context.Context, l *List, name, search string) ([]Target, error) {
	return en.TargetsN(ctx, l, name, search, maxTargets)
}

// TargetsN is Targets with at most limit documents (1 to MaxPickTargets;
// else maxTargets).
func (en *Engine) TargetsN(ctx context.Context, l *List, name, search string, limit int) ([]Target, error) {
	if limit <= 0 || limit > MaxPickTargets {
		limit = maxTargets
	}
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
	cur, err := en.s.DB().Collection(target.Collection).Find(ctx, and(f.targetFilter, target.scopeFilter(ctx), match, active),
		options.Find().SetSort(bson.D{{Key: target.Key, Value: 1}}).SetLimit(int64(limit)).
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
