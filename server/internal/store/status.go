package store

import (
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Status fields (docs/DATA_MODEL.md, "Status fields"): a text field with a
// fixed set of values, where a value may only change to certain others. The
// rules of system fields are in the schema files (key "statuses"); admins
// add values and fields of their own (custom.go). The store checks the rules
// with every insert and update, so nothing that writes can get around them.

// StatusValue is one value of a status field.
type StatusValue struct {
	Value string `bson:"value" json:"value"`
	Title string `bson:"title" json:"title"`
	// System values come with YaWMS; admins cannot change them.
	System bool `bson:"-" json:"system,omitempty"`
	// Inactive values stay valid on documents that have them, but no
	// document can get them any more.
	Inactive bool `bson:"inactive,omitempty" json:"inactive,omitempty"`
	// BehavesLike is, for a value an admin added to a system field, the
	// system value the code treats it as.
	BehavesLike string `bson:"behavesLike,omitempty" json:"behavesLike,omitempty"`
}

// StatusRules are the values of a status field and how they may change.
type StatusRules struct {
	Values []StatusValue `bson:"values"`
	// Initial are the values a new document may start with; the first one is
	// the default.
	Initial []string `bson:"initial"`
	// Transitions are the values each value may change to.
	Transitions map[string][]string `bson:"transitions"`
}

// Value returns the value named v.
func (r StatusRules) Value(v string) (StatusValue, bool) {
	i := slices.IndexFunc(r.Values, func(x StatusValue) bool { return x.Value == v })
	if i < 0 {
		return StatusValue{}, false
	}
	return r.Values[i], true
}

// Keys returns all values, in order.
func (r StatusRules) Keys() []string {
	out := make([]string, len(r.Values))
	for i, v := range r.Values {
		out[i] = v.Value
	}
	return out
}

// Behaves returns the system value that v counts as: itself, or for an
// admin's value on a system field the one it behaves like.
func (r StatusRules) Behaves(v string) string {
	if x, ok := r.Value(v); ok && x.BehavesLike != "" {
		return x.BehavesLike
	}
	return v
}

// Allows reports whether a document may change from from to to. from ""
// stands for a document without a value: a new one, or one from before the
// field existed.
func (r StatusRules) Allows(from, to string) bool {
	if from == to {
		return true
	}
	if v, ok := r.Value(to); !ok || v.Inactive {
		return false
	}
	if from == "" {
		return slices.Contains(r.Initial, to)
	}
	return slices.Contains(r.Transitions[from], to)
}

// clone returns a copy that shares nothing with r.
func (r StatusRules) clone() StatusRules {
	out := StatusRules{Values: slices.Clone(r.Values), Initial: slices.Clone(r.Initial), Transitions: make(map[string][]string, len(r.Transitions))}
	for from, to := range r.Transitions {
		out.Transitions[from] = slices.Clone(to)
	}
	return out
}

// validate checks that the rules are complete and name only known values.
func (r StatusRules) validate() error {
	if len(r.Values) == 0 {
		return fmt.Errorf("no values")
	}
	seen := map[string]bool{}
	for _, v := range r.Values {
		switch {
		case v.Value == "" || v.Title == "":
			return fmt.Errorf("a value needs a value and a title")
		case seen[v.Value]:
			return fmt.Errorf("duplicate value %q", v.Value)
		}
		seen[v.Value] = true
	}
	if len(r.Initial) == 0 {
		return fmt.Errorf("no initial value")
	}
	for _, v := range r.Initial {
		if !seen[v] {
			return fmt.Errorf("unknown initial value %q", v)
		}
	}
	for from, tos := range r.Transitions {
		if !seen[from] {
			return fmt.Errorf("transition from unknown value %q", from)
		}
		for i, to := range tos {
			if !seen[to] || to == from || slices.Contains(tos[:i], to) {
				return fmt.Errorf("invalid transition %q to %q", from, to)
			}
		}
	}
	return nil
}

// StatusError means that a status field may not get the value To: From is
// the value the document has ("": none, e.g. a new document), To "" an
// attempt to clear the field.
type StatusError struct {
	Collection, Field string
	From, To          string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s: %s may not change from %q to %q", e.Collection, e.Field, e.From, e.To)
}

// checkStatus checks the status fields in set and unset against the state
// before the change (nil: a new document). Dad is exempt: its schema
// upgrades and initial data set what they need.
func (d Collection) checkStatus(before, set bson.D, unset []string, actor string) error {
	if actor == ActorDad {
		return nil
	}
	for _, f := range set {
		rules, ok := d.Statuses[f.Key]
		if !ok {
			continue
		}
		from, _ := lookup(before, f.Key).(string)
		to, _ := f.Value.(string)
		if to == "" || !rules.Allows(from, to) {
			return &StatusError{Collection: d.Name, Field: f.Key, From: from, To: to}
		}
	}
	for _, k := range unset {
		if _, ok := d.Statuses[k]; ok {
			from, _ := lookup(before, k).(string)
			return &StatusError{Collection: d.Name, Field: k, From: from}
		}
	}
	return nil
}

// touchesStatus reports whether a change concerns a status field.
func (d Collection) touchesStatus(set bson.D, unset []string) bool {
	if len(d.Statuses) == 0 {
		return false
	}
	for _, f := range set {
		if _, ok := d.Statuses[f.Key]; ok {
			return true
		}
	}
	return slices.ContainsFunc(unset, func(k string) bool { _, ok := d.Statuses[k]; return ok })
}
