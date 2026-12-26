package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// The plausibility rules (base.rule) created at the first start (Bootstrap)
// and, for a database from before base.rule, by its upgrade: the checks of
// YaWMS that rules can express, e.g. the gross weight of an item not below
// its net weight. A rule keeps being active or not and keeps its severity
// across -init; its conditions and message come back as seeded.
//
// The conditions are filter trees (package list, filter.go and rules.go) as
// JSON, the same a rule entered in the list has. A test in package list
// checks them against the lists.

// Severities of a rule (base.rule severity).
const (
	RuleError   = "error"
	RuleWarning = "warning"
)

// seedRule is a rule of the initial data; message is in English.
type seedRule struct {
	code, title, collection string
	when, require           any // a condition, built with the functions below; nil when: always
	message                 string
	fields                  []string
}

// Conditions of seed rules.
func ruleAnd(items ...any) any { return map[string]any{"op": "and", "items": items} }
func ruleOr(items ...any) any  { return map[string]any{"op": "or", "items": items} }
func ruleIs(field, op string, value any) any {
	return map[string]any{"field": field, "op": op, "value": value}
}
func ruleEmpty(field string) any    { return map[string]any{"field": field, "op": "empty"} }
func ruleNotEmpty(field string) any { return map[string]any{"field": field, "op": "notEmpty"} }

// ruleCompare compares field with the field other.
func ruleCompare(field, op, other string) any {
	return map[string]any{"field": field, "op": op, "valueField": other}
}

// measureNames are the names of length, width and height in mm, as in the
// collections (mas.item, mas.hut).
var measureNames = []struct{ name, title string }{{"lengthMm", "length"}, {"widthMm", "width"}, {"heightMm", "height"}}

// completeMeasures: the measures of prefix are all three or none.
func completeMeasures(code, title, prefix string) seedRule {
	var any3, all3 []any
	var fields []string
	for _, d := range measureNames {
		any3 = append(any3, ruleNotEmpty(prefix+"."+d.name))
		all3 = append(all3, ruleNotEmpty(prefix+"."+d.name))
		fields = append(fields, prefix+"."+d.name)
	}
	return seedRule{code: code, title: title, collection: CollItem,
		when: ruleOr(any3...), require: ruleAnd(all3...),
		message: "Enter length, width and height, or none of them.", fields: fields}
}

// seedRules are the rules of the initial data.
func seedRules() []seedRule {
	rules := []seedRule{
		completeMeasures("ITEM_NET_MEASURES", "Item: net measures complete", "net"),
		completeMeasures("ITEM_GROSS_MEASURES", "Item: gross measures complete", "gross"),
		completeMeasures("ITEM_INNER_MEASURES", "Item: inner measures complete", "inner"),
		{code: "ITEM_GROSS_NET", title: "Item: gross weight not below net weight", collection: CollItem,
			when:    ruleAnd(ruleNotEmpty("netWeightMg"), ruleNotEmpty("grossWeightMg")),
			require: ruleCompare("grossWeightMg", "ge", "netWeightMg"),
			message: "Must not be less than the net weight.", fields: []string{"grossWeightMg"}},
	}
	// The inner measures of a container within its own: the net ones, else
	// the gross ones (by its net length).
	for _, d := range measureNames {
		inner, net, gross := "inner."+d.name, "net."+d.name, "gross."+d.name
		rules = append(rules, seedRule{code: "ITEM_INNER_" + strings.ToUpper(d.title), title: "Item: inner " + d.title + " within the outside", collection: CollItem,
			when: ruleNotEmpty(inner),
			require: ruleOr(
				ruleAnd(ruleNotEmpty("net.lengthMm"), ruleOr(ruleEmpty(net), ruleCompare(inner, "le", net))),
				ruleAnd(ruleEmpty("net.lengthMm"), ruleOr(ruleEmpty(gross), ruleCompare(inner, "le", gross))),
			),
			message: "Must not exceed the outside measure.", fields: []string{inner}})
	}
	// The load space of a handling unit type within its outside measures:
	// length and width always, the height where the goods go inside.
	for _, d := range measureNames {
		load, outside := "loadSpace."+d.name, "outside."+d.name
		when := ruleAnd(ruleNotEmpty(load), ruleNotEmpty(outside))
		if d.name == "heightMm" {
			when = ruleAnd(ruleIs("loadType", "eq", "inside"), ruleNotEmpty(load), ruleNotEmpty(outside))
		}
		rules = append(rules, seedRule{code: "HUT_LOAD_" + strings.ToUpper(d.title), title: "Handling unit type: load space " + d.title + " within the outside", collection: CollHUType,
			when: when, require: ruleCompare(load, "le", outside),
			message: "Must not exceed the outside measure.", fields: []string{load}})
	}
	rules = append(rules,
		seedRule{code: "HUSTACK_SAME_TYPE", title: "Stacking: upper type differs from the carrier", collection: CollHUStack,
			when: ruleAnd(ruleNotEmpty("upper"), ruleNotEmpty("lower")), require: ruleCompare("lower", "ne", "upper"),
			message: "Must differ from the upper type.", fields: []string{"lower"}},
		seedRule{code: "HUSTACK_SAME_LAYER", title: "Stacking: same layer without the upper type and the carrier", collection: CollHUStack,
			when:    ruleNotEmpty("sameLayer"),
			require: ruleAnd(ruleCompare("sameLayer", "ne", "upper"), ruleCompare("sameLayer", "ne", "lower")),
			message: "Must differ from the upper type and the carrier.", fields: []string{"sameLayer"}},
	)
	return rules
}

// ruleJSON returns the condition c as JSON ("" for none). Maps marshal with
// sorted keys: the same condition always gives the same text, so -init
// changes nothing that is unchanged.
func ruleJSON(c any) (string, error) {
	if c == nil {
		return "", nil
	}
	b, err := json.Marshal(c)
	return string(b), err
}

// SeedRuleConditions returns the conditions of the seed rules by code: when
// ("" for none) and require. For tests in package list.
func SeedRuleConditions() (map[string][2]string, map[string]string, error) {
	out, colls := map[string][2]string{}, map[string]string{}
	for _, r := range seedRules() {
		w, err := ruleJSON(r.when)
		if err != nil {
			return nil, nil, err
		}
		q, err := ruleJSON(r.require)
		if err != nil {
			return nil, nil, err
		}
		out[r.code], colls[r.code] = [2]string{w, q}, r.collection
	}
	return out, colls, nil
}

// SeedRuleFields returns the fields of the seed rules by code. For tests.
func SeedRuleFields() map[string][]string {
	out := map[string][]string{}
	for _, r := range seedRules() {
		out[r.code] = r.fields
	}
	return out
}

// ruleSteps are the seed steps of the rules.
func ruleSteps() []seedStep {
	var steps []seedStep
	for _, r := range seedRules() {
		st := seedStep{coll: CollRule, filter: bson.D{e("code", r.code)}, label: "base.rule " + r.code, keep: []string{"active", "severity"},
			doc: func() (bson.D, error) {
				when, err := ruleJSON(r.when)
				if err != nil {
					return nil, err
				}
				require, err := ruleJSON(r.require)
				if err != nil {
					return nil, err
				}
				fields := bson.A{}
				for _, f := range r.fields {
					fields = append(fields, f)
				}
				d := bson.D{e("code", r.code), e("title", r.title), e("collection", r.collection), e("severity", RuleError)}
				if when != "" {
					d = append(d, e("when", when))
				}
				return append(d,
					e("require", require),
					e("message", bson.A{bson.D{e("lang", "en"), e("text", r.message)}}),
					e("fields", fields),
					e("active", true),
				), nil
			}}
		if r.when == nil {
			st.unset = []string{"when"}
		}
		steps = append(steps, st)
	}
	return steps
}

// upgradeRule
//
//	v1: base.rule is new: the seed rules take over checks that were built
//	    into YaWMS, so a database from before gets them now, not only with
//	    the next -init.
func upgradeRule(ctx context.Context, s *Store, from int) error {
	if from >= 1 {
		return nil
	}
	for _, st := range ruleSteps() {
		if _, _, err := s.seed(ctx, st); err != nil {
			return fmt.Errorf("%s: %w", st.label, err)
		}
	}
	return nil
}
