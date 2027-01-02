package list

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/schema"
)

// testCatalog holds the system lists.
func testCatalog(t *testing.T) *Catalog {
	t.Helper()
	defs, err := store.LoadDefinitions(schema.FS)
	if err != nil {
		t.Fatal(err)
	}
	return NewCatalog(defs, nil)
}

func deviceTypes(t *testing.T) *List {
	t.Helper()
	l, ok := testCatalog(t).Get("base.devicetype")
	if !ok {
		t.Fatal("list base.devicetype missing")
	}
	return l
}

func node(t *testing.T, js string) *Node {
	t.Helper()
	var n Node
	if err := json.Unmarshal([]byte(js), &n); err != nil {
		t.Fatalf("bad test JSON %s: %v", js, err)
	}
	return &n
}

// ext renders a document as relaxed extended JSON, for readable comparisons.
func ext(t *testing.T, v any) string {
	t.Helper()
	b, err := bson.MarshalExtJSON(bson.D{{Key: "x", Value: v}}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	return s[len(`{"x":`) : len(s)-1]
}

func TestCompileFilter(t *testing.T) {
	l := deviceTypes(t)
	berlin, _ := time.LoadLocation("Europe/Berlin")
	tests := []struct {
		filter, want string
	}{
		{`{"op":"and","items":[]}`, `{}`},
		{`{"field":"code","op":"eq","value":"WEB"}`, `{"code":"WEB"}`},
		{`{"field":"code","op":"ne","value":"WEB"}`, `{"code":{"$ne":"WEB"}}`},
		{`{"field":"name","op":"like","value":"lift"}`, `{"name":{"$regularExpression":{"pattern":"lift","options":"i"}}}`},
		{`{"field":"name","op":"like","value":"F*t?"}`, `{"name":{"$regularExpression":{"pattern":"^F.*t.$","options":"i"}}}`},
		{`{"field":"name","op":"notLike","value":"a.b"}`, `{"name":{"$not":{"$regularExpression":{"pattern":"a\\.b","options":"i"}}}}`},
		{`{"field":"maxWeightKg","op":"gt","value":1000}`, `{"maxWeightKg":{"$gt":1000}}`},
		{`{"field":"maxWeightKg","op":"le","value":"12.5"}`, `{"maxWeightKg":{"$lte":{"$numberDecimal":"12.5"}}}`},
		{`{"field":"maxWeightKg","op":"between","values":[1,2]}`, `{"maxWeightKg":{"$gte":1,"$lte":2}}`},
		{`{"field":"code","op":"in","values":["WEB","FORKLIFT"]}`, `{"code":{"$in":["WEB","FORKLIFT"]}}`},
		{`{"field":"code","op":"notIn","values":["WEB"]}`, `{"code":{"$nin":["WEB"]}}`},
		{`{"field":"description","op":"empty"}`, `{"description":{"$in":[null,""]}}`},
		{`{"field":"maxWeightKg","op":"notEmpty"}`, `{"maxWeightKg":{"$nin":[null]}}`},
		{`{"field":"active","op":"eq","value":false}`, `{"active":false}`},
		// A day in Berlin (UTC+1 in winter) is [23:00 the day before, 23:00).
		{`{"field":"createdAt","op":"eq","value":"2026-12-21"}`,
			`{"createdAt":{"$gte":{"$date":"2026-12-20T23:00:00Z"},"$lt":{"$date":"2026-12-21T23:00:00Z"}}}`},
		{`{"field":"createdAt","op":"gt","value":"2026-12-21"}`, `{"createdAt":{"$gte":{"$date":"2026-12-21T23:00:00Z"}}}`},
		{`{"field":"createdAt","op":"le","value":"2026-12-21"}`, `{"createdAt":{"$lt":{"$date":"2026-12-21T23:00:00Z"}}}`},
		{`{"field":"createdAt","op":"between","values":["2026-12-01","2026-12-31"]}`,
			`{"createdAt":{"$gte":{"$date":"2026-11-30T23:00:00Z"},"$lt":{"$date":"2026-12-31T23:00:00Z"}}}`},
		// Brackets: (code = A or code = B) and not (active = false)
		{`{"op":"and","items":[{"op":"or","items":[{"field":"code","op":"eq","value":"A"},{"field":"code","op":"eq","value":"B"}]},{"op":"and","not":true,"items":[{"field":"active","op":"eq","value":false}]}]}`,
			`{"$and":[{"$or":[{"code":"A"},{"code":"B"}]},{"$nor":[{"active":false}]}]}`},
	}
	for _, tt := range tests {
		c := &compiler{l: l, loc: berlin}
		got, err := c.compileFilter(node(t, tt.filter))
		if err != nil {
			t.Errorf("%s: %v", tt.filter, err)
			continue
		}
		if s := ext(t, got); s != tt.want {
			t.Errorf("%s\n got %s\nwant %s", tt.filter, s, tt.want)
		}
	}
}

func TestCompileFilterErrors(t *testing.T) {
	l := deviceTypes(t)
	tests := []struct {
		filter string
		path   []int
		reason string
	}{
		{`{"field":"nope","op":"eq","value":"x"}`, []int{}, ReasonUnknownField},
		{`{"field":"code","op":"regex","value":"x"}`, []int{}, ReasonUnknownOp},
		{`{"op":"xor","items":[]}`, []int{}, ReasonUnknownOp},
		{`{"field":"active","op":"like","value":"x"}`, []int{}, ReasonOpNotAllowed},
		{`{"field":"maxWeightKg","op":"eq","value":"abc"}`, []int{}, ReasonValue},
		{`{"field":"maxWeightKg","op":"eq","value":"1/2"}`, []int{}, ReasonValue},
		{`{"field":"code","op":"eq","values":["a"]}`, []int{}, ReasonValueCount},
		{`{"field":"code","op":"in","values":[]}`, []int{}, ReasonValueCount},
		{`{"field":"code","op":"between","values":["a"]}`, []int{}, ReasonValueCount},
		{`{"field":"code","op":"eq","value":null}`, []int{}, ReasonValueCount},
		{`{"field":"createdAt","op":"eq","value":"yesterday"}`, []int{}, ReasonValue},
		{`{"field":"version","op":"eq","value":1.5}`, []int{}, ReasonValue},
		{`{"op":"and","items":[{"field":"code","op":"eq","value":"A"},{"op":"or","items":[{"field":"x","op":"eq","value":1}]}]}`, []int{1, 0}, ReasonUnknownField},
		{`{"field":"code","op":"eq","value":"` + strings.Repeat("A", maxValueLen+1) + `"}`, []int{}, ReasonTooLong},
	}
	for _, tt := range tests {
		c := &compiler{l: l, loc: time.UTC}
		_, err := c.compileFilter(node(t, tt.filter))
		var fe *FilterError
		if !errors.As(err, &fe) || fe.Reason != tt.reason || !slices.Equal(fe.Path, tt.path) {
			t.Errorf("%.80s: err = %v, want %s at %v", tt.filter, err, tt.reason, tt.path)
		}
	}

	// Too deep and too many.
	deep := `{"field":"code","op":"eq","value":"A"}`
	for range maxDepth + 1 {
		deep = `{"op":"and","items":[` + deep + `]}`
	}
	c := &compiler{l: l, loc: time.UTC}
	if _, err := c.compileFilter(node(t, deep)); !isReason(err, ReasonTooDeep) {
		t.Errorf("deep: %v", err)
	}
	many := strings.Repeat(`{"field":"code","op":"eq","value":"A"},`, maxConditions+1)
	c = &compiler{l: l, loc: time.UTC}
	if _, err := c.compileFilter(node(t, `{"op":"or","items":[`+strings.TrimSuffix(many, ",")+`]}`)); !isReason(err, ReasonTooMany) {
		t.Errorf("many: %v", err)
	}
}

func isReason(err error, reason string) bool {
	var fe *FilterError
	return errors.As(err, &fe) && fe.Reason == reason
}

func TestLikePattern(t *testing.T) {
	for in, want := range map[string]string{
		"abc": "abc", "a.c": `a\.c`, "F*": "^F.*$", "?X": "^.X$", "(1)*": `^\(1\).*$`,
	} {
		if got := LikePattern(in); got != want {
			t.Errorf("LikePattern(%q) = %q, want %q", in, got, want)
		}
		if _, err := regexp.Compile(LikePattern(in)); err != nil {
			t.Errorf("%q: %v", in, err)
		}
	}
}

func TestCompileSearch(t *testing.T) {
	c := &compiler{l: deviceTypes(t), loc: time.UTC}
	got, err := c.compileSearch("  fork  lift ")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"$and":[{"$or":[{"code":{"$regularExpression":{"pattern":"fork","options":"i"}}},{"name":{"$regularExpression":{"pattern":"fork","options":"i"}}},{"description":{"$regularExpression":{"pattern":"fork","options":"i"}}}]},` +
		`{"$or":[{"code":{"$regularExpression":{"pattern":"lift","options":"i"}}},{"name":{"$regularExpression":{"pattern":"lift","options":"i"}}},{"description":{"$regularExpression":{"pattern":"lift","options":"i"}}}]}]}`
	if s := ext(t, got); s != want {
		t.Errorf("got %s", s)
	}
}

func TestCompileQuery(t *testing.T) {
	l := deviceTypes(t)

	// Rows mode: match, then a facet with sorted page, total and totals.
	c, err := l.Compile(Query{
		Filter: node(t, `{"field":"active","op":"eq","value":true}`),
		Sort:   []Sort{{Field: "maxWeightKg", Desc: true}},
		Offset: 10, Limit: 5, Totals: true, Aggregate: []string{"code", "maxWeightKg"},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := ext(t, c.Pipeline)
	for _, want := range []string{
		`{"$match":{"active":true}}`,
		`{"$sort":{"maxWeightKg":-1,"_id":1}},{"$skip":10},{"$limit":5}`,
		`"total":[{"$count":"n"}]`,
		`{"$group":{"_id":null,"count":{"$sum":1},"d_code":{"$addToSet":"$code"},"d_maxWeightKg":{"$addToSet":"$maxWeightKg"},"s_maxWeightKg":{"$sum":"$maxWeightKg"}}}`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("pipeline lacks %s:\n%s", want, s)
		}
	}
	if c.GroupField != nil || !c.Totals {
		t.Errorf("rows mode expected")
	}

	// Groups mode, second level inside the group active = true; a datetime
	// level groups by day.
	c, err = l.Compile(Query{
		Group:     []string{"active", "updatedAt"},
		GroupPath: []json.RawMessage{json.RawMessage(`true`)},
		Sort:      []Sort{{Field: "updatedAt", Desc: true}},
		TimeZone:  "Europe/Berlin",
	})
	if err != nil {
		t.Fatal(err)
	}
	s = ext(t, c.Pipeline)
	for _, want := range []string{
		`{"$match":{"active":true}}`,
		`{"$group":{"_id":{"$dateTrunc":{"date":"$updatedAt","unit":"day","timezone":"Europe/Berlin"}},"count":{"$sum":1}`,
		`{"$sort":{"_id":-1}}`,
		`"total":[{"$group":{"_id":{"$dateTrunc"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("pipeline lacks %s:\n%s", want, s)
		}
	}
	if c.GroupField == nil || c.GroupField.Name != "updatedAt" {
		t.Errorf("GroupField = %v", c.GroupField)
	}

	// Chosen aggregate functions, merged per field; an empty list: none.
	c, err = l.Compile(Query{Totals: true, Aggregate: []string{"maxWeightKg:avg", "code:max", "maxWeightKg:min", "active:no"}})
	if err != nil {
		t.Fatal(err)
	}
	s = ext(t, c.Pipeline)
	want := `{"$group":{"_id":null,"count":{"$sum":1},"a_maxWeightKg":{"$avg":"$maxWeightKg"},"n_maxWeightKg":{"$min":"$maxWeightKg"},` +
		`"x_code":{"$max":"$code"},"o_active":{"$sum":{"$cond":[{"$eq":["$active",false]},1,0]}}}}`
	if !strings.Contains(s, want) {
		t.Errorf("pipeline lacks %s:\n%s", want, s)
	}
	c, err = l.Compile(Query{Totals: true, Aggregate: []string{}})
	if err != nil || len(c.Aggregate) != 0 {
		t.Errorf("empty aggregate list: %+v, %v", c, err)
	}

	// Invalid requests.
	for _, q := range []Query{
		{Sort: []Sort{{Field: "nope"}}},
		{Sort: []Sort{{Field: "code"}, {Field: "code"}}},
		{Group: []string{"description"}}, // text: not groupable
		{Group: []string{"code", "code"}},
		{Group: []string{"code"}, GroupPath: []json.RawMessage{json.RawMessage(`"A"`), json.RawMessage(`"B"`)}},
		{TimeZone: "Mars/Olympus"},
		{Aggregate: []string{"nope"}},
		{Aggregate: []string{"code:sum"}},   // no sum of texts
		{Aggregate: []string{"active:min"}}, // no minimum of yes/no
		{Aggregate: []string{"maxWeightKg:yes"}},
		{Aggregate: []string{"code:median"}},
	} {
		if _, err := l.Compile(q); err == nil {
			t.Errorf("Compile(%+v) succeeded", q)
		}
	}
}

func TestValidate(t *testing.T) {
	l := deviceTypes(t)
	raw := func(m map[string]string) map[string]json.RawMessage {
		out := map[string]json.RawMessage{}
		for k, v := range m {
			out[k] = json.RawMessage(v)
		}
		return out
	}

	// Create: defaults fill in, numbers are long or decimal, empties left out.
	ch, err := l.Validate(raw(map[string]string{"code": `" REACH "`, "name": `"Reach truck"`, "maxWeightKg": `"1500.5"`, "description": `""`}), true)
	if err != nil {
		t.Fatal(err)
	}
	if got := ext(t, ch.Set); got != `{"code":"REACH","name":"Reach truck","maxWeightKg":{"$numberDecimal":"1500.5"},"active":true}` {
		t.Errorf("create set = %s", got)
	}
	ch, err = l.Validate(raw(map[string]string{"code": `"X"`, "name": `"X"`, "maxWeightKg": `2000`}), true)
	if err != nil || ext(t, ch.Set) != `{"code":"X","name":"X","maxWeightKg":2000,"active":true}` {
		t.Errorf("create set = %s, %v", ext(t, ch.Set), err)
	}
	if _, isLong := lookup(ch.Set, "maxWeightKg").(int64); !isLong {
		t.Errorf("maxWeightKg is %T, want int64", lookup(ch.Set, "maxWeightKg"))
	}

	// Update: only the fields sent; empty optional fields are removed.
	ch, err = l.Validate(raw(map[string]string{"name": `"New"`, "maxWeightKg": `null`, "description": `"  "`}), false)
	if err != nil || ext(t, ch.Set) != `{"name":"New"}` || !slices.Equal(ch.Unset, []string{"description", "maxWeightKg"}) {
		t.Errorf("update = %s %v, %v", ext(t, ch.Set), ch.Unset, err)
	}

	// Refused values.
	_, err = l.Validate(raw(map[string]string{
		"code": `"lower"`, "name": `""`, "maxWeightKg": `0`, "version": `3`, "nope": `1`, "active": `"yes"`,
		"description": `"` + strings.Repeat("x", 1001) + `"`,
	}), true)
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v", err)
	}
	want := map[string]string{
		"code": ReasonPattern, "name": ReasonRequired, "maxWeightKg": ReasonNotPositive, "version": ReasonReadOnly,
		"nope": ReasonUnknown, "active": ReasonInvalid, "description": ReasonTooLongText,
	}
	if fmt.Sprint(ve.Fields) != fmt.Sprint(want) {
		t.Errorf("fields = %v\nwant %v", ve.Fields, want)
	}
	_, err = l.Validate(raw(map[string]string{"code": `"NEW"`}), false)
	if !errors.As(err, &ve) || ve.Fields["code"] != ReasonImmutable {
		t.Errorf("immutable code: %v", err)
	}
	_, err = l.Validate(raw(map[string]string{}), true)
	if !errors.As(err, &ve) || ve.Fields["code"] != ReasonRequired || ve.Fields["name"] != ReasonRequired || len(ve.Fields) != 2 {
		t.Errorf("missing: %v", err)
	}
}

// TestStatusField: a new device can only be parked; which status may follow
// another is the store's to check, so the list lets every known one pass.
func TestStatusField(t *testing.T) {
	l, _ := testCatalog(t).Get("base.device")
	save := func(js string, create bool) (Changes, string) {
		t.Helper()
		var values map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &values); err != nil {
			t.Fatal(err)
		}
		ch, err := l.Validate(values, create)
		var ve *ValidationError
		if errors.As(err, &ve) {
			return ch, ve.Fields["status"]
		}
		return ch, ""
	}
	base := `"code":"FL-1","name":"F","deviceType":"FORKLIFT"`
	if ch, reason := save("{"+base+"}", true); reason != "" || lookup(ch.Set, "status") != "parked" {
		t.Errorf("new device: %v, %s", ch, reason)
	}
	for _, tt := range []struct {
		js     string
		create bool
		want   string
	}{
		{"{" + base + `,"status":"parked"}`, true, ""},
		{"{" + base + `,"status":"in_use"}`, true, ReasonInitial},
		{"{" + base + `,"status":"scrapped"}`, true, ReasonInvalid},
		{"{" + base + `,"status":null}`, true, ReasonRequired},
		{`{"status":"defective"}`, false, ""},
		{`{"status":""}`, false, ReasonRequired},
		{`{"status":3}`, false, ReasonInvalid},
	} {
		if _, reason := save(tt.js, tt.create); reason != tt.want {
			t.Errorf("%s: %q, want %q", tt.js, reason, tt.want)
		}
	}
	c := &compiler{l: l, loc: time.UTC}
	got, err := c.compileFilter(node(t, `{"field":"status","op":"in","values":["parked","in_use"]}`))
	if err != nil || ext(t, got) != `{"status":{"$in":["parked","in_use"]}}` {
		t.Errorf("filter: %v, %v", got, err)
	}
}

func TestEncode(t *testing.T) {
	id := bson.NewObjectID()
	d128, _ := bson.ParseDecimal128("1500.5")
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	r := EncodeRow(bson.D{{Key: "_id", Value: id}, {Key: "n", Value: int32(3)}, {Key: "d", Value: d128},
		{Key: "t", Value: bson.NewDateTimeFromTime(at)}, {Key: "a", Value: bson.A{"x"}}})
	b, _ := json.Marshal(r)
	want := `{"a":["x"],"d":"1500.5","id":"` + id.Hex() + `","n":3,"t":"2026-12-21T10:00:00.000Z"}`
	if string(b) != want {
		t.Errorf("got %s\nwant %s", b, want)
	}
}

// schemaProp is a property of a collection's $jsonSchema as a list sees it:
// properties of embedded objects (the address, measures) under their dotted name.
type schemaProp struct {
	name     string
	schema   bson.D
	required bool
}

// schemaProps returns the properties of sch, a $jsonSchema object; prefix
// is the dotted path of an embedded one, required whether it is required.
// Embedded objects come as their properties, except the omitted ones.
func schemaProps(sch bson.D, prefix string, required bool, omitted []string) []schemaProp {
	props, _ := lookup(sch, "properties").(bson.D)
	var req []any
	if r, ok := lookup(sch, "required").(bson.A); ok {
		req = r
	}
	var out []schemaProp
	for _, p := range props {
		ps := p.Value.(bson.D)
		name := prefix + p.Key
		isReq := required && slices.Contains(req, any(p.Key))
		if _, nested := lookup(ps, "properties").(bson.D); nested && prefix == "" && !slices.Contains(omitted, p.Key) {
			out = append(out, schemaProps(ps, name+".", isReq, nil)...)
			continue
		}
		out = append(out, schemaProp{name: name, schema: ps, required: isReq})
	}
	return out
}

// itemSchema is the schema of the values of an array property: its items,
// or those of the alternative with a pattern (["*"] or codes).
func itemSchema(ps bson.D) bson.D {
	if items, ok := lookup(ps, "items").(bson.D); ok {
		return items
	}
	alts, _ := lookup(ps, "oneOf").(bson.A)
	for _, a := range alts {
		if items, ok := lookup(a.(bson.D), "items").(bson.D); ok && lookup(items, "pattern") != nil {
			return items
		}
	}
	return nil
}

// TestListsMatchSchema keeps each list's fields in step with its
// collection's $jsonSchema: every schema property is a field or omitted on
// purpose (so a new one is not forgotten), and required fields, patterns and
// lengths agree; for codes fields those of the values.
func TestListsMatchSchema(t *testing.T) {
	defs, err := store.LoadDefinitions(schema.FS)
	if err != nil {
		t.Fatal(err)
	}
	for id, l := range testCatalog(t).lists {
		if l.ID != id {
			t.Errorf("list %s has ID %s", id, l.ID)
		}
		i := slices.IndexFunc(defs, func(c store.Collection) bool { return c.Name == l.Collection })
		if i < 0 {
			t.Errorf("%s: collection %s missing", id, l.Collection)
			continue
		}
		props := schemaProps(defs[i].Schema, "", true, l.Omitted)
		for _, p := range props {
			if p.name == "_id" || slices.Contains(l.Omitted, p.name) {
				continue
			}
			f, ok := l.Field(p.name)
			if !ok {
				t.Errorf("%s: schema property %s is not a field of the list", id, p.name)
				continue
			}
			ps := p.schema
			// Lists of codes always have a value ([] by default). Embedded
			// fields may be required where the schema needs one of them
			// (street or addressLines).
			always := f.Required || f.Type == TypeCodes && f.Default != nil
			if p.required != always && !f.ReadOnly && !(always && strings.Contains(f.Name, ".")) {
				t.Errorf("%s.%s: Required = %v, schema says %v", id, f.Name, f.Required, p.required)
			}
			if isTable(f.Type) {
				checkTableSchema(t, id, f, ps)
				continue
			}
			if f.Type == TypeCodes {
				if lookup(ps, "bsonType") != "array" {
					t.Errorf("%s.%s: codes, but the schema has no array", id, f.Name)
				}
				if ps = itemSchema(ps); ps == nil {
					t.Errorf("%s.%s: no item schema", id, f.Name)
					continue
				}
			}
			if pat, _ := lookup(ps, "pattern").(string); pat != f.Pattern {
				t.Errorf("%s.%s: Pattern = %q, schema %q", id, f.Name, f.Pattern, pat)
			}
			if enum, _ := lookup(ps, "enum").(bson.A); f.Type == TypeChoice && !f.catalogOptions || enum != nil {
				keys := bson.A{}
				for _, o := range f.Options {
					keys = append(keys, o.Value)
				}
				// A status field gets its values from the schema file; a plain choice has them in Go.
				if f.Type != TypeChoice || !slices.Equal(enum, keys) || f.IsStatus() && f.Default != f.Initial[0] {
					t.Errorf("%s.%s: %+v, schema values %v", id, f.Name, f, enum)
				}
			}
			if ml := lookup(ps, "maxLength"); ml != nil && toInt64(ml) != int64(f.MaxLength) && f.Type != TypeCode {
				t.Errorf("%s.%s: MaxLength = %d, schema %v", id, f.Name, f.MaxLength, ml)
			}
			if ml := lookup(ps, "minLength"); ml != nil && toInt64(ml) != int64(f.MinLength) {
				t.Errorf("%s.%s: MinLength = %d, schema %v", id, f.Name, f.MinLength, ml)
			}
		}
		for _, f := range l.Fields {
			// The stages of a derived list add fields (My tasks: the run's object).
			if !l.Derived && !slices.ContainsFunc(props, func(p schemaProp) bool { return p.name == f.Name }) {
				t.Errorf("%s: field %s is not in the schema", id, f.Name)
			}
		}
		for _, n := range l.Omitted {
			if !slices.ContainsFunc(props, func(p schemaProp) bool { return p.name == n }) {
				t.Errorf("%s: omitted %s is not in the schema", id, n)
			}
		}
		for _, n := range append(append([]string{l.Key, l.Label}, l.Search...), l.Unique...) {
			if _, ok := l.Field(n); !ok {
				t.Errorf("%s: %s is not a field", id, n)
			}
		}
		for _, lk := range l.Locks {
			if _, ok := l.Field(lk.Field); !ok {
				t.Errorf("%s: lock on %s, which is not a field", id, lk.Field)
			}
		}
	}
}

// checkTableSchema checks the sub-fields of the table field f against ps,
// the schema of its array: every property of the rows is a sub-field, with
// the same required flag and pattern, and lengths within the schema's (a
// Multi Language Text may be stricter than its type).
func checkTableSchema(t *testing.T, id string, f *Field, ps bson.D) {
	t.Helper()
	items, _ := lookup(ps, "items").(bson.D)
	if lookup(ps, "bsonType") != "array" || items == nil {
		t.Errorf("%s.%s: a table, but the schema has no array of objects", id, f.Name)
		return
	}
	if mx := lookup(ps, "maxItems"); mx == nil || toInt64(mx) != int64(f.MaxRows) {
		t.Errorf("%s.%s: MaxRows = %d, schema maxItems %v", id, f.Name, f.MaxRows, mx)
	}
	sub := schemaProps(items, "", true, nil)
	for _, p := range sub {
		sf, ok := f.subField(p.name)
		if !ok {
			t.Errorf("%s.%s: schema property %s is not a sub-field", id, f.Name, p.name)
			continue
		}
		if p.required != sf.Required {
			t.Errorf("%s.%s.%s: Required = %v, schema says %v", id, f.Name, sf.Name, sf.Required, p.required)
		}
		if pat, _ := lookup(p.schema, "pattern").(string); pat != sf.Pattern {
			t.Errorf("%s.%s.%s: Pattern = %q, schema %q", id, f.Name, sf.Name, sf.Pattern, pat)
		}
		if ml := lookup(p.schema, "maxLength"); ml != nil && int64(sf.MaxLength) > toInt64(ml) {
			t.Errorf("%s.%s.%s: MaxLength = %d, schema %v", id, f.Name, sf.Name, sf.MaxLength, ml)
		}
	}
	for _, sf := range f.Fields {
		if !slices.ContainsFunc(sub, func(p schemaProp) bool { return p.name == sf.Name }) {
			t.Errorf("%s.%s: sub-field %s is not in the schema", id, f.Name, sf.Name)
		}
	}
}

// TestReferences: every reference with a list names that collection's list
// and one of its fields, which refers back; every RefersTo field is covered
// by a reference of the list it refers to, so deletes check it.
func TestReferences(t *testing.T) {
	cat := testCatalog(t)
	for id, l := range cat.lists {
		for _, r := range l.References {
			if r.List == "" {
				continue
			}
			rl, ok := cat.Get(r.List)
			if !ok {
				t.Errorf("%s: reference %s.%s names unknown list %s", id, r.Collection, r.Field, r.List)
				continue
			}
			if rl.Collection != r.Collection {
				t.Errorf("%s: reference %s.%s: list %s is of %s", id, r.Collection, r.Field, r.List, rl.Collection)
			}
			f, ok := rl.Field(r.Field)
			for there, here := range r.With {
				if _, ok := rl.Field(there); !ok {
					t.Errorf("%s: reference %s.%s: with %s is not a field of %s", id, r.Collection, r.Field, there, r.List)
				}
				if _, ok := l.Field(here); !ok {
					t.Errorf("%s: reference %s.%s: with %s is not a field of %s", id, r.Collection, r.Field, here, id)
				}
			}
			switch {
			case !ok:
				t.Errorf("%s: reference field %s is not a field of %s", id, r.Field, r.List)
			case len(r.With) > 0:
				// Together with other fields: the list's verify checks the reference.
			case f.RefersTo != id:
				t.Errorf("%s: %s.%s has RefersTo %q", id, r.List, r.Field, f.RefersTo)
			}
		}
		for _, f := range l.Fields {
			if f.RefersTo == "" {
				continue
			}
			target, ok := cat.Get(f.RefersTo)
			if !ok {
				t.Errorf("%s.%s: RefersTo unknown list %s", id, f.Name, f.RefersTo)
				continue
			}
			if !slices.ContainsFunc(target.References, func(r Reference) bool { return r.Collection == l.Collection && r.Field == f.Name && r.List == id }) {
				t.Errorf("%s.%s: %s has no reference {%s %s List: %s}", id, f.Name, f.RefersTo, l.Collection, f.Name, id)
			}
		}
	}
	m := cat.lists["base.devicetype"].Meta()
	if want := []Relation{{List: "base.device", Field: "deviceType", Title: "Devices"}, {List: "base.role", Field: "allowedDeviceTypes", Title: "Roles"}}; !reflect.DeepEqual(m.Related, want) {
		t.Errorf("related = %+v, want %+v", m.Related, want)
	}
}

// TestKeyFields: the fields that name a record together are fields of the
// list, the first of them its Key, and with its company unique (an index of
// the collection has exactly them, with the company if the list has one).
func TestKeyFields(t *testing.T) {
	for id, l := range testCatalog(t).lists {
		kf := l.keyFields()
		if kf[0] != l.Key {
			t.Errorf("%s: key fields %v do not start with the key %s", id, kf, l.Key)
		}
		for _, n := range kf {
			if _, ok := l.Field(n); !ok {
				t.Errorf("%s: key field %s is no field of the list", id, n)
			}
		}
		if len(l.KeyFields) == 0 {
			continue
		}
		want := append([]string{}, kf...)
		if l.CompanyField != "" {
			want = append([]string{l.CompanyField}, want...)
		}
		slices.Sort(want)
		if !slices.Contains(uniqueIndexes(t, l.Collection), strings.Join(want, ",")) {
			t.Errorf("%s: no unique index of %s on %v", id, l.Collection, want)
		}
	}
}

// uniqueIndexes are the keys of the unique indexes of coll's schema file, each sorted and joined by commas.
func uniqueIndexes(t *testing.T, coll string) []string {
	t.Helper()
	raw, err := schema.FS.ReadFile("collections/" + coll + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var def struct {
		Indexes []struct {
			Keys   map[string]any `json:"keys"`
			Unique bool           `json:"unique"`
		} `json:"indexes"`
	}
	if err := json.Unmarshal(raw, &def); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ix := range def.Indexes {
		if !ix.Unique {
			continue
		}
		var keys []string
		for k := range ix.Keys {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out = append(out, strings.Join(keys, ","))
	}
	return out
}

// TestSelectorFields: the selector fields of the lists of YaWMS are those
// that store.SelectorFields names (the upgrade of base.selector uses them).
func TestSelectorFields(t *testing.T) {
	got := map[string][]string{}
	for id, l := range systemLists {
		for _, f := range l.Fields {
			if f.RefersTo == store.CollSelector {
				got[id] = append(got[id], f.Name)
			}
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(store.SelectorFields) {
		t.Errorf("selector fields = %v, store.SelectorFields = %v", got, store.SelectorFields)
	}
}

// TestTips: every tip names a field of its list (no typo leaves a field
// without one), and every field of the system lists gets a tooltip.
func TestTips(t *testing.T) {
	c := testCatalog(t)
	for id, tips := range listTips {
		l, ok := c.lists[id]
		if !ok {
			t.Errorf("listTips: no list %s", id)
			continue
		}
		for name := range tips {
			if _, ok := l.Field(name); !ok {
				t.Errorf("listTips: %s has no field %s", id, name)
			}
		}
	}
	for name := range commonTips {
		found := false
		for _, l := range c.lists {
			if _, ok := l.Field(name); ok {
				found = true
			}
		}
		if !found {
			t.Errorf("commonTips: no list has a field %s", name)
		}
	}
	for id := range systemLists {
		for _, f := range c.lists[id].Fields {
			if f.Tip == "" && f.Description == "" {
				t.Errorf("%s.%s: no tooltip", id, f.Name)
			}
		}
	}
	if f, _ := c.lists["base.device"].Field("serialNumber"); f.Tip != listTips["base.device"]["serialNumber"] {
		t.Errorf("base.device.serialNumber: tip %q", f.Tip)
	}
	if f, _ := c.lists["base.device"].Field("deviceType"); f.Tip != "" {
		t.Errorf("base.device.deviceType: its description is the tooltip, not %q", f.Tip)
	}
	if got := schemaDescription(bson.D{{Key: "properties", Value: bson.D{{Key: "a", Value: bson.D{
		{Key: "properties", Value: bson.D{{Key: "b", Value: bson.D{{Key: "description", Value: "B"}}}}},
	}}}}}, "a.b"); got != "B" {
		t.Errorf("schemaDescription = %q", got)
	}
}
