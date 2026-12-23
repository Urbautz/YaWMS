package list

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

func list(t *testing.T, id string) *List {
	t.Helper()
	l, ok := testCatalog(t).Get(id)
	if !ok {
		t.Fatalf("list %s missing", id)
	}
	return l
}

func TestCodesFilter(t *testing.T) {
	l := list(t, "base.user")
	tests := []struct{ filter, want string }{
		{`{"field":"roles","op":"eq","value":"ADMIN"}`, `{"roles":"ADMIN"}`},
		{`{"field":"roles","op":"ne","value":"ADMIN"}`, `{"roles":{"$ne":"ADMIN"}}`},
		{`{"field":"roles","op":"in","values":["A","B"]}`, `{"roles":{"$in":["A","B"]}}`},
		{`{"field":"roles","op":"empty"}`, `{"roles":{"$in":[null,[]]}}`},
		{`{"field":"warehouses","op":"notEmpty"}`, `{"warehouses":{"$nin":[null,[]]}}`},
		{`{"field":"roles","op":"like","value":"ADM*"}`, `{"roles":{"$regularExpression":{"pattern":"^ADM.*$","options":"i"}}}`},
	}
	for _, tt := range tests {
		c := &compiler{l: l, loc: time.UTC}
		got, err := c.compileFilter(node(t, tt.filter))
		if err != nil {
			t.Errorf("%s: %v", tt.filter, err)
			continue
		}
		if s := ext(t, got); s != tt.want {
			t.Errorf("%s\n got %s\nwant %s", tt.filter, s, tt.want)
		}
	}
	c := &compiler{l: l, loc: time.UTC}
	if _, err := c.compileFilter(node(t, `{"field":"roles","op":"gt","value":"A"}`)); !isReason(err, ReasonOpNotAllowed) {
		t.Errorf("gt on codes: %v", err)
	}
	if _, err := l.Compile(Query{Group: []string{"roles"}}); !isReason(err, ReasonGroup) {
		t.Errorf("group by codes: %v", err)
	}
	if _, err := l.Compile(Query{Aggregate: []string{"roles:distinct"}}); !isReason(err, ReasonAggregate) {
		t.Errorf("aggregate of codes: %v", err)
	}
	// Values of codes: one per code.
	p, _, err := l.CompileValues(ValuesQuery{Field: "roles", Prefix: "AD"})
	if err != nil {
		t.Fatal(err)
	}
	if s := ext(t, p); !strings.Contains(s, `{"$unwind":"$roles"},{"$match":{"roles":{"$regularExpression":{"pattern":"AD"`) {
		t.Errorf("values pipeline %s", s)
	}
}

func TestCodesValidate(t *testing.T) {
	l := list(t, "base.user")
	tests := []struct {
		values string
		want   string // ext JSON of the set, or the reason of the field
		field  string
	}{
		{`{"username":" Anna.B ","roles":[" PICKER ","PICKER",""],"warehouses":["*"]}`,
			`{"username":"anna.b","roles":["PICKER"],"warehouses":["*"],"companies":[],"active":true}`, ""},
		{`{"username":"anna","roles":null}`, `{"username":"anna","roles":[],"warehouses":[],"companies":[],"active":true}`, ""},
		{`{"username":"anna","roles":["*"]}`, ReasonPattern, "roles"},
		{`{"username":"anna","warehouses":["*","WH1"]}`, ReasonInvalid, "warehouses"},
		{`{"username":"anna","roles":["lower"]}`, ReasonPattern, "roles"},
		{`{"username":"anna","roles":"ADMIN"}`, ReasonInvalid, "roles"},
		{`{"username":"anna","passwordHash":"x"}`, ReasonUnknown, "passwordHash"},
		{`{"username":"anna","mustChangePassword":false}`, ReasonReadOnly, "mustChangePassword"},
		{`{"username":"Anna Maria"}`, ReasonPattern, "username"},
	}
	for _, tt := range tests {
		var values map[string]json.RawMessage
		if err := json.Unmarshal([]byte(tt.values), &values); err != nil {
			t.Fatal(err)
		}
		ch, err := l.Validate(values, true)
		if tt.field != "" {
			var ve *ValidationError
			if !errors.As(err, &ve) || ve.Fields[tt.field] != tt.want {
				t.Errorf("%s: err = %v, want %s: %s", tt.values, err, tt.field, tt.want)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tt.values, err)
			continue
		}
		if s := ext(t, ch.Set); s != tt.want {
			t.Errorf("%s\n got %s\nwant %s", tt.values, s, tt.want)
		}
	}

	// Permissions: their own format.
	roles := list(t, "base.role")
	for perm, ok := range map[string]bool{"base.user:write.password": true, "*": true, "base.*:read": true, "BASE.user:read": false, "base.user": false} {
		_, err := roles.Validate(map[string]json.RawMessage{"permissions": json.RawMessage(`["` + perm + `"]`)}, false)
		if (err == nil) != ok {
			t.Errorf("permission %q: err = %v", perm, err)
		}
	}
	// Time zones exist.
	warehouses := list(t, "base.warehouse")
	for tz, ok := range map[string]bool{"Europe/Berlin": true, "UTC": true, "Europe/Nowhere": false, "Local": false} {
		_, err := warehouses.Validate(map[string]json.RawMessage{"timeZone": json.RawMessage(`"` + tz + `"`)}, false)
		if (err == nil) != ok {
			t.Errorf("time zone %q: err = %v", tz, err)
		}
	}
}

func TestEmbeddedFields(t *testing.T) {
	l := list(t, "base.warehouse")
	d := bson.D{
		{Key: "_id", Value: bson.NewObjectID()}, {Key: "code", Value: "WH1"},
		{Key: "address", Value: bson.D{{Key: "countryCode", Value: "DE"}, {Key: "locality", Value: "Köln"}, {Key: "addressLines", Value: bson.A{"c/o"}}}},
	}
	r := l.encode(d)
	if r["address.countryCode"] != "DE" || r["address.locality"] != "Köln" || r["address"] != nil || r["address.street"] != nil {
		t.Errorf("encode = %v", r)
	}
	nested := nest(bson.D{{Key: "code", Value: "A"}, {Key: "address.street", Value: "Main"}, {Key: "name", Value: "N"}, {Key: "address.locality", Value: "X"}})
	if s := ext(t, nested); s != `{"code":"A","address":{"street":"Main","locality":"X"},"name":"N"}` {
		t.Errorf("nest = %s", s)
	}
	// Aggregates of embedded fields have keys without dots.
	c, err := l.Compile(Query{Group: []string{"address.countryCode"}, Aggregate: []string{"address.locality"}})
	if err != nil {
		t.Fatal(err)
	}
	if s := ext(t, c.Pipeline); !strings.Contains(s, `"d_address~locality":{"$addToSet":"$address.locality"}`) || !strings.Contains(s, `"_id":"$address.countryCode"`) {
		t.Errorf("pipeline %s", s)
	}
	// A new warehouse needs an address.
	_, err = l.Validate(map[string]json.RawMessage{"code": json.RawMessage(`"WH2"`), "name": json.RawMessage(`"Two"`)}, true)
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Fields["address.street"] != ReasonRequired || ve.Fields["address.countryCode"] != ReasonRequired || ve.Fields["address.locality"] != ReasonRequired {
		t.Errorf("without address: %v", err)
	}
}

func TestPermissionOptions(t *testing.T) {
	f, _ := list(t, "base.role").Field("permissions")
	values := map[string]string{}
	for _, o := range f.Options {
		if !auth.ValidPermission(o.Value) {
			t.Errorf("option %q is no valid permission", o.Value)
		}
		if values[o.Value] != "" {
			t.Errorf("option %q twice", o.Value)
		}
		values[o.Value] = o.Title
	}
	for _, want := range []string{"*", "*:read", "base.*:history", "base.user:write.password", "base.role:write.permissions", "base.device:comment"} {
		if values[want] == "" {
			t.Errorf("option %q missing", want)
		}
	}
	if slices.ContainsFunc(f.Options, func(o store.StatusValue) bool { return strings.HasPrefix(o.Value, "topology.") }) {
		t.Error("options for an area without menu points")
	}
}
