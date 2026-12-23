package store

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestDeviceTransitions checks every pair of system values of base.device
// status against the rules the store enforces.
func TestDeviceTransitions(t *testing.T) {
	defs := loadDefs(t)
	d := defs[slices.IndexFunc(defs, func(c Collection) bool { return c.Name == CollDevice })]
	all := []string{DeviceParked, DeviceInUse, DeviceDefective, DeviceMaintenance}
	allowed := map[string]bool{
		" parked":               true, // new devices
		"parked in_use":         true,
		"parked defective":      true,
		"parked maintenance":    true,
		"in_use parked":         true,
		"in_use defective":      true,
		"in_use maintenance":    true,
		"defective maintenance": true,
		"maintenance defective": true,
		"maintenance parked":    true,
	}
	for _, from := range append([]string{""}, all...) {
		for _, to := range all {
			var before bson.D
			if from != "" {
				before = bson.D{e("status", from)}
			}
			err := d.checkStatus(before, bson.D{e("name", "x"), e("status", to)}, nil, "user:anna")
			if want := from == to || allowed[from+" "+to]; (err == nil) != want {
				t.Errorf("%q to %q: %v, want allowed %v", from, to, err, want)
			}
			var se *StatusError
			if err != nil && (!errors.As(err, &se) || se.From != from || se.To != to || se.Field != "status") {
				t.Errorf("%q to %q: error %#v", from, to, err)
			}
			if err := d.checkStatus(before, bson.D{e("status", to)}, nil, ActorDad); err != nil {
				t.Errorf("Dad may set anything: %v", err)
			}
		}
	}
	for _, bad := range []any{"scrapped", "", nil, 1} {
		if d.checkStatus(nil, bson.D{e("status", bad)}, nil, "user:anna") == nil {
			t.Errorf("status %v accepted", bad)
		}
	}
	if d.checkStatus(bson.D{e("status", "parked")}, nil, []string{"status"}, "user:anna") == nil {
		t.Error("the status can be cleared")
	}
	if err := d.checkStatus(bson.D{e("status", "defective")}, bson.D{e("name", "x")}, []string{"description"}, "user:anna"); err != nil {
		t.Errorf("a change of other fields: %v", err)
	}
}

func TestStatusRulesValidate(t *testing.T) {
	v := func(names ...string) []StatusValue {
		var out []StatusValue
		for _, n := range names {
			out = append(out, StatusValue{Value: n, Title: n})
		}
		return out
	}
	for i, r := range []StatusRules{
		{},
		{Values: v("a")},
		{Values: v("a", "a"), Initial: []string{"a"}},
		{Values: v("a"), Initial: []string{"b"}},
		{Values: v("a"), Initial: []string{"a"}, Transitions: map[string][]string{"a": {"a"}}},
		{Values: v("a"), Initial: []string{"a"}, Transitions: map[string][]string{"a": {"b"}}},
		{Values: v("a"), Initial: []string{"a"}, Transitions: map[string][]string{"b": {"a"}}},
		{Values: v("a", "b"), Initial: []string{"a"}, Transitions: map[string][]string{"a": {"b", "b"}}},
	} {
		if r.validate() == nil {
			t.Errorf("rules %d accepted: %s", i, fmt.Sprint(r))
		}
	}
	// An inactive value stays, but cannot be reached.
	r := StatusRules{Values: v("a", "b"), Initial: []string{"a"}, Transitions: map[string][]string{"a": {"b"}, "b": {"a"}}}
	r.Values[1].Inactive = true
	if r.validate() != nil || r.Allows("a", "b") || !r.Allows("b", "b") || !r.Allows("b", "a") {
		t.Error("inactive value")
	}
}
