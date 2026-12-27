package yawmstest

import (
	"errors"
	"slices"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func init() {
	register("list.rules", tbAction(listRules))
	register("list.ruleParity", tbAction(listRuleParity))
}

// Moved from internal/list/rules_integration_test.go.

// TestRules (MongoDB): plausibility rules that admins enter, checked on the
// save of the records of their list: through a reference, with counts of
// the records that refer to one, as warnings, and not when inactive or
// broken. The seed rules (store.seedRules) are in place from the bootstrap.
func listRules(t *TB) {
	ctx, en, s := testEngine(t)
	cat := catalogOf(en)
	rules, _ := cat.Get(store.CollRule)
	items, _ := cat.Get(store.CollItem)
	companies, _ := cat.Get(store.CollCompany)
	var ve *list.ValidationError
	var we *list.WarningError
	save := func(l *list.List, req list.SaveRequest) (list.Row, error) {
		return saveRow(ctx, en, l, req, "user:test")
	}
	change := func(l *list.List, r list.Row, js string, more ...func(*list.SaveRequest)) (list.Row, error) {
		req := list.SaveRequest{ID: r["id"].(string), Version: r["version"].(int64), Values: values(t, js)}
		for _, m := range more {
			m(&req)
		}
		return save(l, req)
	}
	ruleOf := func(err error, code string) *list.RuleViolation {
		var rs []list.RuleViolation
		switch {
		case errors.As(err, &ve):
			rs = ve.Rules
		case errors.As(err, &we):
			rs = we.Rules
		}
		for i := range rs {
			if rs[i].Code == code {
				return &rs[i]
			}
		}
		return nil
	}

	// A seed rule: the gross weight not below the net weight.
	if n, err := s.DB().Collection(store.CollRule).CountDocuments(ctx, bson.D{}); err != nil || n < 10 {
		t.Fatalf("seed rules: %d, %v", n, err)
	}
	_, err := save(items, list.SaveRequest{Values: values(t, `{"company":"OWN","sku":"R-1","netWeightMg":5,"grossWeightMg":4}`)})
	if v := ruleOf(err, "ITEM_GROSS_NET"); v == nil || ve.Fields["grossWeightMg"] != list.ReasonRule || v.Message != "Must not be less than the net weight." {
		t.Errorf("gross below net: %v", err)
	}

	// A rule through a reference: items from the EU need a commodity code.
	// Its message in the request's language.
	eu, err := save(rules, list.SaveRequest{Values: values(t, `{"code":"EU_COMMODITY","title":"EU items have a commodity code","collection":"mas.item",
		"when":"{\"field\":\"customs.originCountry.customsUnion\",\"op\":\"eq\",\"value\":\"EU\"}",
		"require":"{\"field\":\"customs.commodityCode\",\"op\":\"notEmpty\"}",
		"message":[{"lang":"en","text":"Items from the EU need a commodity code."},{"lang":"de","text":"Artikel aus der EU brauchen eine Warennummer."}],
		"fields":["customs.commodityCode"]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if eu["severity"] != store.RuleError || eu["active"] != true {
		t.Errorf("new rule = %v", eu)
	}
	_, err = save(items, list.SaveRequest{Lang: "de", Values: values(t, `{"company":"OWN","sku":"R-2","customs.originCountry":"DE"}`)})
	if v := ruleOf(err, "EU_COMMODITY"); v == nil || ve.Fields["customs.commodityCode"] != list.ReasonRule || v.Message != "Artikel aus der EU brauchen eine Warennummer." ||
		!slices.Equal(v.Fields, []string{"customs.commodityCode"}) {
		t.Errorf("EU without commodity code: %v", err)
	}
	us, err := save(items, list.SaveRequest{Values: values(t, `{"company":"OWN","sku":"R-2","customs.originCountry":"US"}`)})
	if err != nil {
		t.Fatalf("US: %v", err)
	}
	if _, err := change(items, us, `{"customs.originCountry":"FR","customs.commodityCode":"84713000"}`); err != nil {
		t.Errorf("EU with commodity code: %v", err)
	}

	// A rule that counts: a company with A items stays active. As a
	// warning, the save goes through once confirmed.
	_, err = save(rules, list.SaveRequest{Values: values(t, `{"code":"A_ITEMS_ACTIVE","title":"Companies with A items stay active","collection":"base.company",
		"severity":"warning",
		"require":"{\"op\":\"or\",\"items\":[{\"field\":\"active\",\"op\":\"eq\",\"value\":true},{\"op\":\"count\",\"ref\":\"mas.item:company\",\"where\":{\"field\":\"abcClass\",\"op\":\"eq\",\"value\":\"A\"},\"cmp\":\"eq\",\"value\":0}]}",
		"message":[{"lang":"en","text":"The company has A items."}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	acme, err := save(companies, list.SaveRequest{Values: values(t, `{"code":"ACME","name":"Acme","address.street":"Main St","address.locality":"Town","address.countryCode":"US","currency":"USD"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := save(items, list.SaveRequest{Values: values(t, `{"company":"ACME","sku":"A-1","abcClass":"B"}`)}); err != nil {
		t.Fatal(err)
	}
	if acme, err = change(companies, acme, `{"active":false}`); err != nil {
		t.Fatalf("no A items: %v", err)
	}
	if acme, err = change(companies, acme, `{"active":true}`); err != nil {
		t.Fatal(err)
	}
	if _, err := save(items, list.SaveRequest{Values: values(t, `{"company":"ACME","sku":"A-2","abcClass":"A"}`)}); err != nil {
		t.Fatal(err)
	}
	_, err = change(companies, acme, `{"active":false}`)
	if v := ruleOf(err, "A_ITEMS_ACTIVE"); !errors.As(err, &we) || v == nil || v.Severity != store.RuleWarning || v.Message != "The company has A items." {
		t.Fatalf("A items, not confirmed: %v", err)
	}
	if acme, err = change(companies, acme, `{"active":false}`, func(r *list.SaveRequest) { r.Confirmed = []string{"A_ITEMS_ACTIVE"} }); err != nil || acme["active"] != false {
		t.Errorf("A items, confirmed: %v %v", acme, err)
	}

	// An inactive rule is not checked.
	if eu, err = change(rules, eu, `{"active":false}`); err != nil {
		t.Fatal(err)
	}
	if _, err := save(items, list.SaveRequest{Values: values(t, `{"company":"OWN","sku":"R-3","customs.originCountry":"DE"}`)}); err != nil {
		t.Errorf("inactive rule: %v", err)
	}

	// The list refuses a rule that does not fit; one that no longer fits
	// (changed past the list) is left out.
	if _, err := save(rules, list.SaveRequest{Values: values(t, `{"code":"BAD","title":"Bad","collection":"mas.item",
		"require":"{\"field\":\"nothing\",\"op\":\"empty\"}","message":[{"lang":"en","text":"?"}],"fields":["nothing"]}`)}); !errors.As(err, &ve) ||
		ve.Fields["require"] != list.ReasonUnknownField || ve.Fields["fields"] != list.ReasonInvalid {
		t.Errorf("rule that does not fit: %v", err)
	}
	if _, err := s.InsertVersioned(ctx, store.CollRule, bson.D{{Key: "code", Value: "BROKEN"}, {Key: "title", Value: "Broken"},
		{Key: "collection", Value: store.CollItem}, {Key: "severity", Value: store.RuleError},
		{Key: "require", Value: `{"field":"nothing","op":"notEmpty"}`},
		{Key: "message", Value: bson.A{bson.D{{Key: "lang", Value: "en"}, {Key: "text", Value: "?"}}}},
		{Key: "fields", Value: bson.A{}}, {Key: "active", Value: true}}, "user:test"); err != nil {
		t.Fatal(err)
	}
	if _, err := save(items, list.SaveRequest{Values: values(t, `{"company":"OWN","sku":"R-4"}`)}); err != nil {
		t.Errorf("broken rule: %v", err)
	}
}

// TestRuleParity (MongoDB): a condition without the parts only rules have
// holds in memory for exactly the records the list filter finds.
func listRuleParity(t *TB) {
	ctx, en, _ := testEngine(t)
	items, _ := catalogOf(en).Get(store.CollItem)
	for _, js := range []string{
		`{"company":"OWN","sku":"P-1","gtin":"400","netWeightMg":1500,"customs.supplementaryFactor":"2.5","abcClass":"A","otherIds":[{"type":"MPN","value":"X-1"}]}`,
		`{"company":"OWN","sku":"p-2","netWeightMg":10,"thisSideUp":true,"customs.originCountry":"DE","description":[{"lang":"en","text":"Small box"}]}`,
		`{"company":"OWN","sku":"P-3","gtin":"","abcClass":"obsolete","customs.supplementaryFactor":"10"}`,
	} {
		if _, err := saveRow(ctx, en, items, list.SaveRequest{Values: values(t, js)}, "user:test"); err != nil {
			t.Fatal(err)
		}
	}
	all, err := en.Query(ctx, items, list.Query{})
	if err != nil {
		t.Fatal(err)
	}
	for _, js := range []string{
		`{"field":"sku","op":"like","value":"p"}`,
		`{"field":"sku","op":"like","value":"P-?"}`,
		`{"field":"sku","op":"notLike","value":"p-2"}`,
		`{"field":"sku","op":"gt","value":"P-1"}`,
		`{"field":"gtin","op":"empty"}`,
		`{"field":"gtin","op":"ne","value":"400"}`,
		`{"field":"netWeightMg","op":"ge","value":1000}`,
		`{"field":"netWeightMg","op":"notIn","values":[10]}`,
		`{"field":"netWeightMg","op":"between","values":[5,1500]}`,
		`{"field":"customs.supplementaryFactor","op":"lt","value":"3"}`,
		`{"field":"customs.supplementaryFactor","op":"eq","value":10}`,
		`{"field":"abcClass","op":"in","values":["A","obsolete"]}`,
		`{"field":"abcClass","op":"ne","value":"A"}`,
		`{"field":"thisSideUp","op":"eq","value":false}`,
		`{"field":"otherIds","op":"like","value":"x-"}`,
		`{"field":"otherIds","op":"empty"}`,
		`{"field":"description","op":"like","value":"BOX"}`,
		`{"field":"description","op":"notLike","value":"box"}`,
		`{"field":"customs.originCountry","op":"notEmpty"}`,
		`{"field":"createdAt","op":"ge","value":"2000-01-01"}`,
		`{"op":"or","not":true,"items":[{"field":"abcClass","op":"eq","value":"A"},{"field":"thisSideUp","op":"eq","value":true}]}`,
	} {
		n := node(t, js)
		res, err := en.Query(ctx, items, list.Query{Filter: n})
		if err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		var want, got []string
		for _, r := range res.Rows {
			want = append(want, r["sku"].(string))
		}
		for _, r := range all.Rows {
			ok, err := en.Holds(ctx, items, n, r)
			if err != nil {
				t.Fatalf("%s: %v", js, err)
			}
			if ok {
				got = append(got, r["sku"].(string))
			}
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: in memory %v, filter %v", js, got, want)
		}
	}
}
