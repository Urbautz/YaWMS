package list

import (
	"encoding/json"
	"slices"
	"strings"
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
// Aggregates are computed per field with the functions the request names
// (AggFn): the number of distinct non-empty values, sum, average, minimum,
// maximum, or for yes/no fields the number of yes or no. A field named
// without a function gets its default: distinct values, and for numbers
// also the sum. Totals are the same over all matching documents.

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
	// Aggregate names the aggregates to compute: "field" (the field's
	// default ones) or "field:fn" (fn an AggFn). Absent: the defaults of
	// all fields that are not hidden; an empty list: none.
	Aggregate []string `json:"aggregate"`
	// TimeZone is the IANA time zone for days in the filter and for grouping
	// by day, e.g. "Europe/Berlin"; empty: UTC.
	TimeZone string `json:"timeZone,omitempty"`
	// AsOf, an RFC 3339 time, asks for the documents as they were then,
	// rebuilt from the history (history.go); empty: as they are now.
	AsOf string `json:"asOf,omitempty"`
	// Lang is the language (base.language code) Multi Language Texts are
	// sorted by: the text in it, else the first one. Empty or unknown: the
	// first one.
	Lang string `json:"lang,omitempty"`
	// scope limits the documents beyond the request: the companies of the
	// session (scope.go). Set by the Engine.
	scope bson.D
}

// GroupMode reports whether the request is for groups.
func (q *Query) GroupMode() bool { return len(q.GroupPath) < len(q.Group) }

// Compiled is a request ready to run.
type Compiled struct {
	Pipeline bson.A
	// GroupField is the field grouped by in groups mode, else nil.
	GroupField *Field
	Aggregate  []Agg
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
	asOf, err := l.asOfStages(q.AsOf)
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

	sort, sortKeys, err := l.sortDoc(q.Sort, q.Lang)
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

	out.Pipeline = append(append(asOf, l.stages...), bson.D{{Key: "$match", Value: and(append([]bson.D{q.scope, match, search}, path...)...)}})
	// Dropped before the rows are sorted: not only are they not wanted, a
	// sort would hold all of them in memory.
	if drop := l.detailOnly(); len(drop) > 0 {
		out.Pipeline = append(out.Pipeline, bson.D{{Key: "$unset", Value: drop}})
	}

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
		var rows bson.A
		if len(sortKeys) > 0 {
			rows = append(rows, bson.D{{Key: "$addFields", Value: sortKeys}})
		}
		facet = bson.D{
			{Key: "rows", Value: append(rows,
				bson.D{{Key: "$sort", Value: sort}},
				bson.D{{Key: "$skip", Value: offset}},
				bson.D{{Key: "$limit", Value: limit}},
				bson.D{{Key: "$project", Value: l.projection()}},
			)},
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
// default), then _id, so that pages are stable. A Multi Language Text is
// sorted by its text in lang: keys are the fields to add before the sort
// ($addFields), mltextSortKey(field) each.
func (l *List) sortDoc(sorts []Sort, lang string) (sort, keys bson.D, err error) {
	if len(sorts) == 0 {
		sorts = l.DefaultSort
	}
	if len(sorts) > maxSort {
		return nil, nil, &FilterError{Path: []int{}, Reason: ReasonSort}
	}
	if len(lang) > 35 {
		lang = ""
	}
	d := bson.D{}
	for _, s := range sorts {
		f, ok := l.Field(s.Field)
		if !ok || f.DetailOnly || hasKey(d, s.Field) {
			return nil, nil, &FilterError{Path: []int{}, Field: s.Field, Reason: ReasonSort}
		}
		dir := 1
		if s.Desc {
			dir = -1
		}
		key := s.Field
		if f.Type == TypeMLText {
			key = mltextSortKey(f.Name)
			keys = append(keys, bson.E{Key: key, Value: mltextIn(f.Name, lang)})
		}
		d = append(d, bson.E{Key: key, Value: dir})
	}
	return append(d, bson.E{Key: "_id", Value: 1}), keys, nil
}

// mltextSortKey is the field a Multi Language Text is sorted by (never
// stored: the projection after the sort drops it).
func mltextSortKey(name string) string { return "_sort_" + strings.ReplaceAll(name, ".", "~") }

// mltextIn is the expression of the text of the Multi Language Text field
// name in lang, else its first text; null if it has none.
func mltextIn(name, lang string) bson.D {
	first := bson.D{{Key: "$first", Value: "$$t." + MLTextText}}
	if lang == "" {
		return bson.D{{Key: "$let", Value: bson.D{
			{Key: "vars", Value: bson.D{{Key: "t", Value: bson.D{{Key: "$ifNull", Value: bson.A{"$" + name, bson.A{}}}}}}},
			{Key: "in", Value: first},
		}}}
	}
	inLang := bson.D{{Key: "$first", Value: bson.D{{Key: "$map", Value: bson.D{
		{Key: "input", Value: bson.D{{Key: "$filter", Value: bson.D{
			{Key: "input", Value: "$$t"},
			{Key: "cond", Value: bson.D{{Key: "$eq", Value: bson.A{"$$this." + MLTextLang, lang}}}},
		}}}},
		{Key: "in", Value: "$$this." + MLTextText},
	}}}}}
	return bson.D{{Key: "$let", Value: bson.D{
		{Key: "vars", Value: bson.D{{Key: "t", Value: bson.D{{Key: "$ifNull", Value: bson.A{"$" + name, bson.A{}}}}}}},
		{Key: "in", Value: bson.D{{Key: "$ifNull", Value: bson.A{inLang, first}}}},
	}}}
}

func hasKey(d bson.D, k string) bool {
	for _, e := range d {
		if e.Key == k {
			return true
		}
	}
	return false
}

// AggFn is an aggregate function of a field.
type AggFn string

const (
	AggDistinct AggFn = "distinct" // distinct non-empty values; every type
	AggSum      AggFn = "sum"      // numbers
	AggAvg      AggFn = "avg"      // numbers
	AggMin      AggFn = "min"      // every type but yes/no
	AggMax      AggFn = "max"      // every type but yes/no
	AggYes      AggFn = "yes"      // yes/no: how many are yes
	AggNo       AggFn = "no"       // yes/no: how many are no
)

// key is the key of the function's accumulator of the field: <prefix><field>,
// with the dots of embedded fields (address.locality) as "~": keys of $group
// cannot have dots.
func (fn AggFn) key(f *Field) string { return fn.prefix() + strings.ReplaceAll(f.Name, ".", "~") }

// prefix is the start of the key of the function's accumulators.
func (fn AggFn) prefix() string {
	switch fn {
	case AggDistinct:
		return "d_"
	case AggSum:
		return "s_"
	case AggAvg:
		return "a_"
	case AggMin:
		return "n_"
	case AggMax:
		return "x_"
	case AggYes:
		return "y_"
	case AggNo:
		return "o_"
	}
	return ""
}

// allowsAgg reports whether fn applies to the field's type. Lists of codes
// have none.
func (f *Field) allowsAgg(fn AggFn) bool {
	if f.DetailOnly || f.Type == TypeCodes || isTable(f.Type) {
		return false
	}
	switch fn {
	case AggDistinct:
		return true
	case AggSum, AggAvg:
		return f.summable()
	case AggMin, AggMax:
		return f.Type != TypeBool
	case AggYes, AggNo:
		return f.Type == TypeBool
	}
	return false
}

// defaultAggs are the functions of a field named without one.
func (f *Field) defaultAggs() []AggFn {
	if f.DetailOnly || f.Type == TypeCodes || isTable(f.Type) {
		return nil
	}
	if f.summable() {
		return []AggFn{AggDistinct, AggSum}
	}
	return []AggFn{AggDistinct}
}

// Agg is a field with the aggregate functions to compute for it.
type Agg struct {
	Field *Field
	Fns   []AggFn
}

// aggregateFields resolves the requested aggregates ("field" or
// "field:fn"), merged per field in the order first named; nil means the
// defaults of every field that is not hidden.
func (l *List) aggregateFields(specs []string) ([]Agg, error) {
	var out []Agg
	if specs == nil {
		for i := range l.Fields {
			if f := &l.Fields[i]; !f.Hidden && len(f.defaultAggs()) > 0 {
				out = append(out, Agg{Field: f, Fns: f.defaultAggs()})
			}
		}
		return out, nil
	}
	for _, spec := range specs {
		name, fnName, hasFn := strings.Cut(spec, ":")
		f, ok := l.Field(name)
		if !ok {
			return nil, &FilterError{Path: []int{}, Field: name, Reason: ReasonUnknownField}
		}
		fns := f.defaultAggs()
		if hasFn {
			fn := AggFn(fnName)
			if !f.allowsAgg(fn) {
				return nil, &FilterError{Path: []int{}, Field: name, Reason: ReasonAggregate}
			}
			fns = []AggFn{fn}
		}
		i := slices.IndexFunc(out, func(a Agg) bool { return a.Field == f })
		if i < 0 {
			out = append(out, Agg{Field: f})
			i = len(out) - 1
		}
		for _, fn := range fns {
			if !slices.Contains(out[i].Fns, fn) {
				out[i].Fns = append(out[i].Fns, fn)
			}
		}
	}
	return out, nil
}

// accumulators are the $group accumulators of the aggregates, one per field
// and function: d_<field> the set of distinct values, s_ the sum, a_ the
// average, n_ the minimum, x_ the maximum, y_ and o_ the yes and no counts.
// $addToSet keeps every distinct value in memory, which is fine for master
// data; big collections (stock) will need a separate $group per field.
func accumulators(aggs []Agg) bson.D {
	var d bson.D
	for _, a := range aggs {
		ref := "$" + a.Field.Name
		for _, fn := range a.Fns {
			var acc bson.D
			switch fn {
			case AggDistinct:
				acc = bson.D{{Key: "$addToSet", Value: ref}}
			case AggSum:
				acc = bson.D{{Key: "$sum", Value: ref}}
			case AggAvg:
				acc = bson.D{{Key: "$avg", Value: ref}}
			case AggMin:
				acc = bson.D{{Key: "$min", Value: ref}}
			case AggMax:
				acc = bson.D{{Key: "$max", Value: ref}}
			case AggYes, AggNo:
				acc = bson.D{{Key: "$sum", Value: bson.D{{Key: "$cond", Value: bson.A{
					bson.D{{Key: "$eq", Value: bson.A{ref, fn == AggYes}}}, 1, 0,
				}}}}}
			}
			d = append(d, bson.E{Key: fn.key(a.Field), Value: acc})
		}
	}
	return d
}

// sizes is the $project after the accumulators: distinct sets become
// counts, the other accumulators stay as they are.
func sizes(aggs []Agg) bson.D {
	d := bson.D{{Key: "count", Value: 1}}
	for _, a := range aggs {
		for _, fn := range a.Fns {
			key := fn.key(a.Field)
			if fn == AggDistinct {
				d = append(d, bson.E{Key: key, Value: bson.D{{Key: "$size", Value: "$" + key}}})
			} else {
				d = append(d, bson.E{Key: key, Value: 1})
			}
		}
	}
	return d
}

// detailOnly are the names of the fields that a query leaves out (Field.DetailOnly).
func (l *List) detailOnly() bson.A {
	var out bson.A
	for _, f := range l.Fields {
		if f.DetailOnly {
			out = append(out, f.Name)
		}
	}
	return out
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
	v, reason := c.parseValue(f, raw)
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
	scope    bson.D // as Query.scope
}

// CompileValues builds the pipeline of a values request: [{_id: value,
// count}]. With AsOf it runs on the history collection, like Compile. The
// values of a codes field are its single codes, each with the number of
// documents that have it.
func (l *List) CompileValues(q ValuesQuery) (bson.A, *Field, error) {
	f, ok := l.Field(q.Field)
	if !ok || !f.Groupable() && f.Type != TypeCodes {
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
	if q.Prefix != "" && (isText(f.Type) || f.Type == TypeCodes) {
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
	asOf, err := l.asOfStages(q.AsOf)
	if err != nil {
		return nil, nil, err
	}
	p := append(append(asOf, l.stages...), bson.D{{Key: "$match", Value: and(q.scope, match, search)}})
	if f.Type == TypeCodes {
		p = append(p, bson.D{{Key: "$unwind", Value: "$" + f.Name}})
	}
	if len(prefix) > 0 {
		p = append(p, bson.D{{Key: "$match", Value: prefix}})
	}
	return append(p,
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
