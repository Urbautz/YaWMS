package list

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The filter is a tree of groups and conditions, as JSON:
//
//	group:      {"op": "and"|"or", "not": false, "items": [ … ]}   (brackets)
//	condition:  {"field": "code", "op": "like", "value": "F*"}
//	            {"field": "code", "op": "in", "values": ["WEB", "FORKLIFT"]}
//	            {"field": "createdAt", "op": "between", "values": ["2026-01-01", "2026-12-31"]}
//	            {"field": "description", "op": "empty"}
//
// Operators and the types they apply to: spec.go (opsByType). Values:
//   - code, string, text, codes: a JSON string (of codes: one value of the list). like/notLike: case-insensitive,
//     "*" is any number of characters and "?" exactly one; without either,
//     the value may occur anywhere ("contains").
//   - number, int: a JSON number or a string with a decimal number.
//   - bool: true or false.
//   - choice: the key of an option; date: "YYYY-MM-DD".
//   - datetime: "YYYY-MM-DD", a whole day in the request's time zone (eq is
//     that day, gt after it, le up to its end …), or an RFC 3339 instant.
//
// empty matches a missing field, null and (for texts) "". ne and notIn
// also match documents without the field.

// Request limits (also sent to the client in Meta).
const (
	maxDepth      = 6   // nesting of groups
	maxConditions = 60  // conditions in one filter
	maxValues     = 500 // values of one in/notIn condition
	maxValueLen   = 200 // characters of one value
	maxSearchLen  = 200 // characters of the quick search
	maxSearchWord = 10  // words of the quick search
)

// Node is a group or a condition of the filter.
type Node struct {
	// Op is "and" or "or" for a group, else the condition's operator.
	Op string `json:"op"`
	// Not negates a group.
	Not   bool   `json:"not,omitempty"`
	Items []Node `json:"items,omitempty"`

	Field  string            `json:"field,omitempty"`
	Value  json.RawMessage   `json:"value,omitempty"`
	Values []json.RawMessage `json:"values,omitempty"`

	// Only in the conditions of plausibility rules (rules.go); a list
	// filter refuses them.
	//
	// ValueField compares Field with this field instead of a value.
	ValueField string `json:"valueField,omitempty"`
	// Ref, Where and Cmp make the condition "count" (Op OpCount): the number
	// of the records of another list that refer to this one (Ref,
	// "<list>:<field>", one of the list's References), among them those
	// Where (a filter of that list) matches, compared by Cmp with Value.
	Ref   string `json:"ref,omitempty"`
	Where *Node  `json:"where,omitempty"`
	Cmp   string `json:"cmp,omitempty"`
}

// IsGroup reports whether n is a group.
func (n *Node) IsGroup() bool { return n.Field == "" && (n.Op == "and" || n.Op == "or") }

// FilterError is an invalid filter. Path leads to the node from the root:
// the index in items at each level ([] is the root itself).
type FilterError struct {
	Path   []int  `json:"path"`
	Field  string `json:"field,omitempty"`
	Reason string `json:"reason"`
}

func (e *FilterError) Error() string {
	return fmt.Sprintf("invalid filter at %v (%s): %s", e.Path, e.Field, e.Reason)
}

// Reasons of a FilterError.
const (
	ReasonUnknownField = "unknownField"
	ReasonUnknownOp    = "unknownOperator"
	ReasonOpNotAllowed = "operatorNotAllowed"
	ReasonValue        = "invalidValue"
	ReasonValueCount   = "valueCount"
	ReasonTooDeep      = "tooDeep"
	ReasonTooMany      = "tooManyConditions"
	ReasonTooLong      = "tooLong"
	ReasonTimeZone     = "invalidTimeZone"
	ReasonGroup        = "invalidGroup"
	ReasonSort         = "invalidSort"
	ReasonSearch       = "invalidSearch"
	ReasonAsOf         = "invalidAsOf"
	ReasonAggregate    = "invalidAggregate"
	// ReasonRuleOnly: a part only the conditions of rules may have (a
	// comparison with a field, a count).
	ReasonRuleOnly = "ruleOnly"
)

// compiler turns a filter into a MongoDB query document.
type compiler struct {
	l   *List
	loc *time.Location
	// now is the time relative days (reldate.go) count from; zero: the
	// current time.
	now        time.Time
	conditions int
}

// day returns the calendar day s, resolving a relative day in the
// compiler's time zone; false if s is neither.
func (c *compiler) day(s string) (string, bool) {
	if d, ok := relativeDay(s, c.clock(), c.location()); ok {
		return d, true
	}
	return s, validDay(s)
}

func (c *compiler) clock() time.Time {
	if c == nil || c.now.IsZero() {
		return time.Now()
	}
	return c.now
}

func (c *compiler) location() *time.Location {
	if c == nil || c.loc == nil {
		return time.UTC
	}
	return c.loc
}

// compileFilter returns the match document for n (nil n: match everything).
func (c *compiler) compileFilter(n *Node) (bson.D, error) {
	if n == nil {
		return bson.D{}, nil
	}
	return c.node(n, nil, 0)
}

func (c *compiler) node(n *Node, path []int, depth int) (bson.D, error) {
	fail := func(reason string) error {
		return &FilterError{Path: append([]int{}, path...), Field: n.Field, Reason: reason}
	}
	if n.Field == "" {
		if n.Op != "and" && n.Op != "or" {
			return nil, fail(ReasonUnknownOp)
		}
		if depth >= maxDepth {
			return nil, fail(ReasonTooDeep)
		}
		parts := bson.A{}
		for i := range n.Items {
			d, err := c.node(&n.Items[i], append(path, i), depth+1)
			if err != nil {
				return nil, err
			}
			if len(d) > 0 {
				parts = append(parts, d)
			}
		}
		var out bson.D
		switch {
		case len(parts) == 0:
			out = bson.D{} // an empty group matches everything
		case len(parts) == 1:
			out = parts[0].(bson.D)
		default:
			out = bson.D{{Key: "$" + n.Op, Value: parts}}
		}
		if n.Not {
			if len(out) == 0 {
				// not (everything) = nothing
				return bson.D{{Key: "_id", Value: bson.D{{Key: "$exists", Value: false}}}}, nil
			}
			out = bson.D{{Key: "$nor", Value: bson.A{out}}}
		}
		return out, nil
	}

	c.conditions++
	if c.conditions > maxConditions {
		return nil, fail(ReasonTooMany)
	}
	if n.ValueField != "" || n.Ref != "" || n.Where != nil || n.Cmp != "" {
		return nil, fail(ReasonRuleOnly)
	}
	f, ok := c.l.Field(n.Field)
	if !ok {
		return nil, fail(ReasonUnknownField)
	}
	if _, known := opNames[n.Op]; !known {
		return nil, fail(ReasonUnknownOp)
	}
	if !f.allows(n.Op) {
		return nil, fail(ReasonOpNotAllowed)
	}
	cond, reason := c.condition(f, n)
	if reason != "" {
		return nil, fail(reason)
	}
	return cond, nil
}

var opNames = map[string]struct{}{
	OpEq: {}, OpNe: {}, OpLike: {}, OpNotLike: {}, OpGt: {}, OpGe: {}, OpLt: {}, OpLe: {},
	OpBetween: {}, OpIn: {}, OpNotIn: {}, OpEmpty: {}, OpNotEmpty: {},
}

func isText(t FieldType) bool { return t == TypeCode || t == TypeString || t == TypeText }

// condition compiles one condition. It returns a reason instead of a
// document if the values do not fit.
func (c *compiler) condition(f *Field, n *Node) (bson.D, string) {
	field := func(v any) bson.D { return bson.D{{Key: f.Name, Value: v}} }
	op := func(o string, v any) bson.D { return field(bson.D{{Key: o, Value: v}}) }

	switch n.Op {
	case OpEmpty, OpNotEmpty:
		if len(n.Value) > 0 && !isNull(n.Value) || len(n.Values) > 0 {
			return nil, ReasonValueCount
		}
		empty := bson.A{nil}
		if isText(f.Type) {
			empty = append(empty, "")
		}
		if f.Type == TypeCodes || isTable(f.Type) {
			empty = append(empty, bson.A{})
		}
		if n.Op == OpEmpty {
			return op("$in", empty), ""
		}
		return op("$nin", empty), ""

	case OpIn, OpNotIn:
		if len(n.Value) > 0 || len(n.Values) == 0 {
			return nil, ReasonValueCount
		}
		if len(n.Values) > maxValues {
			return nil, ReasonTooMany
		}
		vals := bson.A{}
		for _, raw := range n.Values {
			v, reason := c.parseValue(f, raw)
			if reason != "" {
				return nil, reason
			}
			vals = append(vals, v)
		}
		if n.Op == OpIn {
			return op("$in", vals), ""
		}
		return op("$nin", vals), ""

	case OpBetween:
		if len(n.Value) > 0 || len(n.Values) != 2 {
			return nil, ReasonValueCount
		}
		if f.Type == TypeDateTime {
			from, _, reason := c.timeValue(n.Values[0])
			if reason != "" {
				return nil, reason
			}
			_, to, reason := c.timeValue(n.Values[1])
			if reason != "" {
				return nil, reason
			}
			return op2(f.Name, "$gte", from, "$lt", to), ""
		}
		lo, reason := c.parseValue(f, n.Values[0])
		if reason != "" {
			return nil, reason
		}
		hi, reason := c.parseValue(f, n.Values[1])
		if reason != "" {
			return nil, reason
		}
		return op2(f.Name, "$gte", lo, "$lte", hi), ""
	}

	// Operators with exactly one value.
	if len(n.Values) > 0 || len(n.Value) == 0 || isNull(n.Value) {
		return nil, ReasonValueCount
	}

	if n.Op == OpLike || n.Op == OpNotLike {
		s, reason := stringValue(n.Value)
		if reason != "" {
			return nil, reason
		}
		if f.NumberRange != "" {
			s = store.StoredUUID(s)
		}
		re := bson.Regex{Pattern: LikePattern(s), Options: "i"}
		if isTable(f.Type) {
			// A row with a text like the value: in one of the text sub-fields.
			like := tableMatch(f, re)
			if n.Op == OpLike {
				return like, ""
			}
			return bson.D{{Key: "$nor", Value: bson.A{like}}}, ""
		}
		if n.Op == OpLike {
			return field(re), ""
		}
		return op("$not", re), ""
	}

	if f.Type == TypeDateTime {
		// A day is a range [start, end); an instant is a point.
		start, end, reason := c.timeValue(n.Value)
		if reason != "" {
			return nil, reason
		}
		switch n.Op {
		case OpEq:
			return op2(f.Name, "$gte", start, "$lt", end), ""
		case OpNe:
			return op("$not", bson.D{{Key: "$gte", Value: start}, {Key: "$lt", Value: end}}), ""
		case OpGt:
			return op("$gte", end), ""
		case OpGe:
			return op("$gte", start), ""
		case OpLt:
			return op("$lt", start), ""
		case OpLe:
			return op("$lt", end), ""
		}
	}

	v, reason := c.parseValue(f, n.Value)
	if reason != "" {
		return nil, reason
	}
	mongoOp := map[string]string{OpEq: "$eq", OpNe: "$ne", OpGt: "$gt", OpGe: "$gte", OpLt: "$lt", OpLe: "$lte"}[n.Op]
	if mongoOp == "$eq" {
		return field(v), ""
	}
	return op(mongoOp, v), ""
}

func op2(name, o1 string, v1 any, o2 string, v2 any) bson.D {
	return bson.D{{Key: name, Value: bson.D{{Key: o1, Value: v1}, {Key: o2, Value: v2}}}}
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// LikePattern turns a like value into a regular expression: "*" is any
// number of characters, "?" exactly one; everything else is literal. A value
// without wildcards matches anywhere (contains), one with wildcards must
// match the whole text.
func LikePattern(s string) string {
	if !strings.ContainsAny(s, "*?") {
		return regexp.QuoteMeta(s)
	}
	var b strings.Builder
	b.WriteString("^")
	for _, r := range s {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	return b.String()
}

// stringValue decodes a JSON string of at most maxValueLen characters.
func stringValue(raw json.RawMessage) (string, string) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", ReasonValue
	}
	if utf8.RuneCountInString(s) > maxValueLen {
		return "", ReasonTooLong
	}
	return s, ""
}

// parseValue decodes a filter value for a field (not datetime days, see
// timeValue); a day may be relative (reldate.go). null stands for "no value".
func (c *compiler) parseValue(f *Field, raw json.RawMessage) (any, string) {
	if isNull(raw) {
		return nil, ""
	}
	switch f.Type {
	case TypeCode, TypeString, TypeText, TypeChoice, TypeCodes:
		s, reason := stringValue(raw)
		if f.NumberRange != "" {
			s = store.StoredUUID(s)
		}
		return s, reason
	case TypeDate:
		s, reason := stringValue(raw)
		if reason != "" {
			return nil, reason
		}
		day, ok := c.day(s)
		if !ok {
			return nil, ReasonValue
		}
		return day, ""
	case TypeBool:
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, ReasonValue
		}
		return b, ""
	case TypeNumber, TypeInt:
		v, ok := parseNumber(raw, f.Type == TypeInt)
		if !ok {
			return nil, ReasonValue
		}
		return v, ""
	case TypeDateTime:
		s, reason := stringValue(raw)
		if reason != "" {
			return nil, reason
		}
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return nil, ReasonValue
		}
		return t.UTC(), ""
	}
	return nil, ReasonValue
}

// parseNumber decodes a JSON number or a string holding one. Integers become
// int64, other numbers decimal128 (never float, docs/DATA_MODEL.md §1).
func parseNumber(raw json.RawMessage, intOnly bool) (any, bool) {
	s := strings.TrimSpace(string(raw))
	if strings.HasPrefix(s, `"`) {
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, false
		}
		s = strings.TrimSpace(s)
	}
	r, ok := parseRat(s)
	if !ok {
		return nil, false
	}
	if r.IsInt() && r.Num().IsInt64() {
		return r.Num().Int64(), true
	}
	if intOnly {
		return nil, false
	}
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		return nil, false
	}
	return d, true
}

// parseRat parses a plain decimal number ("12", "-3.5", "1e3"); fractions
// ("1/2"), hex and the like are refused.
func parseRat(s string) (*big.Rat, bool) {
	if s == "" || len(s) > 64 || strings.ContainsAny(s, "/xXpP_") {
		return nil, false
	}
	r, ok := new(big.Rat).SetString(s)
	return r, ok
}

// timeValue decodes a datetime value into the range it stands for: a day
// "YYYY-MM-DD" or a relative day (reldate.go) in the compiler's time zone is
// [its start, the next day's start); an RFC 3339 instant t is [t, t + 1ms).
func (c *compiler) timeValue(raw json.RawMessage) (time.Time, time.Time, string) {
	s, reason := stringValue(raw)
	if reason != "" {
		return time.Time{}, time.Time{}, reason
	}
	if d, ok := relativeDay(s, c.clock(), c.location()); ok {
		s = d
	}
	if day, err := time.ParseInLocation(time.DateOnly, s, c.location()); err == nil {
		return day.UTC(), day.AddDate(0, 0, 1).UTC(), ""
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, time.Time{}, ReasonValue
	}
	t = t.UTC().Truncate(time.Millisecond)
	return t, t.Add(time.Millisecond), ""
}

// compileSearch returns the match document of the quick search: every word
// must occur (case-insensitive) in at least one of the list's search fields:
// in a text as it is stored, in a choice or status in the title of its
// value, in a number in its digits (a decimal comma counts as a point).
func (c *compiler) compileSearch(search string) (bson.D, error) {
	search = strings.TrimSpace(search)
	if search == "" {
		return bson.D{}, nil
	}
	if utf8.RuneCountInString(search) > maxSearchLen {
		return nil, &FilterError{Path: []int{}, Reason: ReasonSearch}
	}
	words := strings.Fields(search)
	if len(words) > maxSearchWord {
		words = words[:maxSearchWord]
	}
	var and bson.A
	for _, w := range words {
		var or bson.A
		for _, name := range c.l.Search {
			if m := searchField(c.l, name, w); m != nil {
				or = append(or, m)
			}
		}
		if len(or) == 0 { // a word that no field can have: nothing matches
			or = append(or, bson.D{{Key: "_id", Value: bson.D{{Key: "$exists", Value: false}}}})
		}
		and = append(and, bson.D{{Key: "$or", Value: or}})
	}
	if len(and) == 1 {
		return and[0].(bson.D), nil
	}
	return bson.D{{Key: "$and", Value: and}}, nil
}

var searchNumberRE = regexp.MustCompile(`^-?[0-9]*\.?[0-9]*$`)

// searchField returns the match document of the search word w in the field
// name; nil if the field cannot have it.
func searchField(l *List, name, w string) bson.D {
	contains := bson.Regex{Pattern: regexp.QuoteMeta(w), Options: "i"}
	f, _ := l.Field(name)
	switch f.Type {
	case TypeChoice:
		var keys bson.A
		for _, o := range f.Options {
			if strings.Contains(strings.ToLower(o.Title), strings.ToLower(w)) {
				keys = append(keys, o.Value)
			}
		}
		if len(keys) == 0 {
			return nil
		}
		return bson.D{{Key: name, Value: bson.D{{Key: "$in", Value: keys}}}}
	case TypeInt, TypeNumber:
		digits := strings.ReplaceAll(w, ",", ".")
		if !searchNumberRE.MatchString(digits) || strings.Trim(digits, "-.") == "" {
			return nil
		}
		return bson.D{{Key: "$expr", Value: bson.D{{Key: "$regexMatch", Value: bson.D{
			{Key: "input", Value: bson.D{{Key: "$toString", Value: "$" + name}}},
			{Key: "regex", Value: regexp.QuoteMeta(digits)},
		}}}}}
	case TypeBool, TypeDateTime:
		return nil
	case TypeRows, TypeMLText:
		if len(f.textFields()) == 0 {
			return nil
		}
		return tableMatch(f, contains)
	}
	return bson.D{{Key: name, Value: contains}}
}

// tableMatch matches the documents of which a row of the table field f has
// v (a value or a regular expression) in one of its text sub-fields.
func tableMatch(f *Field, v any) bson.D {
	var or bson.A
	for _, sf := range f.textFields() {
		or = append(or, bson.D{{Key: f.Name + "." + sf.Name, Value: v}})
	}
	switch len(or) {
	case 0:
		return bson.D{{Key: "_id", Value: bson.D{{Key: "$exists", Value: false}}}} // nothing
	case 1:
		return or[0].(bson.D)
	}
	return bson.D{{Key: "$or", Value: or}}
}

// and combines match documents, leaving out empty ones.
func and(parts ...bson.D) bson.D {
	var a bson.A
	for _, p := range parts {
		if len(p) > 0 {
			a = append(a, p)
		}
	}
	switch len(a) {
	case 0:
		return bson.D{}
	case 1:
		return a[0].(bson.D)
	}
	return bson.D{{Key: "$and", Value: a}}
}
