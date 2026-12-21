package list

import (
	"encoding/json"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// A list request has two modes:
//
//   - rows: the documents of the list (or of one opened group) in the
//     requested order, one page at a time;
//   - groups: with Group set and fewer GroupPath keys than Group levels, the
//     groups of the next level inside the opened ones, each with its count
//     and aggregates.
//
// Aggregates are, per field: the number of distinct non-empty values, and
// for numbers their sum. Totals are the same over all matching documents.

// More request limits (filter.go has the others).
const (
	maxGroup     = 3   // grouping levels
	maxLimit     = 500 // rows or groups per page
	maxSort      = 5   // sort keys
	maxValuesOut = 200 // values returned by a values request
	defaultLimit = 100
)

// Query is a list request.
type Query struct {
	Filter *Node    `json:"filter,omitempty"`
	Search string   `json:"search,omitempty"`
	Sort   []Sort   `json:"sort,omitempty"`
	Group  []string `json:"group,omitempty"`
	// GroupPath holds the keys of the opened groups, outermost first, as the
	// groups request returned them.
	GroupPath []json.RawMessage `json:"groupPath,omitempty"`
	Offset    int               `json:"offset,omitempty"`
	Limit     int               `json:"limit,omitempty"`
	// Totals asks for the aggregates over all matching documents.
	Totals bool `json:"totals,omitempty"`
	// Aggregate names the fields to compute aggregates for; empty: all
	// fields that are not hidden.
	Aggregate []string `json:"aggregate,omitempty"`
	// TimeZone is the IANA time zone for days in the filter and for grouping
	// by day, e.g. "Europe/Berlin"; empty: UTC.
	TimeZone string `json:"timeZone,omitempty"`
	// AsOf, an RFC 3339 time, asks for the documents as they were then,
	// rebuilt from the history (history.go); empty: as they are now.
	AsOf string `json:"asOf,omitempty"`
}

// GroupMode reports whether the request is for groups.
func (q *Query) GroupMode() bool { return len(q.GroupPath) < len(q.Group) }

// Compiled is a request ready to run.
type Compiled struct {
	Pipeline bson.A
	// GroupField is the field grouped by in groups mode, else nil.
	GroupField *Field
	Aggregate  []*Field
	// Totals: the result has totals (rows mode, asked for).
	Totals bool
	Loc    *time.Location
	// History: the pipeline runs on the history collection (AsOf).
	History bool
}

// Compile checks q against the list and builds its aggregation pipeline:
// $match, then one $facet with {rows|groups: […], total: [{n}], totals:
// [{…}]}.
func (l *List) Compile(q Query) (*Compiled, error) {
	loc, err := location(q.TimeZone)
	if err != nil {
		return nil, err
	}
	c := &compiler{l: l, loc: loc}
	out := &Compiled{Loc: loc}
	asOf, err := asOfStages(q.AsOf)
	if err != nil {
		return nil, err
	}
	out.History = asOf != nil

	match, err := c.compileFilter(q.Filter)
	if err != nil {
		return nil, err
	}
	search, err := c.compileSearch(q.Search)
	if err != nil {
		return nil, err
	}

	// Grouping levels and the opened groups.
	if len(q.Group) > maxGroup || len(q.GroupPath) > len(q.Group) {
		return nil, &FilterError{Path: []int{}, Reason: ReasonGroup}
	}
	var groupFields []*Field
	for _, name := range q.Group {
		f, ok := l.Field(name)
		if !ok || !f.Groupable() || slices.Contains(groupFields, f) {
			return nil, &FilterError{Path: []int{}, Field: name, Reason: ReasonGroup}
		}
		groupFields = append(groupFields, f)
	}
	var path []bson.D
	for i, raw := range q.GroupPath {
		d, reason := c.groupKeyMatch(groupFields[i], raw)
		if reason != "" {
			return nil, &FilterError{Path: []int{}, Field: groupFields[i].Name, Reason: reason}
		}
		path = append(path, d)
	}

	sort, err := l.sortDoc(q.Sort)
	if err != nil {
		return nil, err
	}
	out.Aggregate, err = l.aggregateFields(q.Aggregate)
	if err != nil {
		return nil, err
	}

	offset, limit := q.Offset, q.Limit
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)

	out.Pipeline = append(asOf, bson.D{{Key: "$match", Value: and(append([]bson.D{match, search}, path...)...)}})

	var facet bson.D
	if q.GroupMode() {
		gf := groupFields[len(q.GroupPath)]
		out.GroupField = gf
		desc := false
		for _, s := range q.Sort {
			if s.Field == gf.Name {
				desc = s.Desc
				break
			}
		}
		dir := 1
		if desc {
			dir = -1
		}
		key := c.groupKeyExpr(gf)
		group := bson.D{{Key: "_id", Value: key}, {Key: "count", Value: bson.D{{Key: "$sum", Value: 1}}}}
		group = append(group, accumulators(out.Aggregate)...)
		facet = bson.D{
			{Key: "groups", Value: bson.A{
				bson.D{{Key: "$group", Value: group}},
				bson.D{{Key: "$sort", Value: bson.D{{Key: "_id", Value: dir}}}},
				bson.D{{Key: "$skip", Value: offset}},
				bson.D{{Key: "$limit", Value: limit}},
				bson.D{{Key: "$project", Value: sizes(out.Aggregate)}},
			}},
			{Key: "total", Value: bson.A{
				bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: key}}}},
				bson.D{{Key: "$count", Value: "n"}},
			}},
		}
	} else {
		facet = bson.D{
			{Key: "rows", Value: bson.A{
				bson.D{{Key: "$sort", Value: sort}},
				bson.D{{Key: "$skip", Value: offset}},
				bson.D{{Key: "$limit", Value: limit}},
				bson.D{{Key: "$project", Value: l.projection()}},
			}},
			{Key: "total", Value: bson.A{bson.D{{Key: "$count", Value: "n"}}}},
		}
	}
	if q.Totals {
		out.Totals = true
		group := append(bson.D{{Key: "_id", Value: nil}, {Key: "count", Value: bson.D{{Key: "$sum", Value: 1}}}}, accumulators(out.Aggregate)...)
		facet = append(facet, bson.E{Key: "totals", Value: bson.A{
			bson.D{{Key: "$group", Value: group}},
			bson.D{{Key: "$project", Value: sizes(out.Aggregate)}},
		}})
	}
	out.Pipeline = append(out.Pipeline, bson.D{{Key: "$facet", Value: facet}})
	return out, nil
}

func location(name string) (*time.Location, error) {
	if name == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil || name == "Local" {
		return nil, &FilterError{Path: []int{}, Reason: ReasonTimeZone}
	}
	return loc, nil
}

// sortDoc returns the $sort document: the requested keys (else the list's
// default), then _id, so that pages are stable.
func (l *List) sortDoc(sorts []Sort) (bson.D, error) {
	if len(sorts) == 0 {
		sorts = l.DefaultSort
	}
	if len(sorts) > maxSort {
		return nil, &FilterError{Path: []int{}, Reason: ReasonSort}
	}
	d := bson.D{}
	for _, s := range sorts {
		if _, ok := l.Field(s.Field); !ok || hasKey(d, s.Field) {
			return nil, &FilterError{Path: []int{}, Field: s.Field, Reason: ReasonSort}
		}
		dir := 1
		if s.Desc {
			dir = -1
		}
		d = append(d, bson.E{Key: s.Field, Value: dir})
	}
	return append(d, bson.E{Key: "_id", Value: 1}), nil
}

func hasKey(d bson.D, k string) bool {
	for _, e := range d {
		if e.Key == k {
			return true
		}
	}
	return false
}

// aggregateFields resolves the requested aggregate fields; none requested
// means every field that is not hidden.
func (l *List) aggregateFields(names []string) ([]*Field, error) {
	var out []*Field
	if len(names) == 0 {
		for i := range l.Fields {
			if !l.Fields[i].Hidden {
				out = append(out, &l.Fields[i])
			}
		}
		return out, nil
	}
	for _, n := range names {
		f, ok := l.Field(n)
		if !ok {
			return nil, &FilterError{Path: []int{}, Field: n, Reason: ReasonUnknownField}
		}
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out, nil
}

// accumulators are the $group accumulators of the aggregates: d_<field> the
// set of distinct values, s_<field> the sum. $addToSet keeps every distinct
// value in memory, which is fine for master data; big collections (stock)
// will need a separate $group per field.
func accumulators(fields []*Field) bson.D {
	var d bson.D
	for _, f := range fields {
		d = append(d, bson.E{Key: "d_" + f.Name, Value: bson.D{{Key: "$addToSet", Value: "$" + f.Name}}})
		if f.summable() {
			d = append(d, bson.E{Key: "s_" + f.Name, Value: bson.D{{Key: "$sum", Value: "$" + f.Name}}})
		}
	}
	return d
}

// sizes is the $project after the accumulators: distinct sets become counts.
func sizes(fields []*Field) bson.D {
	d := bson.D{{Key: "count", Value: 1}}
	for _, f := range fields {
		d = append(d, bson.E{Key: "d_" + f.Name, Value: bson.D{{Key: "$size", Value: "$d_" + f.Name}}})
		if f.summable() {
			d = append(d, bson.E{Key: "s_" + f.Name, Value: 1})
		}
	}
	return d
}

// projection returns the list's fields (plus _id, which is always there).
func (l *List) projection() bson.D {
	d := bson.D{}
	for _, f := range l.Fields {
		d = append(d, bson.E{Key: f.Name, Value: 1})
	}
	return d
}

// groupKeyExpr is the expression grouped by: the field, or for datetimes
// the start of its day in the request's time zone.
func (c *compiler) groupKeyExpr(f *Field) any {
	if f.Type == TypeDateTime {
		return bson.D{{Key: "$dateTrunc", Value: bson.D{
			{Key: "date", Value: "$" + f.Name},
			{Key: "unit", Value: "day"},
			{Key: "timezone", Value: c.loc.String()},
		}}}
	}
	return "$" + f.Name
}

// groupKeyMatch is the condition that selects the documents of one group,
// by the key the groups request returned (null: no value).
func (c *compiler) groupKeyMatch(f *Field, raw json.RawMessage) (bson.D, string) {
	if isNull(raw) {
		return bson.D{{Key: f.Name, Value: nil}}, ""
	}
	if f.Type == TypeDateTime {
		start, end, reason := c.timeValue(raw)
		if reason != "" {
			return nil, reason
		}
		return op2(f.Name, "$gte", start, "$lt", end), ""
	}
	v, reason := parseValue(f, raw)
	if reason != "" {
		return nil, reason
	}
	return bson.D{{Key: f.Name, Value: v}}, ""
}

// ValuesQuery asks for the distinct values of a field (with how many
// documents have each), for the value picker of the filter.
type ValuesQuery struct {
	Field  string `json:"field"`
	Filter *Node  `json:"filter,omitempty"`
	Search string `json:"search,omitempty"`
	// Prefix keeps only values that contain it (texts only).
	Prefix   string `json:"prefix,omitempty"`
	Limit    int    `json:"limit,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
	AsOf     string `json:"asOf,omitempty"`
}

// CompileValues builds the pipeline of a values request: [{_id: value,
// count}]. With AsOf it runs on the history collection, like Compile.
func (l *List) CompileValues(q ValuesQuery) (bson.A, *Field, error) {
	f, ok := l.Field(q.Field)
	if !ok || !f.Groupable() {
		return nil, nil, &FilterError{Path: []int{}, Field: q.Field, Reason: ReasonUnknownField}
	}
	loc, err := location(q.TimeZone)
	if err != nil {
		return nil, nil, err
	}
	c := &compiler{l: l, loc: loc}
	match, err := c.compileFilter(q.Filter)
	if err != nil {
		return nil, nil, err
	}
	search, err := c.compileSearch(q.Search)
	if err != nil {
		return nil, nil, err
	}
	var prefix bson.D
	if q.Prefix != "" && isText(f.Type) {
		p, reason := stringValue(mustJSON(q.Prefix))
		if reason != "" {
			return nil, nil, &FilterError{Path: []int{}, Field: f.Name, Reason: reason}
		}
		prefix = bson.D{{Key: f.Name, Value: bson.Regex{Pattern: LikePattern(p), Options: "i"}}}
	}
	limit := q.Limit
	if limit <= 0 || limit > maxValuesOut {
		limit = maxValuesOut
	}
	asOf, err := asOfStages(q.AsOf)
	if err != nil {
		return nil, nil, err
	}
	return append(asOf,
		bson.D{{Key: "$match", Value: and(match, search, prefix)}},
		bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: c.groupKeyExpr(f)}, {Key: "count", Value: bson.D{{Key: "$sum", Value: 1}}}}}},
		bson.D{{Key: "$sort", Value: bson.D{{Key: "_id", Value: 1}}}},
		bson.D{{Key: "$limit", Value: limit}},
	), f, nil
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
