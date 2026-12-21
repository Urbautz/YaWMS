package list

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Values go to the client as JSON:
//   - _id as "id", a hex string;
//   - int and long as numbers, decimal128 as a string with the exact
//     decimal ("1500.5"), so no precision is lost on the way;
//   - dates as RFC 3339 in UTC with milliseconds;
//   - group keys of datetimes as the day, "YYYY-MM-DD" in the request's
//     time zone.

// Row is one document as the client gets it.
type Row map[string]any

// Aggregates of one field: distinct non-empty values, and for numbers the sum.
type Aggregates struct {
	Distinct int64 `json:"distinct"`
	Sum      any   `json:"sum,omitempty"`
}

// Group is one group of a groups request.
type Group struct {
	Key        any                   `json:"key"`
	Count      int64                 `json:"count"`
	Aggregates map[string]Aggregates `json:"aggregates"`
}

// Totals are the aggregates over all matching documents.
type Totals struct {
	Count      int64                 `json:"count"`
	Aggregates map[string]Aggregates `json:"aggregates"`
}

// Result answers a Query: rows or groups, with the total number of them.
type Result struct {
	Rows   []Row   `json:"rows,omitempty"`
	Groups []Group `json:"groups,omitempty"`
	// Total is the number of matching rows (rows mode) or groups (groups mode).
	Total  int64   `json:"total"`
	Totals *Totals `json:"totals,omitempty"`
}

// Value is one value of a values request.
type Value struct {
	Value any   `json:"value"`
	Count int64 `json:"count"`
}

// facetResult is what the $facet stage of a compiled query returns.
type facetResult struct {
	Rows   []bson.D `bson:"rows"`
	Groups []bson.D `bson:"groups"`
	Total  []struct {
		N int64 `bson:"n"`
	} `bson:"total"`
	Totals []bson.D `bson:"totals"`
}

// decodeResult turns the $facet document into the result for the client.
func (l *List) decodeResult(c *Compiled, fr facetResult) Result {
	res := Result{Rows: []Row{}}
	if len(fr.Total) > 0 {
		res.Total = fr.Total[0].N
	}
	if c.GroupField != nil {
		res.Rows = nil
		res.Groups = []Group{}
		for _, g := range fr.Groups {
			res.Groups = append(res.Groups, Group{
				Key:        encodeKey(c.GroupField, lookup(g, "_id"), c.Loc),
				Count:      toInt64(lookup(g, "count")),
				Aggregates: decodeAggregates(c.Aggregate, g),
			})
		}
	} else {
		for _, d := range fr.Rows {
			res.Rows = append(res.Rows, EncodeRow(d))
		}
	}
	if c.Totals {
		// Nothing matched: $group has no output, every aggregate is zero.
		t := bson.D{}
		if len(fr.Totals) > 0 {
			t = fr.Totals[0]
		}
		res.Totals = &Totals{Count: toInt64(lookup(t, "count")), Aggregates: decodeAggregates(c.Aggregate, t)}
	}
	return res
}

func decodeAggregates(fields []*Field, d bson.D) map[string]Aggregates {
	out := make(map[string]Aggregates, len(fields))
	for _, f := range fields {
		a := Aggregates{Distinct: toInt64(lookup(d, "d_"+f.Name))}
		if f.summable() {
			a.Sum = EncodeValue(lookup(d, "s_"+f.Name))
		}
		out[f.Name] = a
	}
	return out
}

// EncodeRow turns a document into a Row.
func EncodeRow(d bson.D) Row {
	r := make(Row, len(d))
	for _, e := range d {
		if e.Key == "_id" {
			r["id"] = EncodeValue(e.Value)
			continue
		}
		r[e.Key] = EncodeValue(e.Value)
	}
	return r
}

// EncodeValue converts a BSON value for JSON.
func EncodeValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case bson.ObjectID:
		return x.Hex()
	case bson.Decimal128:
		return x.String()
	case int32:
		return int64(x)
	case bson.DateTime:
		return formatTime(x.Time())
	case time.Time:
		return formatTime(x)
	case bson.D:
		m := make(map[string]any, len(x))
		for _, e := range x {
			m[e.Key] = EncodeValue(e.Value)
		}
		return m
	case bson.A:
		a := make([]any, len(x))
		for i, e := range x {
			a[i] = EncodeValue(e)
		}
		return a
	}
	return v
}

func formatTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z07:00") }

// encodeKey converts a group key; days of datetimes become "YYYY-MM-DD".
func encodeKey(f *Field, v any, loc *time.Location) any {
	if f.Type == TypeDateTime {
		var t time.Time
		switch x := v.(type) {
		case bson.DateTime:
			t = x.Time()
		case time.Time:
			t = x
		default:
			return nil
		}
		return t.In(loc).Format(time.DateOnly)
	}
	return EncodeValue(v)
}

func lookup(d bson.D, key string) any {
	for _, e := range d {
		if e.Key == key {
			return e.Value
		}
	}
	return nil
}

func toInt64(v any) int64 {
	switch x := v.(type) {
	case int32:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	}
	return 0
}
