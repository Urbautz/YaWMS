package list

import (
	"context"
	"encoding/json"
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
	// rules are the plausibility rules (rules.go).
	rules *ruleSet
	// workflows are the triggers and steps of the workflows (workflow_engine.go).
	workflows *workflowSet
}

// NewEngine returns an Engine for the lists of cat on the store's database.
func NewEngine(s *store.Store, cat *Catalog) *Engine {
	return &Engine{s: s, cat: cat, rules: &ruleSet{}, workflows: &workflowSet{}}
}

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
	res := l.decodeResult(c, out[0])
	if err := en.addCurrencies(ctx, l, res.Rows); err != nil {
		return Result{}, err
	}
	return res, nil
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
	row := l.encode(d)
	if err := en.addCurrencies(ctx, l, []Row{row}); err != nil {
		return nil, err
	}
	return row, nil
}

// addCurrencies gives the rows of l the currencies of the companies its
// amount fields name (Field.CurrencyOf), under CurrencyKey: what the client
// shows the amounts in. A company that does not exist (any more) gives none.
func (en *Engine) addCurrencies(ctx context.Context, l *List, rows []Row) error {
	var refs []string
	for _, f := range l.Fields {
		if f.CurrencyOf != "" && !slices.Contains(refs, f.CurrencyOf) {
			refs = append(refs, f.CurrencyOf)
		}
	}
	if len(refs) == 0 || len(rows) == 0 {
		return nil
	}
	codes := bson.A{}
	for _, r := range rows {
		for _, ref := range refs {
			if c, ok := r[ref].(string); ok && !slices.Contains(codes, any(c)) {
				codes = append(codes, c)
			}
		}
	}
	var docs []struct {
		Code     string `bson:"code"`
		Currency string `bson:"currency"`
	}
	cur, err := en.s.DB().Collection(store.CollCompany).Find(ctx, bson.D{{Key: "code", Value: bson.D{{Key: "$in", Value: codes}}}},
		options.Find().SetProjection(bson.D{{Key: "code", Value: 1}, {Key: "currency", Value: 1}}))
	if err != nil {
		return fmt.Errorf("list %s: currencies: %w", l.ID, err)
	}
	if err := cur.All(ctx, &docs); err != nil {
		return fmt.Errorf("list %s: currencies: %w", l.ID, err)
	}
	currency := make(map[string]string, len(docs))
	for _, d := range docs {
		currency[d.Code] = d.Currency
	}
	for _, r := range rows {
		for _, ref := range refs {
			if c, ok := currency[fmt.Sprint(r[ref])]; ok && c != "" {
				r[CurrencyKey(ref)] = c
			}
		}
	}
	return nil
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
// secret of a new document, if its list has one (List.onCreate). The
// workflow runs the change starts are written with it, and the runs it
// concerns advance afterwards (workflow_engine.go). Errors:
// *ValidationError, *WarningError, store.ErrVersionConflict,
// store.ErrNotFound (also for a derived or read-only list, which has
// nothing to save), ErrLocked.
func (en *Engine) Save(ctx context.Context, l *List, req SaveRequest, actor string) (Row, string, error) {
	if l.Derived || l.ReadOnly {
		return nil, "", store.ErrNotFound
	}
	if req.ID == "" {
		return en.create(ctx, l, req, actor, "", newCall(), false)
	}
	ch, err := l.Validate(req.Values, false)
	if err != nil {
		return nil, "", err
	}
	if err := en.checkReferences(ctx, l, ch.Set); err != nil {
		return nil, "", err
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
	l.applyShownIf(row, &ch, false)
	l.dropEmptyGroups(row, &ch)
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
	if err := en.verify(ctx, l, oid, row, ch, req); err != nil {
		return nil, "", err
	}
	if l.onSave != nil {
		ch = l.onSave(Changes{Set: slices.Clone(ch.Set), Unset: slices.Clone(ch.Unset)}, false)
	}
	if err := en.change(ctx, l, oid, row, req.Version, ch, actor, "", newCall()); err != nil {
		return nil, "", err
	}
	row, err = en.Row(ctx, l, req.ID)
	return row, "", err
}

// create creates a record of l with the values of req: the save of a new
// record, with the runs it starts, which are advanced afterwards. run is the
// workflow run whose step creates it, if one does (its history names it),
// with call; confirmed: warnings count as confirmed.
func (en *Engine) create(ctx context.Context, l *List, req SaveRequest, actor, run string, call *wfCall, confirmed bool) (Row, string, error) {
	if l.NoCreate {
		return nil, "", store.ErrNotFound
	}
	ch, err := l.Validate(req.Values, true)
	if err != nil {
		return nil, "", err
	}
	l.applyShownIf(Row{}, &ch, true)
	if err := en.checkReferences(ctx, l, ch.Set); err != nil {
		return nil, "", err
	}
	if l.inherit != nil {
		if ch.Set, err = l.inherit(ctx, en.s.DB(), ch.Set); err != nil {
			return nil, "", fmt.Errorf("list %s: %w", l.ID, err)
		}
	}
	var we *WarningError
	if err := en.verify(ctx, l, bson.ObjectID{}, Row{}, ch, req); err != nil && !(confirmed && errors.As(err, &we)) {
		return nil, "", err
	}
	set, secret := ch.Set, ""
	if l.onSave != nil {
		set = l.onSave(Changes{Set: slices.Clone(set)}, true).Set
	}
	if l.onCreate != nil {
		more, s, err := l.onCreate()
		if err != nil {
			return nil, "", err
		}
		set, secret = append(slices.Clone(set), more...), s
	}
	id := bson.NewObjectID()
	codes, runOps, err := en.newRuns(ctx, l, store.EventCreate, id, nil, Row{"id": id.Hex()}.with(Changes{Set: set}), actor)
	if err != nil {
		return nil, "", fmt.Errorf("list %s: %w", l.ID, err)
	}
	if len(codes) > 0 {
		set = append(slices.Clone(set), bson.E{Key: store.WorkflowRunsField, Value: withRuns(nil, codes)})
	}
	ops := append([]store.VersionedOp{{Coll: l.Collection, Insert: nest(append(bson.D{{Key: "_id", Value: id}}, set...)), Run: run}}, runOps...)
	if err := en.s.WriteVersioned(ctx, ops, actor); err != nil {
		return nil, "", en.writeError(l, ch.Set, err)
	}
	// Not limited to ctx's companies: a new company is not yet one of them.
	row, err := en.row(ctx, l, id.Hex())
	if err == nil {
		en.afterWrite(ctx, l, id, row, call)
	}
	return row, secret, err
}

// applyShownIf removes the values of the fields that are used only while a
// bool field is true or a choice field has certain values (Field.ShownIf,
// ShownFor), where that is not so after the changes ch to row (the record
// as it is; empty for a new one): they are not set, and those the record
// has are removed. A field that depends on one removed so goes too (fields
// come after the one they depend on).
func (l *List) applyShownIf(row Row, ch *Changes, create bool) {
	state := row.with(*ch)
	for i := range l.Fields {
		f := &l.Fields[i]
		if f.inUse(state) {
			continue
		}
		delete(state, f.Name)
		ch.Set = slices.DeleteFunc(ch.Set, func(e bson.E) bool { return e.Key == f.Name })
		if _, has := row[f.Name]; has && !create && !slices.Contains(ch.Unset, f.Name) {
			ch.Unset = append(ch.Unset, f.Name)
		}
	}
}

// inUse reports whether f is used in the record state: always, unless it
// depends on another field (ShownIf) that is not true or has none of the
// values ShownFor.
func (f *Field) inUse(state Row) bool {
	switch {
	case f.ShownIf == "":
		return true
	case len(f.ShownFor) > 0:
		v, ok := state[f.ShownIf].(string)
		return ok && slices.Contains(f.ShownFor, v)
	default:
		return state[f.ShownIf] == true
	}
}

// dropEmptyGroups removes an embedded object as a whole (e.g. net, the
// measures) where the changes ch remove the last of its fields: so that no
// empty object is left, which its schema may refuse. Objects with parts the
// list leaves out (List.Omitted) are not touched.
func (l *List) dropEmptyGroups(row Row, ch *Changes) {
	state := row.with(*ch)
	groups := map[string]bool{}
	for _, name := range ch.Unset {
		if top, _, ok := strings.Cut(name, "."); ok {
			groups[top] = true
		}
	}
	for g := range groups {
		if slices.ContainsFunc(l.Omitted, func(o string) bool { return strings.HasPrefix(o, g+".") }) {
			continue
		}
		left := false
		for _, f := range l.Fields {
			if _, has := state[f.Name]; has && strings.HasPrefix(f.Name, g+".") {
				left = true
				break
			}
		}
		if left {
			continue
		}
		ch.Unset = append(slices.DeleteFunc(ch.Unset, func(n string) bool { return strings.HasPrefix(n, g+".") }), g)
	}
}

// verify runs the list's verify and then its plausibility rules (rules.go)
// on row, the record as it is (empty for a new one), with the changes ch: a
// *ValidationError if they refuse them, else a *WarningError for warnings
// that req does not confirm.
func (en *Engine) verify(ctx context.Context, l *List, id bson.ObjectID, row Row, ch Changes, req SaveRequest) error {
	r := row.with(ch)
	errs := l.checkExcludes(r, ch)
	merge := func(more map[string]string) {
		for k, v := range more {
			if _, ok := errs[k]; !ok {
				errs[k] = v
			}
		}
	}
	if l.verify != nil {
		more, err := l.verify(ctx, en.s.DB(), id, r)
		if err != nil {
			return fmt.Errorf("list %s: verify: %w", l.ID, err)
		}
		merge(more)
	}
	if l.verifyIn != nil {
		merge(l.verifyIn(en.cat, r))
	}
	if l.verifyWith != nil {
		more, err := l.verifyWith(ctx, en, id, r)
		if err != nil {
			return fmt.Errorf("list %s: verify: %w", l.ID, err)
		}
		merge(more)
	}
	broken, warnings, err := en.checkRules(ctx, l, r, req)
	if err != nil {
		return fmt.Errorf("list %s: %w", l.ID, err)
	}
	for _, v := range broken {
		if len(v.Fields) == 0 {
			merge(map[string]string{"": ReasonRule})
		}
		for _, f := range v.Fields {
			merge(map[string]string{f: ReasonRule})
		}
	}
	if len(errs) > 0 {
		return &ValidationError{Fields: errs, Rules: broken}
	}
	warnings = slices.DeleteFunc(warnings, func(v RuleViolation) bool { return slices.Contains(req.Confirmed, v.Code) })
	if len(warnings) > 0 {
		return &WarningError{Rules: warnings}
	}
	return nil
}

// checkExcludes returns the bool fields of r, as it would be saved, that are
// true together with one they exclude (Field.Excludes): the ones the save
// sets (ch), or both if it sets neither.
func (l *List) checkExcludes(r Row, ch Changes) map[string]string {
	errs := map[string]string{}
	for _, f := range l.Fields {
		for _, x := range f.Excludes {
			if r[f.Name] != true || r[x] != true {
				continue
			}
			setF, setX := hasKey(ch.Set, f.Name), hasKey(ch.Set, x)
			if setF || !setX {
				errs[f.Name] = ReasonExcludes
			}
			if setX || !setF {
				errs[x] = ReasonExcludes
			}
		}
	}
	return errs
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

// ActionRequest runs an action on the document ID, if it is still at Version,
// with the parameters of its dialog (Action.Dialog).
type ActionRequest struct {
	ID      string          `json:"id"`
	Version int64           `json:"version"`
	Params  json.RawMessage `json:"params,omitempty"`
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
	secret, err := a.run(ctx, en, oid, req.Version, req.Params, actor)
	if err != nil {
		return nil, "", err
	}
	// What it wrote may finish steps of the record's runs, or of those of
	// the records it is a relation of (workflow_engine.go).
	if after, err := en.row(ctx, l, req.ID); err == nil {
		en.afterWrite(ctx, l, oid, after, newCall())
	}
	row, err := en.Row(ctx, l, req.ID)
	if a.leaves && errors.Is(err, store.ErrNotFound) {
		return nil, secret, nil
	}
	return row, secret, err
}

// ActionData returns the data of the dialog of the action name for the
// document id (Action.Dialog). Errors: store.ErrNotFound, also for an action
// without a dialog, ErrLocked.
func (en *Engine) ActionData(ctx context.Context, l *List, name, id string) (any, error) {
	a, ok := l.Action(name)
	oid, err := bson.ObjectIDFromHex(id)
	if !ok || a.prepare == nil || err != nil {
		return nil, store.ErrNotFound
	}
	row, err := en.Row(ctx, l, id)
	if err != nil {
		return nil, err
	}
	if err := en.checkLocks(ctx, l, oid, false); err != nil {
		return nil, err
	}
	return a.prepare(ctx, en, row)
}

// checkReferences refuses values of RefersTo fields that name no document
// of the list referred to (in a codes field: every one of its codes, but
// "*"). Like the reference check of Delete, it runs before the write, not in
// its transaction (see there).
func (en *Engine) checkReferences(ctx context.Context, l *List, set bson.D) error {
	errs := map[string]string{}
	for _, e := range set {
		f, ok := l.Field(e.Key)
		if !ok {
			continue
		}
		if isTable(f.Type) {
			// The values of each sub-field that refers to a list, reported at the table.
			for i := range f.Fields {
				sf := &f.Fields[i]
				if sf.RefersTo == "" || errs[f.Name] != "" {
					continue
				}
				codes := bson.A{}
				rows, _ := e.Value.(bson.A)
				for _, r := range rows {
					if c := lookup(r.(bson.D), sf.Name); c != nil && !slices.Contains(codes, c) {
						codes = append(codes, c)
					}
				}
				if len(codes) == 0 {
					continue
				}
				reason, err := en.referenceReason(ctx, l, sf, codes)
				if err != nil {
					return err
				}
				if reason != "" {
					errs[f.Name] = reason
				}
			}
			continue
		}
		if f.RefersTo == "" {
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
		reason, err := en.referenceReason(ctx, l, f, codes)
		if err != nil {
			return err
		}
		if reason != "" {
			errs[f.Name] = reason
		}
	}
	if len(errs) > 0 {
		return &ValidationError{Fields: errs}
	}
	return nil
}

// referenceReason checks that every one of codes names a document that the
// reference field f (of l, or a sub-field of one of its tables) may name:
// "" if so, else ReasonNoReference, or ReasonFiltered where the document
// exists but the field's filter or the session's companies exclude it, or,
// for the warehouse of a record (WarehouseField), the session does not work
// in it.
func (en *Engine) referenceReason(ctx context.Context, l *List, f *Field, codes bson.A) (string, error) {
	target, ok := en.cat.Get(f.RefersTo)
	if !ok { // a disabled individual collection
		return ReasonNoReference, nil
	}
	if f.Name == l.WarehouseField {
		for _, c := range codes {
			if code, _ := c.(string); !inWarehouses(ctx, code) {
				return ReasonFiltered, nil
			}
		}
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
	if err != nil || found {
		return "", err
	}
	if len(f.targetFilter) > 0 || len(scope) > 0 {
		if found, err = exists(key); err != nil {
			return "", err
		} else if found {
			return ReasonFiltered, nil
		}
	}
	return ReasonNoReference, nil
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
	f, ok := l.fieldOrSub(name)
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
	var here bson.D // the warehouse of a record: one the session works in
	if ws, limited := warehousesOf(ctx); limited && name == l.WarehouseField {
		here = bson.D{{Key: target.Key, Value: bson.D{{Key: "$in", Value: ws}}}}
	}
	cur, err := en.s.DB().Collection(target.Collection).Find(ctx, and(f.targetFilter, target.scopeFilter(ctx), match, active, here),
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
		// The index in the message names the field (an own property's, or
		// <field>_unique of a schema file); else the first unique field written.
		field := ""
		for _, u := range l.Unique {
			if msg := err.Error(); strings.Contains(msg, store.UniqueIndexName(u)+" ") || strings.Contains(msg, "index: "+u+"_unique ") {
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
