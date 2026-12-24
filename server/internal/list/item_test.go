package list

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

func items(t *testing.T) *List {
	t.Helper()
	l, ok := testCatalog(t).Get(store.CollItem)
	if !ok {
		t.Fatal("list mas.item missing")
	}
	return l
}

func values(t *testing.T, js string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(js), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestGTIN: one text of up to 20 characters, without a check of its digits.
func TestGTIN(t *testing.T) {
	l := items(t)
	ch, err := l.Validate(values(t, `{"company":"OWN","sku":"A-1","gtin":" 4006381333932 "}`), true)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(ch.Set, func(e bson.E) bool { return e.Key == "gtin" }); i < 0 || ch.Set[i].Value != "4006381333932" {
		t.Errorf("set = %v", ch.Set)
	}
	var ve *ValidationError
	for js, want := range map[string]string{
		`{"company":"OWN","sku":"A-1","gtin":"123456789012345678901"}`: ReasonTooLongText,
		`{"company":"OWN","sku":"A-1","gtin":["4006381333931"]}`:       ReasonInvalid,
	} {
		if _, err := l.Validate(values(t, js), true); !errors.As(err, &ve) || ve.Fields["gtin"] != want {
			t.Errorf("%s: %v, want %s", js, err, want)
		}
	}
}

// TestItemValidate: defaults of a new item, tables and Multi Language Texts
// with their errors per row and sub-field.
func TestItemValidate(t *testing.T) {
	l := items(t)
	ch, err := l.Validate(values(t, `{"company":"OWN","sku":"abc 1",
		"description":[{"lang":"DE","text":"Kiste"},{"lang":"en","text":" Box "},{"lang":"","text":""}],
		"otherIds":[{"type":"MPN","value":"A-100"},{}],
		"folded":[{"lengthMm":600,"widthMm":400,"heightMm":20}]}`), true)
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]string{}
	for _, e := range ch.Set {
		set[e.Key] = ext(t, bson.D{{Key: "v", Value: e.Value}})
	}
	for k, want := range map[string]string{
		"sku":          `{"v":"abc 1"}`,
		"description":  `{"v":[{"lang":"de","text":"Kiste"},{"lang":"en","text":"Box"}]}`,
		"otherIds":     `{"v":[{"type":"MPN","value":"A-100"}]}`,
		"folded":       `{"v":[{"lengthMm":600,"widthMm":400,"heightMm":20}]}`,
		"dataStatus":   `{"v":"new"}`,
		"itemType":     `{"v":"UNKNOWN"}`,
		"foldable":     `{"v":false}`,
		"customs.cbam": `{"v":false}`,
	} {
		if set[k] != want {
			t.Errorf("%s = %s, want %s", k, set[k], want)
		}
	}

	_, err = l.Validate(values(t, `{"company":"OWN","sku":"B",
		"description":[{"lang":"de","text":"a"},{"lang":"de","text":"b"},{"text":"c"}],
		"otherIds":[{"type":"MPN"},{"type":"EAN","value":"1","x":1}],
		"folded":[{"lengthMm":0,"widthMm":1.5,"heightMm":1}]}`), true)
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v", err)
	}
	want := map[string]string{
		"description.1.lang": ReasonDuplicate,
		"description.2.lang": ReasonRequired,
		"otherIds.0.value":   ReasonRequired,
		"otherIds.1.x":       ReasonUnknown,
		"folded.0.lengthMm":  ReasonNotPositive,
		"folded.0.widthMm":   ReasonInvalid,
	}
	if !maps.Equal(ve.Fields, want) {
		t.Errorf("errors = %v, want %v", ve.Fields, want)
	}

	// Too many rows.
	var rows []string
	for range 11 {
		rows = append(rows, `{"lengthMm":1,"widthMm":1,"heightMm":1}`)
	}
	if _, err := l.Validate(values(t, `{"folded":[`+strings.Join(rows, ",")+`]}`), false); !errors.As(err, &ve) || ve.Fields["folded"] != ReasonTooLongText {
		t.Errorf("11 folded measures: %v", err)
	}
	// No rows left: removed from an existing item.
	ch, err = l.Validate(values(t, `{"otherIds":[{"type":" ","value":""}]}`), false)
	if err != nil || !slices.Equal(ch.Unset, []string{"otherIds"}) {
		t.Errorf("empty rows: %+v, %v", ch, err)
	}
}

func TestVerifyItem(t *testing.T) {
	base := func(kv ...any) Row {
		r := Row{"company": "OWN", "sku": "A"}
		for i := 0; i < len(kv); i += 2 {
			r[kv[i].(string)] = kv[i+1]
		}
		return r
	}
	n := func(v int64) int64 { return v }
	for _, tc := range []struct {
		name string
		row  Row
		want map[string]string
	}{
		{"nothing", base(), map[string]string{}},
		{"net incomplete", base("net.lengthMm", n(10)), map[string]string{"net.widthMm": ReasonIncomplete, "net.heightMm": ReasonIncomplete}},
		{"gross below net", base("netWeightMg", n(5), "grossWeightMg", n(4)), map[string]string{"grossWeightMg": ReasonBelowNet}},
		{"gross equal net", base("netWeightMg", n(5), "grossWeightMg", n(5)), map[string]string{}},
		{"inner within net", base("net.lengthMm", n(10), "net.widthMm", n(10), "net.heightMm", n(10),
			"gross.lengthMm", n(5), "gross.widthMm", n(5), "gross.heightMm", n(5),
			"inner.lengthMm", n(10), "inner.widthMm", n(9), "inner.heightMm", n(8)), map[string]string{}},
		{"inner beyond net", base("net.lengthMm", n(10), "net.widthMm", n(10), "net.heightMm", n(10),
			"inner.lengthMm", n(11), "inner.widthMm", n(9), "inner.heightMm", n(8)), map[string]string{"inner.lengthMm": ReasonExceedsOutside}},
		{"inner beyond gross without net", base("gross.lengthMm", n(10), "gross.widthMm", n(10), "gross.heightMm", n(10),
			"inner.lengthMm", n(9), "inner.widthMm", n(9), "inner.heightMm", n(11)), map[string]string{"inner.heightMm": ReasonExceedsOutside}},
	} {
		got, err := verifyItem(t.Context(), nil, bson.ObjectID{}, tc.row)
		if err != nil || !maps.Equal(got, tc.want) {
			t.Errorf("%s: %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
}

// TestShownIf: the fields used only while a bool is true are not set while
// it is false, and removed from a record that has them; a measure group
// without values left is removed as a whole.
func TestShownIf(t *testing.T) {
	l := items(t)
	ch, err := l.Validate(values(t, `{"company":"OWN","sku":"A","nestOverheadMm":5,"inner.lengthMm":1,"folded":[{"lengthMm":1,"widthMm":1,"heightMm":1}],"foldable":true}`), true)
	if err != nil {
		t.Fatal(err)
	}
	l.applyShownIf(Row{}, &ch, true)
	keys := func(d bson.D) []string {
		var out []string
		for _, e := range d {
			out = append(out, e.Key)
		}
		return out
	}
	if k := keys(ch.Set); slices.Contains(k, "nestOverheadMm") || slices.Contains(k, "inner.lengthMm") || !slices.Contains(k, "folded") {
		t.Errorf("create: set %v", k)
	}

	row := Row{"company": "OWN", "sku": "A", "container": true, "inner.lengthMm": int64(1), "inner.widthMm": int64(2), "inner.heightMm": int64(3),
		"net.lengthMm": int64(5), "net.widthMm": int64(5), "net.heightMm": int64(5)}
	ch, err = l.Validate(values(t, `{"container":false}`), false)
	if err != nil {
		t.Fatal(err)
	}
	l.applyShownIf(row, &ch, false)
	l.dropEmptyGroups(row, &ch)
	if !slices.Equal(ch.Unset, []string{"inner"}) {
		t.Errorf("container off: unset %v", ch.Unset)
	}

	ch, err = l.Validate(values(t, `{"net.lengthMm":null,"net.widthMm":null,"net.heightMm":null}`), false)
	if err != nil {
		t.Fatal(err)
	}
	l.dropEmptyGroups(row, &ch)
	if !slices.Equal(ch.Unset, []string{"net"}) {
		t.Errorf("net cleared: unset %v", ch.Unset)
	}
	ch, err = l.Validate(values(t, `{"net.lengthMm":null}`), false)
	if err != nil {
		t.Fatal(err)
	}
	l.dropEmptyGroups(row, &ch)
	if !slices.Equal(ch.Unset, []string{"net.lengthMm"}) {
		t.Errorf("net partly cleared: unset %v", ch.Unset)
	}
}

// TestTableFilter: like looks in the text sub-fields of the rows, also in
// every language of a Multi Language Text; a table of measures has only
// empty and not empty. A Multi Language Text sorts by its text in the
// request's language.
func TestTableFilter(t *testing.T) {
	l := items(t)
	c := &compiler{l: l}
	for _, tc := range []struct{ filter, want string }{
		{`{"field":"otherIds","op":"like","value":"a-1"}`,
			`{"$or":[{"otherIds.type":{"$regularExpression":{"pattern":"a-1","options":"i"}}},{"otherIds.value":{"$regularExpression":{"pattern":"a-1","options":"i"}}}]}`},
		{`{"field":"description","op":"notLike","value":"box"}`,
			`{"$nor":[{"description.text":{"$regularExpression":{"pattern":"box","options":"i"}}}]}`},
		{`{"field":"description","op":"empty"}`, `{"description":{"$in":[null,[]]}}`},
	} {
		got, err := c.compileFilter(node(t, tc.filter))
		if err != nil || ext(t, got) != tc.want {
			t.Errorf("%s: %s, %v\nwant %s", tc.filter, ext(t, got), err, tc.want)
		}
	}
	if _, err := c.compileFilter(node(t, `{"field":"folded","op":"like","value":"1"}`)); !isReason(err, ReasonOpNotAllowed) {
		t.Errorf("like on measures: %v", err)
	}
	f, _ := l.Field("description")
	if f.Groupable() || f.allowsAgg(AggDistinct) {
		t.Error("a Multi Language Text is not groupable and has no aggregates")
	}
	if v, _ := l.Field("values.sales"); v.allowsAgg(AggSum) || !v.allowsAgg(AggMax) {
		t.Error("amounts in the companies' currencies have no sum, but a maximum")
	}

	q, err := l.Compile(Query{Sort: []Sort{{Field: "description", Desc: true}}, Lang: "de"})
	if err != nil {
		t.Fatal(err)
	}
	js := ext(t, bson.D{{Key: "p", Value: q.Pipeline}})
	for _, want := range []string{`{"$addFields":{"_sort_description":`, `"$eq":["$$this.lang","de"]`, `{"$sort":{"_sort_description":-1,"_id":1}}`} {
		if !strings.Contains(js, want) {
			t.Errorf("pipeline has no %s: %s", want, js)
		}
	}
	m := l.Meta()
	i := slices.IndexFunc(m.Fields, func(f MetaField) bool { return f.Name == "description" })
	if i < 0 || len(m.Fields[i].Fields) != 2 || m.Fields[i].Fields[0].RefersTo != store.CollLanguage {
		t.Errorf("meta of description: %+v", m.Fields[i])
	}
	if sf, ok := l.fieldOrSub("description.lang"); !ok || sf.RefersTo != store.CollLanguage {
		t.Error("description.lang is the reference of the languages")
	}
}

// TestExcludes: foldable excludes nestable and container; a save that makes
// two of them true is refused at the field it sets. Every Excludes names
// bool fields of its list.
func TestExcludes(t *testing.T) {
	for id, l := range testCatalog(t).lists {
		for _, f := range l.Fields {
			for _, x := range f.Excludes {
				if g, ok := l.Field(x); f.Type != TypeBool || !ok || g.Type != TypeBool || x == f.Name {
					t.Errorf("%s: %s excludes %s", id, f.Name, x)
				}
			}
		}
	}
	l := items(t)
	set := func(kv ...any) Changes {
		var ch Changes
		for i := 0; i < len(kv); i += 2 {
			ch.Set = append(ch.Set, bson.E{Key: kv[i].(string), Value: kv[i+1]})
		}
		return ch
	}
	for name, tt := range map[string]struct {
		row  Row
		ch   Changes
		want map[string]string
	}{
		"fold a nestable": {Row{"nestable": true}, set("foldable", true), map[string]string{"foldable": ReasonExcludes}},
		"nest a foldable": {Row{"foldable": true}, set("container", true), map[string]string{"container": ReasonExcludes}},
		"both at once":    {Row{}, set("foldable", true, "nestable", true), map[string]string{"foldable": ReasonExcludes, "nestable": ReasonExcludes}},
		"from before":     {Row{"foldable": true, "nestable": true}, set("sku", "B"), map[string]string{"foldable": ReasonExcludes, "nestable": ReasonExcludes}},
		"one off":         {Row{"foldable": true, "nestable": true}, set("nestable", false), map[string]string{}},
		"nest and hold":   {Row{"nestable": true}, set("container", true), map[string]string{}},
	} {
		if got := l.checkExcludes(tt.row.with(tt.ch), tt.ch); !maps.Equal(got, tt.want) {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
	if f, _ := l.Field("foldable"); !slices.Equal(f.Excludes, []string{"nestable", "container"}) {
		t.Errorf("foldable excludes %v", f.Excludes)
	}
}
