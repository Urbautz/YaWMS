package list

import (
	"encoding/json"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// seedViolations evaluates the seed rules of list id on the record r (seed
// rules need no database: no references, no counts) and returns the fields
// they report, each with the code of the rule.
func seedViolations(t *testing.T, id string, r Row) map[string]string {
	t.Helper()
	cat := testCatalog(t)
	l, ok := cat.Get(id)
	if !ok {
		t.Fatalf("list %s missing", id)
	}
	conds, colls, err := store.SeedRuleConditions()
	if err != nil {
		t.Fatal(err)
	}
	fields := store.SeedRuleFields()
	ev := &evaluator{c: cat, loc: time.UTC, fetched: map[string]Row{}}
	got := map[string]string{}
	for code, c := range conds {
		if colls[code] != id {
			continue
		}
		ru, ok := cat.parseRule(ruleDoc{Code: code, Collection: id, When: c[0], Require: c[1], Fields: fields[code]})
		if !ok {
			t.Fatalf("seed rule %s does not fit %s", code, id)
		}
		applies := true
		if ru.when != nil {
			if applies, err = ev.holds(t.Context(), l, ru.when, r); err != nil {
				t.Fatalf("%s: %v", code, err)
			}
		}
		if !applies {
			continue
		}
		ok, err := ev.holds(t.Context(), l, ru.require, r)
		if err != nil {
			t.Fatalf("%s: %v", code, err)
		}
		if !ok {
			for _, f := range ru.fields {
				got[f] = code
			}
		}
	}
	return got
}

// TestSeedRules: the conditions of the seed rules fit their lists, and they
// are shown at fields of them.
func TestSeedRules(t *testing.T) {
	cat := testCatalog(t)
	conds, colls, err := store.SeedRuleConditions()
	if err != nil {
		t.Fatal(err)
	}
	fields := store.SeedRuleFields()
	for code, c := range conds {
		l, ok := cat.Get(colls[code])
		if !ok {
			t.Errorf("%s: no list %s", code, colls[code])
			continue
		}
		row := Row{"collection": colls[code], "require": c[1], "fields": fields[code]}
		if c[0] != "" {
			row["when"] = c[0]
		}
		if errs := verifyRule(cat, row); len(errs) > 0 {
			t.Errorf("%s: %v", code, errs)
		}
		if len(fields[code]) == 0 {
			t.Errorf("%s: no fields", code)
		}
		if l.ID != colls[code] {
			t.Errorf("%s: list %s", code, l.ID)
		}
	}
}

func TestSeedRulesItem(t *testing.T) {
	base := func(kv ...any) Row {
		r := Row{"company": "OWN", "sku": "A"}
		for i := 0; i < len(kv); i += 2 {
			r[kv[i].(string)] = kv[i+1]
		}
		return r
	}
	n := func(v int64) int64 { return v }
	net := []string{"net.lengthMm", "net.widthMm", "net.heightMm"}
	for _, tc := range []struct {
		name string
		row  Row
		want map[string]string
	}{
		{"nothing", base(), map[string]string{}},
		{"net incomplete", base("net.lengthMm", n(10)), map[string]string{net[0]: "ITEM_NET_MEASURES", net[1]: "ITEM_NET_MEASURES", net[2]: "ITEM_NET_MEASURES"}},
		{"net complete", base("net.lengthMm", n(10), "net.widthMm", n(10), "net.heightMm", n(10)), map[string]string{}},
		{"gross below net", base("netWeightMg", n(5), "grossWeightMg", n(4)), map[string]string{"grossWeightMg": "ITEM_GROSS_NET"}},
		{"gross equal net", base("netWeightMg", n(5), "grossWeightMg", n(5)), map[string]string{}},
		{"gross without net", base("grossWeightMg", n(4)), map[string]string{}},
		{"inner within net", base("net.lengthMm", n(10), "net.widthMm", n(10), "net.heightMm", n(10),
			"gross.lengthMm", n(5), "gross.widthMm", n(5), "gross.heightMm", n(5),
			"inner.lengthMm", n(10), "inner.widthMm", n(9), "inner.heightMm", n(8)), map[string]string{}},
		{"inner beyond net", base("net.lengthMm", n(10), "net.widthMm", n(10), "net.heightMm", n(10),
			"inner.lengthMm", n(11), "inner.widthMm", n(9), "inner.heightMm", n(8)), map[string]string{"inner.lengthMm": "ITEM_INNER_LENGTH"}},
		{"inner beyond gross without net", base("gross.lengthMm", n(10), "gross.widthMm", n(10), "gross.heightMm", n(10),
			"inner.lengthMm", n(9), "inner.widthMm", n(9), "inner.heightMm", n(11)), map[string]string{"inner.heightMm": "ITEM_INNER_HEIGHT"}},
		{"inner without outside", base("inner.lengthMm", n(9), "inner.widthMm", n(9), "inner.heightMm", n(11)), map[string]string{}},
	} {
		if got := seedViolations(t, store.CollItem, tc.row); !maps.Equal(got, tc.want) {
			t.Errorf("%s: %v; want %v", tc.name, got, tc.want)
		}
	}
}

func TestSeedRulesHUType(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  Row
		want map[string]string
	}{
		{"inside, within", huType(loadInside), map[string]string{}},
		{"inside, equal", huType(loadInside, 600, 400, 300), map[string]string{}},
		{"inside, too high", huType(loadInside, 580, 380, 301), map[string]string{"loadSpace.heightMm": "HUT_LOAD_HEIGHT"}},
		{"on top, load height above the unit", huType(loadOnTop, 600, 400, 1800), map[string]string{}},
		{"on top, overhang", huType(loadOnTop, 601, 401, 1800),
			map[string]string{"loadSpace.lengthMm": "HUT_LOAD_LENGTH", "loadSpace.widthMm": "HUT_LOAD_WIDTH"}},
	} {
		if got := seedViolations(t, store.CollHUType, tc.row); !maps.Equal(got, tc.want) {
			t.Errorf("%s: %v; want %v", tc.name, got, tc.want)
		}
	}
}

func TestSeedRulesHUStack(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  Row
		want map[string]string
	}{
		{"fine", Row{"upper": "BOX", "lower": "EUR1", "sameLayer": []any{"BOX2"}}, map[string]string{}},
		{"same type", Row{"upper": "BOX", "lower": "BOX", "sameLayer": []any{}}, map[string]string{"lower": "HUSTACK_SAME_TYPE"}},
		{"layer has the upper type", Row{"upper": "BOX", "lower": "EUR1", "sameLayer": []any{"BOX2", "BOX"}}, map[string]string{"sameLayer": "HUSTACK_SAME_LAYER"}},
		{"layer has the carrier", Row{"upper": "BOX", "lower": "EUR1", "sameLayer": []any{"EUR1"}}, map[string]string{"sameLayer": "HUSTACK_SAME_LAYER"}},
	} {
		if got := seedViolations(t, store.CollHUStack, tc.row); !maps.Equal(got, tc.want) {
			t.Errorf("%s: %v; want %v", tc.name, got, tc.want)
		}
	}
}

func TestResolvePath(t *testing.T) {
	cat := testCatalog(t)
	item, _ := cat.Get(store.CollItem)
	for _, tc := range []struct {
		path  string
		hops  int
		field string
		ok    bool
	}{
		{"sku", 0, "sku", true},
		{"net.lengthMm", 0, "net.lengthMm", true},
		{"itemType.assignable", 1, "assignable", true},
		{"itemType.parent.assignable", 2, "assignable", true},
		{"customs.originCountry.customsUnion", 1, "customsUnion", true},
		{"company.currency", 1, "currency", true},
		{"itemType.parent.parent.parent.assignable", 0, "", false}, // four steps
		{"sku.x", 0, "", false},                                    // not a reference
		{"itemType.nothing", 0, "", false},
		{"nothing", 0, "", false},
	} {
		p, ok := cat.resolvePath(item, tc.path)
		if ok != tc.ok || ok && (len(p.hops) != tc.hops || p.field.Name != tc.field || len(p.lists) != tc.hops+1) {
			t.Errorf("%s: %+v, %v", tc.path, p, ok)
		}
	}
}

func TestCheckCondition(t *testing.T) {
	cat := testCatalog(t)
	item, _ := cat.Get(store.CollItem)
	company, _ := cat.Get(store.CollCompany)
	for _, tc := range []struct {
		list   *List
		cond   string
		reason string
	}{
		{item, `{"field":"itemType.assignable","op":"eq","value":true}`, ""},
		{item, `{"field":"grossWeightMg","op":"ge","valueField":"netWeightMg"}`, ""},
		{item, `{"op":"and","items":[{"field":"sku","op":"like","value":"A*"},{"field":"customs.originCountry","op":"notEmpty"}]}`, ""},
		{item, `{"field":"nothing","op":"eq","value":1}`, ReasonUnknownField},
		{item, `{"field":"thisSideUp","op":"gt","value":true}`, ReasonOpNotAllowed},
		{item, `{"field":"grossWeightMg","op":"eq","value":"heavy"}`, ReasonValue},
		{item, `{"field":"grossWeightMg","op":"like","valueField":"netWeightMg"}`, ReasonOpNotAllowed},
		{item, `{"field":"grossWeightMg","op":"ge","valueField":"sku"}`, ReasonValue},
		{item, `{"field":"grossWeightMg","op":"ge","valueField":"nothing"}`, ReasonUnknownField},
		{item, `{"field":"grossWeightMg","op":"ge","value":1,"valueField":"netWeightMg"}`, ReasonValueCount},
		{item, `{"op":"xor","items":[]}`, ReasonUnknownOp},
		{company, `{"op":"count","ref":"mas.item:company","cmp":"eq","value":0}`, ""},
		{company, `{"op":"count","ref":"mas.item:company","where":{"field":"active","op":"eq","value":true},"cmp":"gt","value":0}`, ReasonUnknownField},
		{company, `{"op":"count","ref":"mas.item:company","where":{"field":"abcClass","op":"eq","value":"A"},"cmp":"gt","value":0}`, ""},
		{company, `{"op":"count","ref":"mas.item:nothing","cmp":"eq","value":0}`, ReasonUnknownField},
		{company, `{"op":"count","ref":"mas.item:company","cmp":"like","value":0}`, ReasonUnknownOp},
		{company, `{"op":"count","ref":"mas.item:company","cmp":"eq","value":-1}`, ReasonValue},
		{item, `not json`, ReasonValue},
	} {
		err := cat.CheckCondition(tc.list, tc.cond)
		var fe *FilterError
		switch {
		case tc.reason == "" && err != nil:
			t.Errorf("%s: %v", tc.cond, err)
		case tc.reason != "" && (!errors.As(err, &fe) || fe.Reason != tc.reason):
			t.Errorf("%s: %v, want %s", tc.cond, err, tc.reason)
		}
	}
}

// TestListFilterRefusesRuleParts: a list filter has no comparisons with
// fields and no counts.
func TestListFilterRefusesRuleParts(t *testing.T) {
	item := items(t)
	for _, js := range []string{
		`{"field":"grossWeightMg","op":"ge","valueField":"netWeightMg"}`,
		`{"op":"count","ref":"mas.item:company","cmp":"eq","value":0}`,
		`{"field":"itemType.assignable","op":"eq","value":true}`,
	} {
		var n Node
		if err := json.Unmarshal([]byte(js), &n); err != nil {
			t.Fatal(err)
		}
		if _, err := (&compiler{l: item, loc: time.UTC}).compileFilter(&n); err == nil {
			t.Errorf("%s: compiled", js)
		}
	}
}

func TestEvaluateCondition(t *testing.T) {
	cat := testCatalog(t)
	item := items(t)
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	ev := &evaluator{c: cat, loc: berlin, fetched: map[string]Row{}}
	row := Row{
		"sku": "Abc-1", "gtin": "", "netWeightMg": int64(1500), "customs.supplementaryFactor": "2.50",
		"thisSideUp": true, "abcClass": "B",
		"otherIds":  []any{map[string]any{"type": "MPN", "value": "X-100"}},
		"createdAt": "2026-03-01T23:30:00.000Z", // 2 March, 00:30 in Berlin
	}
	for _, tc := range []struct {
		cond string
		want bool
	}{
		{`{"field":"sku","op":"eq","value":"Abc-1"}`, true},
		{`{"field":"sku","op":"eq","value":"abc-1"}`, false},
		{`{"field":"sku","op":"like","value":"abc"}`, true},
		{`{"field":"sku","op":"like","value":"A?c-*"}`, true},
		{`{"field":"sku","op":"notLike","value":"x*"}`, true},
		{`{"field":"gtin","op":"empty"}`, true},
		{`{"field":"description","op":"empty"}`, true},
		{`{"field":"description","op":"ne","value":"x"}`, false}, // mltext: no ne
		{`{"field":"netWeightMg","op":"gt","value":"1499"}`, true},
		{`{"field":"netWeightMg","op":"between","values":[1500,1600]}`, true},
		{`{"field":"netWeightMg","op":"in","values":[1,1500]}`, true},
		{`{"field":"grossWeightMg","op":"notIn","values":[1,1500]}`, true}, // missing
		{`{"field":"grossWeightMg","op":"gt","value":0}`, false},           // missing
		{`{"field":"grossWeightMg","op":"ne","value":5}`, true},            // missing
		{`{"field":"customs.supplementaryFactor","op":"eq","value":2.5}`, true},
		{`{"field":"thisSideUp","op":"eq","value":true}`, true},
		{`{"field":"abcClass","op":"in","values":["A","B"]}`, true},
		{`{"field":"otherIds","op":"like","value":"x-1"}`, true},
		{`{"field":"otherIds","op":"notEmpty"}`, true},
		{`{"field":"createdAt","op":"eq","value":"2026-03-02"}`, true},
		{`{"field":"createdAt","op":"lt","value":"2026-03-02"}`, false},
		{`{"field":"createdAt","op":"le","value":"2026-03-02"}`, true},
		{`{"field":"createdAt","op":"gt","value":"2026-03-01"}`, true},
		{`{"op":"or","not":true,"items":[{"field":"sku","op":"empty"},{"field":"gtin","op":"notEmpty"}]}`, true},
		{`{"op":"and","items":[]}`, true},
		{`{"field":"netWeightMg","op":"ge","valueField":"grossWeightMg"}`, false}, // an empty side
		{`{"field":"netWeightMg","op":"ne","valueField":"grossWeightMg"}`, true},
		{`{"field":"grossWeightMg","op":"eq","valueField":"customs.netMassKg"}`, false}, // unknown field: refused by the check
	} {
		if err := cat.CheckCondition(item, tc.cond); err != nil {
			if tc.want {
				t.Errorf("%s: %v", tc.cond, err)
			}
			continue
		}
		var n Node
		if err := json.Unmarshal([]byte(tc.cond), &n); err != nil {
			t.Fatal(err)
		}
		got, err := ev.holds(t.Context(), item, &n, row)
		if err != nil || got != tc.want {
			t.Errorf("%s = %v, %v; want %v", tc.cond, got, err, tc.want)
		}
	}
}

func TestCompareFields(t *testing.T) {
	num := &Field{Type: TypeInt}
	dec := &Field{Type: TypeNumber}
	codes := &Field{Type: TypeCodes}
	code := &Field{Type: TypeCode}
	for _, tc := range []struct {
		a    *Field
		v    any
		b    *Field
		w    any
		op   string
		want bool
	}{
		{num, int64(5), dec, "5.0", OpEq, true},
		{num, int64(5), dec, "4.99", OpGt, true},
		{num, nil, dec, nil, OpEq, true},
		{num, nil, dec, "1", OpEq, false},
		{num, nil, dec, "1", OpNe, true},
		{num, nil, dec, "1", OpLt, false},
		{codes, []any{"A", "B"}, code, "B", OpEq, true},
		{codes, []any{"A", "B"}, code, "C", OpNe, true},
		{codes, []any{}, code, "C", OpNe, true},
		{code, "A", code, "B", OpLt, true},
	} {
		if got := compareFields(tc.a, tc.v, tc.b, tc.w, tc.op); got != tc.want {
			t.Errorf("%v %s %v = %v", tc.v, tc.op, tc.w, got)
		}
	}
}

// TestRuleMessage: the message in the language asked for, else English,
// else the first.
func TestRuleMessage(t *testing.T) {
	r := rule{title: "T", message: []mlText{{"de", "Zu schwer"}, {"en", "Too heavy"}}}
	if r.messageIn("de") != "Zu schwer" || r.messageIn("fr") != "Too heavy" || r.messageIn("") != "Too heavy" {
		t.Error(r.messageIn("de"), r.messageIn("fr"))
	}
	if r := (rule{title: "T", message: []mlText{{"de", "Zu schwer"}}}); r.messageIn("fr") != "Zu schwer" {
		t.Error(r.messageIn("fr"))
	}
}

// TestVerifyRule: a rule fits its list.
func TestVerifyRule(t *testing.T) {
	cat := testCatalog(t)
	ok := Row{"collection": store.CollItem, "require": `{"field":"sku","op":"notEmpty"}`, "fields": []any{"sku"}}
	if errs := verifyRule(cat, ok); len(errs) > 0 {
		t.Errorf("fine rule: %v", errs)
	}
	bad := Row{"collection": store.CollItem, "when": `{"field":"x","op":"empty"}`, "require": `{"op":"nand"}`, "fields": []any{"nothing"}}
	errs := verifyRule(cat, bad)
	if errs["when"] != ReasonUnknownField || errs["require"] != ReasonUnknownOp || errs["fields"] != ReasonInvalid {
		t.Errorf("bad rule: %v", errs)
	}
	if errs := verifyRule(cat, Row{"collection": "mas.nothing", "require": "{}"}); errs["collection"] != ReasonInvalid {
		t.Errorf("unknown list: %v", errs)
	}
}
