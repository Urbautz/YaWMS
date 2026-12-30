package list

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Plausibility rules (base.rule, rule.go) are checks that admins configure:
// where the condition when holds for a record as it would be saved, the
// condition require must hold too. A rule of severity error refuses the save
// (ValidationError.Rules), one of severity warning asks the user first
// (WarningError; the save again with the rule's code in Confirmed goes
// through). They run after the checks built into the list (List.verify).
//
// A condition is a filter tree (filter.go) of the rule's list, evaluated on
// the record in memory with the semantics of the filter, and more:
//
//   - Field may lead through references to other lists, each step a field
//     with RefersTo: itemType.assignable is the field assignable of the item
//     type the field itemType names (at most maxHops steps). A step is the
//     longest name that is a field, so embedded fields (net.lengthMm) stay
//     whole.
//   - ValueField compares Field with another field (eq, ne, gt, ge, lt, le)
//     instead of a value. A comparison with an empty side is false, but eq
//     of two empty sides and ne of one empty side. A codes field "eq" a
//     field contains its value.
//   - {"op": "count", "ref": "<list>:<field>", "where": {…}, "cmp": "gt",
//     "value": 0} counts the records of another list that refer to this one
//     by that field (one of the list's References; with its further fields,
//     Reference.With, e.g. the company of an SKU), and of them those where
//     (a filter of that list, as in the list) matches.

// OpCount is the operator of the count condition of a rule.
const OpCount = "count"

// maxHops bounds the references a field of a rule condition leads through.
const maxHops = 3

// compareOps are the operators of a comparison with a field (and of count).
var compareOps = []string{OpEq, OpNe, OpGt, OpGe, OpLt, OpLe}

// RuleViolation is a rule (base.rule) that a record breaks.
type RuleViolation struct {
	Code     string `json:"code"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
	// Message is the rule's message in the request's language, else in
	// English, else in the first language it has.
	Message string `json:"message"`
	// Fields are the fields to show it at; none: the record as a whole.
	Fields []string `json:"fields"`
}

// WarningError: rules of severity warning that the user has not confirmed
// (SaveRequest.Confirmed). Nothing was saved.
type WarningError struct {
	Rules []RuleViolation
}

func (e *WarningError) Error() string {
	codes := make([]string, len(e.Rules))
	for i, r := range e.Rules {
		codes[i] = r.Code
	}
	return "unconfirmed warnings: " + strings.Join(codes, ", ")
}

// --- paths ---

// rulePath is a field of a rule condition: the references it leads through
// (hops, each a field of lists[i]) and the field at its end, of the last list.
type rulePath struct {
	hops  []*Field
	lists []*List
	field *Field
}

// resolvePath returns the path name of list l.
func (c *Catalog) resolvePath(l *List, name string) (rulePath, bool) {
	var p rulePath
	for {
		parts := strings.Split(name, ".")
		next := false
		for i := len(parts); i >= 1; i-- {
			f, ok := l.Field(strings.Join(parts[:i], "."))
			if !ok {
				continue
			}
			p.lists = append(p.lists, l)
			if i == len(parts) {
				p.field = f
				return p, true
			}
			if f.RefersTo == "" || f.Type != TypeCode || len(p.hops) >= maxHops {
				return p, false
			}
			target, ok := c.lists[f.RefersTo]
			if !ok {
				return p, false
			}
			p.hops = append(p.hops, f)
			l, name, next = target, strings.Join(parts[i:], "."), true
			break
		}
		if !next {
			return p, false
		}
	}
}

// countRef returns the reference of the count condition ref ("<list>:<field>")
// of list l, and the list of the referring records.
func (c *Catalog) countRef(l *List, ref string) (Reference, *List, bool) {
	list, field, ok := strings.Cut(ref, ":")
	if !ok {
		return Reference{}, nil, false
	}
	for _, r := range l.References {
		if r.List == list && r.Field == field && !r.Siblings {
			target, ok := c.lists[r.List]
			return r, target, ok
		}
	}
	return Reference{}, nil, false
}

// --- checking a condition ---

// CheckCondition checks a rule condition (JSON of a Node) of the list l: a
// *FilterError if it does not fit.
func (c *Catalog) CheckCondition(l *List, condition string) error {
	var n Node
	if err := json.Unmarshal([]byte(condition), &n); err != nil {
		return &FilterError{Path: []int{}, Reason: ReasonValue}
	}
	rc := ruleChecker{c: c}
	return rc.node(l, &n, nil, 0)
}

type ruleChecker struct {
	c *Catalog
	// local allows only fields of the list itself and no counts: the
	// conditions of coloring rules, which the client evaluates on the rows it
	// has loaded (saved.go).
	local      bool
	conditions int
}

// field resolves the field name of a condition: a path through references,
// with local only a field of l itself.
func (rc *ruleChecker) field(l *List, name string) (*Field, bool) {
	if rc.local {
		return l.Field(name)
	}
	p, ok := rc.c.resolvePath(l, name)
	return p.field, ok
}

func (rc *ruleChecker) node(l *List, n *Node, path []int, depth int) error {
	fail := func(field, reason string) error {
		return &FilterError{Path: append([]int{}, path...), Field: field, Reason: reason}
	}
	if n.Op == OpCount {
		if rc.local {
			return fail(n.Ref, ReasonRuleOnly)
		}
		return rc.count(l, n, fail)
	}
	if n.Field == "" {
		if n.Op != "and" && n.Op != "or" {
			return fail("", ReasonUnknownOp)
		}
		if depth >= maxDepth {
			return fail("", ReasonTooDeep)
		}
		for i := range n.Items {
			if err := rc.node(l, &n.Items[i], append(path, i), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if rc.conditions++; rc.conditions > maxConditions {
		return fail(n.Field, ReasonTooMany)
	}
	if n.Ref != "" || n.Where != nil || n.Cmp != "" {
		return fail(n.Field, ReasonValueCount)
	}
	f, ok := rc.field(l, n.Field)
	if !ok {
		return fail(n.Field, ReasonUnknownField)
	}
	if _, known := opNames[n.Op]; !known {
		return fail(n.Field, ReasonUnknownOp)
	}
	if !f.allows(n.Op) {
		return fail(n.Field, ReasonOpNotAllowed)
	}
	if n.ValueField != "" {
		if !slices.Contains(compareOps, n.Op) {
			return fail(n.Field, ReasonOpNotAllowed)
		}
		if len(n.Value) > 0 || len(n.Values) > 0 {
			return fail(n.Field, ReasonValueCount)
		}
		q, ok := rc.field(l, n.ValueField)
		if !ok {
			return fail(n.ValueField, ReasonUnknownField)
		}
		if !comparable(f, q, n.Op) {
			return fail(n.ValueField, ReasonValue)
		}
		return nil
	}
	// The values as the filter of the list takes them.
	fc := *f
	fc.Name = n.Field
	cmp := &compiler{l: l, loc: time.UTC}
	if _, reason := cmp.condition(&fc, n); reason != "" {
		return fail(n.Field, reason)
	}
	return nil
}

func (rc *ruleChecker) count(l *List, n *Node, fail func(field, reason string) error) error {
	if rc.conditions++; rc.conditions > maxConditions {
		return fail("", ReasonTooMany)
	}
	if n.Field != "" || n.ValueField != "" || len(n.Values) > 0 || len(n.Items) > 0 || n.Not {
		return fail("", ReasonValueCount)
	}
	_, target, ok := rc.c.countRef(l, n.Ref)
	if !ok {
		return fail(n.Ref, ReasonUnknownField)
	}
	if !slices.Contains(compareOps, n.Cmp) {
		return fail(n.Ref, ReasonUnknownOp)
	}
	if v, ok := parseNumber(n.Value, true); !ok || v.(int64) < 0 {
		return fail(n.Ref, ReasonValue)
	}
	if n.Where != nil {
		cmp := &compiler{l: target, loc: time.UTC}
		if _, err := cmp.compileFilter(n.Where); err != nil {
			var fe *FilterError
			if errors.As(err, &fe) {
				return fail(n.Ref, fe.Reason)
			}
			return err
		}
	}
	return nil
}

// kind is what values of a field compare as.
func kind(f *Field) string {
	switch f.Type {
	case TypeNumber, TypeInt:
		return "number"
	case TypeCode, TypeString, TypeText, TypeChoice:
		return "text"
	case TypeDate, TypeDateTime, TypeBool:
		return string(f.Type)
	}
	return ""
}

// comparable reports whether field a can be compared by op with field b: of
// the same kind, a codes field (eq, ne: contains) with a text.
func comparable(a, b *Field, op string) bool {
	if a.Type == TypeCodes {
		return (op == OpEq || op == OpNe) && kind(b) == "text"
	}
	k := kind(a)
	if k == "" || k != kind(b) {
		return false
	}
	return k != "bool" || op == OpEq || op == OpNe
}

// --- evaluating ---

// evaluator evaluates the conditions of the rules on one record, fetching
// the records its paths lead to once.
type evaluator struct {
	c       *Catalog
	db      *mongo.Database
	loc     *time.Location
	fetched map[string]Row // by list and code
}

// Holds reports whether the filter n holds for the record state of list l,
// evaluated in memory as the plausibility rules evaluate their conditions.
func (en *Engine) Holds(ctx context.Context, l *List, n *Node, state Row) (bool, error) {
	ev := &evaluator{c: en.cat, db: en.s.DB(), loc: time.UTC, fetched: map[string]Row{}}
	return ev.holds(ctx, l, n, state)
}

// holds reports whether n holds for the record state of list l.
func (ev *evaluator) holds(ctx context.Context, l *List, n *Node, state Row) (bool, error) {
	if n.Op == OpCount {
		return ev.count(ctx, l, n, state)
	}
	if n.Field == "" {
		out := n.Op == "and"
		for i := range n.Items {
			ok, err := ev.holds(ctx, l, &n.Items[i], state)
			if err != nil {
				return false, err
			}
			if n.Op == "and" && !ok {
				out = false
				break
			}
			if n.Op == "or" && ok {
				out = true
				break
			}
		}
		if len(n.Items) == 0 {
			out = true // an empty group matches everything
		}
		return out != n.Not, nil
	}
	p, ok := ev.c.resolvePath(l, n.Field)
	if !ok {
		return false, fmt.Errorf("unknown field %s", n.Field)
	}
	v, err := ev.value(ctx, p, state)
	if err != nil {
		return false, err
	}
	if n.ValueField != "" {
		q, ok := ev.c.resolvePath(l, n.ValueField)
		if !ok {
			return false, fmt.Errorf("unknown field %s", n.ValueField)
		}
		w, err := ev.value(ctx, q, state)
		if err != nil {
			return false, err
		}
		return compareFields(p.field, v, q.field, w, n.Op), nil
	}
	return ev.condition(p.field, v, n)
}

// value returns the value at path p for the record state (nil: none).
func (ev *evaluator) value(ctx context.Context, p rulePath, state Row) (any, error) {
	r := state
	for i, h := range p.hops {
		code, _ := r[h.Name].(string)
		if code == "" {
			return nil, nil
		}
		row, err := ev.fetch(ctx, p.lists[i+1], code)
		if err != nil || row == nil {
			return nil, err
		}
		r = row
	}
	return r[p.field.Name], nil
}

// fetch returns the record of list l with the key code; nil if there is none.
func (ev *evaluator) fetch(ctx context.Context, l *List, code string) (Row, error) {
	key := l.ID + "\x00" + code
	if r, ok := ev.fetched[key]; ok {
		return r, nil
	}
	var d bson.D
	err := ev.db.Collection(l.Collection).FindOne(ctx, bson.D{{Key: l.Key, Value: code}},
		options.FindOne().SetProjection(l.projection())).Decode(&d)
	var r Row
	switch {
	case errors.Is(err, mongo.ErrNoDocuments):
	case err != nil:
		return nil, fmt.Errorf("%s %s: %w", l.ID, code, err)
	default:
		r = l.encode(d)
	}
	ev.fetched[key] = r
	return r, nil
}

// count evaluates a count condition.
func (ev *evaluator) count(ctx context.Context, l *List, n *Node, state Row) (bool, error) {
	ref, target, ok := ev.c.countRef(l, n.Ref)
	if !ok {
		return false, fmt.Errorf("unknown reference %s", n.Ref)
	}
	want, _ := parseNumber(n.Value, true)
	limit := want.(int64) + 1 // enough to compare
	var got int64
	if key, _ := state[l.Key].(string); key != "" {
		cmp := &compiler{l: target, loc: ev.loc}
		where, err := cmp.compileFilter(n.Where)
		if err != nil {
			return false, err
		}
		got, err = ev.db.Collection(ref.Collection).CountDocuments(ctx, and(ref.match(key, state), where),
			options.Count().SetLimit(limit))
		if err != nil {
			return false, fmt.Errorf("count %s: %w", n.Ref, err)
		}
	}
	return compareOrder(n.Cmp, big.NewRat(got, 1).Cmp(big.NewRat(want.(int64), 1))), nil
}

// compareOrder reports whether c (-1, 0, 1: a below, equal to, above b)
// fits op.
func compareOrder(op string, c int) bool {
	switch op {
	case OpEq:
		return c == 0
	case OpNe:
		return c != 0
	case OpGt:
		return c > 0
	case OpGe:
		return c >= 0
	case OpLt:
		return c < 0
	case OpLe:
		return c <= 0
	}
	return false
}

// isEmptyValue reports whether v is no value of f, as the filter's empty.
func isEmptyValue(f *Field, v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == "" && isText(f.Type)
	case []any:
		return len(x) == 0
	case []string:
		return len(x) == 0
	}
	return false
}

// elements are the values of v to compare: those of a codes field, else v
// itself (none if nil).
func elements(v any) []any {
	switch x := v.(type) {
	case nil:
		return nil
	case []any:
		return x
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	}
	return []any{v}
}

// condition evaluates the condition n (with values) on the value v of f.
func (ev *evaluator) condition(f *Field, v any, n *Node) (bool, error) {
	switch n.Op {
	case OpEmpty:
		return isEmptyValue(f, v), nil
	case OpNotEmpty:
		return !isEmptyValue(f, v), nil
	case OpLike, OpNotLike:
		s, reason := stringValue(n.Value)
		if reason != "" {
			return false, errors.New(reason)
		}
		re, err := regexp.Compile("(?i)" + LikePattern(s))
		if err != nil {
			return false, err
		}
		like := false
		if isTable(f.Type) {
			for _, row := range elements(v) {
				m, _ := row.(map[string]any)
				for _, sf := range f.textFields() {
					if t, ok := m[sf.Name].(string); ok && re.MatchString(t) {
						like = true
					}
				}
			}
		} else {
			for _, e := range elements(v) {
				if t, ok := e.(string); ok && re.MatchString(t) {
					like = true
				}
			}
		}
		return like == (n.Op == OpLike), nil
	case OpIn, OpNotIn:
		in := false
		for _, raw := range n.Values {
			ok, err := ev.equals(f, v, raw)
			if err != nil {
				return false, err
			}
			in = in || ok
		}
		return in == (n.Op == OpIn), nil
	case OpEq, OpNe:
		if f.Type == TypeDateTime {
			start, end, reason := (&compiler{loc: ev.loc}).timeValue(n.Value)
			if reason != "" {
				return false, errors.New(reason)
			}
			t, ok := timeOf(v)
			in := ok && !t.Before(start) && t.Before(end)
			return in == (n.Op == OpEq), nil
		}
		ok, err := ev.equals(f, v, n.Value)
		return ok == (n.Op == OpEq), err
	case OpGt, OpGe, OpLt, OpLe:
		if f.Type == TypeDateTime {
			start, end, reason := (&compiler{loc: ev.loc}).timeValue(n.Value)
			if reason != "" {
				return false, errors.New(reason)
			}
			t, ok := timeOf(v)
			if !ok {
				return false, nil
			}
			switch n.Op {
			case OpGt:
				return !t.Before(end), nil
			case OpGe:
				return !t.Before(start), nil
			case OpLt:
				return t.Before(start), nil
			}
			return t.Before(end), nil
		}
		b, reason := (&compiler{loc: ev.loc}).parseValue(f, n.Value)
		if reason != "" {
			return false, errors.New(reason)
		}
		for _, e := range elements(v) {
			if c, ok := compareScalar(f, e, f, EncodeValue(b)); ok && compareOrder(n.Op, c) {
				return true, nil
			}
		}
		return false, nil
	case OpBetween:
		if len(n.Values) != 2 {
			return false, errors.New(ReasonValueCount)
		}
		if f.Type == TypeDateTime {
			c := &compiler{loc: ev.loc}
			from, _, r1 := c.timeValue(n.Values[0])
			_, to, r2 := c.timeValue(n.Values[1])
			if r1 != "" || r2 != "" {
				return false, errors.New(ReasonValue)
			}
			t, ok := timeOf(v)
			return ok && !t.Before(from) && t.Before(to), nil
		}
		lo, r1 := (&compiler{loc: ev.loc}).parseValue(f, n.Values[0])
		hi, r2 := (&compiler{loc: ev.loc}).parseValue(f, n.Values[1])
		if r1 != "" || r2 != "" {
			return false, errors.New(ReasonValue)
		}
		for _, e := range elements(v) {
			c1, ok1 := compareScalar(f, e, f, EncodeValue(lo))
			c2, ok2 := compareScalar(f, e, f, EncodeValue(hi))
			if ok1 && ok2 && c1 >= 0 && c2 <= 0 {
				return true, nil
			}
		}
		return false, nil
	}
	return false, fmt.Errorf("operator %s", n.Op)
}

// equals reports whether the value v of f is (for codes: contains) the
// filter value raw; null is no value.
func (ev *evaluator) equals(f *Field, v any, raw json.RawMessage) (bool, error) {
	b, reason := (&compiler{loc: ev.loc}).parseValue(f, raw)
	if reason != "" {
		return false, errors.New(reason)
	}
	if b == nil {
		return v == nil, nil
	}
	for _, e := range elements(v) {
		if c, ok := compareScalar(f, e, f, EncodeValue(b)); ok && c == 0 {
			return true, nil
		}
	}
	return false, nil
}

// compareFields compares the value v of field a by op with the value w of
// field b (a comparison with a field).
func compareFields(a *Field, v any, b *Field, w any, op string) bool {
	ev, ew := isEmptyValue(a, v), isEmptyValue(b, w)
	if ev || ew {
		switch op {
		case OpEq:
			return ev && ew
		case OpNe:
			return ev != ew
		}
		return false
	}
	if a.Type == TypeCodes {
		contains := false
		for _, e := range elements(v) {
			if c, ok := compareScalar(b, e, b, w); ok && c == 0 {
				contains = true
			}
		}
		return contains == (op == OpEq)
	}
	c, ok := compareScalar(a, v, b, w)
	if !ok {
		return op == OpNe
	}
	return compareOrder(op, c)
}

// compareScalar compares the encoded value x of field a with y of field b:
// -1, 0 or 1, and whether they can be compared at all (as MongoDB compares
// only values of the same type).
func compareScalar(a *Field, x any, b *Field, y any) (int, bool) {
	switch kind(a) {
	case "number":
		rx, ok1 := ratOf(x)
		ry, ok2 := ratOf(y)
		if !ok1 || !ok2 {
			return 0, false
		}
		return rx.Cmp(ry), true
	case "datetime":
		tx, ok1 := timeOf(x)
		ty, ok2 := timeOf(y)
		if !ok1 || !ok2 {
			return 0, false
		}
		return tx.Compare(ty), true
	case "bool":
		bx, ok1 := x.(bool)
		by, ok2 := y.(bool)
		if !ok1 || !ok2 {
			return 0, false
		}
		if bx == by {
			return 0, true
		}
		return 1, true
	}
	sx, ok1 := x.(string)
	sy, ok2 := y.(string)
	if !ok1 || !ok2 {
		return 0, false
	}
	return strings.Compare(sx, sy), true
}

// ratOf returns an encoded number (int64, a decimal as text) exactly.
func ratOf(v any) (*big.Rat, bool) {
	switch x := v.(type) {
	case int64:
		return big.NewRat(x, 1), true
	case int32:
		return big.NewRat(int64(x), 1), true
	case int:
		return big.NewRat(int64(x), 1), true
	case float64:
		r := new(big.Rat)
		if r.SetFloat64(x) == nil {
			return nil, false
		}
		return r, true
	case string:
		return parseRat(x)
	}
	return nil, false
}

// timeOf returns an encoded datetime (RFC 3339 text).
func timeOf(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return t, err == nil
}

// --- the rules ---

// rule is an active rule of base.rule whose conditions fit its list.
type rule struct {
	code, title, severity string
	when, require         *Node // when nil: always
	message               []mlText
	fields                []string
}

// messageIn returns the rule's message in lang, else English, else the first.
func (r *rule) messageIn(lang string) string {
	for _, want := range []string{lang, "en"} {
		for _, m := range r.message {
			if want != "" && m.Lang == want {
				return m.Text
			}
		}
	}
	if len(r.message) > 0 {
		return r.message[0].Text
	}
	return r.title
}

// mlText is a row of a Multi Language Text as stored.
type mlText struct {
	Lang string `bson:"lang"`
	Text string `bson:"text"`
}

// ruleDoc is a document of base.rule as stored.
type ruleDoc struct {
	Code       string   `bson:"code"`
	Title      string   `bson:"title"`
	Collection string   `bson:"collection"`
	Severity   string   `bson:"severity"`
	When       string   `bson:"when"`
	Require    string   `bson:"require"`
	Message    []mlText `bson:"message"`
	Fields     []string `bson:"fields"`
	Active     bool     `bson:"active"`
}

// ruleSet is the active rules by list, read again when base.rule changes.
type ruleSet struct {
	mu     sync.Mutex
	stamp  string
	byList map[string][]rule
}

// rulesOf returns the active rules of list l. A rule whose conditions do
// not fit (any more), e.g. after a property was removed, is left out: it is
// shown where the rule is edited.
func (en *Engine) rulesOf(ctx context.Context, l *List) ([]rule, error) {
	db := en.s.DB()
	var ids []struct {
		ID      bson.ObjectID `bson:"_id"`
		Version int64         `bson:"version"`
	}
	cur, err := db.Collection(store.CollRule).Find(ctx, bson.D{},
		options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}).SetProjection(bson.D{{Key: "version", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("rules: %w", err)
	}
	if err := cur.All(ctx, &ids); err != nil {
		return nil, fmt.Errorf("rules: %w", err)
	}
	stamp := fmt.Sprint(ids)
	en.rules.mu.Lock()
	defer en.rules.mu.Unlock()
	if en.rules.byList != nil && en.rules.stamp == stamp {
		return en.rules.byList[l.ID], nil
	}
	var docs []ruleDoc
	cur, err = db.Collection(store.CollRule).Find(ctx, bson.D{{Key: "active", Value: true}}, options.Find().SetSort(bson.D{{Key: "code", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("rules: %w", err)
	}
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("rules: %w", err)
	}
	by := map[string][]rule{}
	for _, d := range docs {
		if r, ok := en.cat.parseRule(d); ok {
			by[d.Collection] = append(by[d.Collection], r)
		}
	}
	en.rules.stamp, en.rules.byList = stamp, by
	return by[l.ID], nil
}

// parseRule returns the rule of d, if its conditions fit its list.
func (c *Catalog) parseRule(d ruleDoc) (rule, bool) {
	l, ok := c.lists[d.Collection]
	if !ok {
		return rule{}, false
	}
	r := rule{code: d.Code, title: d.Title, severity: d.Severity, message: d.Message, fields: d.Fields}
	for _, part := range []struct {
		text string
		to   **Node
	}{{d.When, &r.when}, {d.Require, &r.require}} {
		if part.text == "" {
			continue
		}
		if c.CheckCondition(l, part.text) != nil {
			return rule{}, false
		}
		var n Node
		if json.Unmarshal([]byte(part.text), &n) != nil {
			return rule{}, false
		}
		*part.to = &n
	}
	return r, r.require != nil
}

// checkRules evaluates the rules of l on the record state: the errors and
// the warnings among them it breaks.
func (en *Engine) checkRules(ctx context.Context, l *List, state Row, req SaveRequest) (errs, warnings []RuleViolation, err error) {
	rules, err := en.rulesOf(ctx, l)
	if err != nil || len(rules) == 0 {
		return nil, nil, err
	}
	loc, lerr := location(req.TimeZone)
	if lerr != nil {
		loc = time.UTC
	}
	ev := &evaluator{c: en.cat, db: en.s.DB(), loc: loc, fetched: map[string]Row{}}
	for i := range rules {
		r := &rules[i]
		applies := true
		if r.when != nil {
			if applies, err = ev.holds(ctx, l, r.when, state); err != nil {
				return nil, nil, fmt.Errorf("rule %s: %w", r.code, err)
			}
		}
		if !applies {
			continue
		}
		ok, err := ev.holds(ctx, l, r.require, state)
		if err != nil {
			return nil, nil, fmt.Errorf("rule %s: %w", r.code, err)
		}
		if ok {
			continue
		}
		v := RuleViolation{Code: r.code, Title: r.title, Severity: r.severity, Message: r.messageIn(req.Lang), Fields: append([]string{}, r.fields...)}
		if r.severity == store.RuleWarning {
			warnings = append(warnings, v)
		} else {
			errs = append(errs, v)
		}
	}
	return errs, warnings, nil
}
