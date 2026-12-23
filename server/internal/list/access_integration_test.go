package list

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/password"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// TestAccessLists: users, roles, companies and warehouses on MongoDB:
// embedded addresses, lists of codes, temporary passwords and locks.
func TestAccessLists(t *testing.T) {
	ctx, en, s := testEngine(t)
	cat := en.cat
	get := func(id string) *List {
		l, ok := cat.Get(id)
		if !ok {
			t.Fatalf("list %s missing", id)
		}
		return l
	}
	vals := func(js string) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	users, roles, warehouses, companies := get("base.user"), get("base.role"), get("base.warehouse"), get("base.company")
	reason := func(err error, field string) string {
		var ve *ValidationError
		if !errors.As(err, &ve) {
			return "no validation error: " + errString(err)
		}
		return ve.Fields[field]
	}

	// A warehouse with its address: nested on insert, flat in the row.
	wh, err := saveRow(ctx, en, warehouses, SaveRequest{Values: vals(`{"code":"WH2","name":"Two","timeZone":"Europe/Berlin",
		"address.street":"Hafenstraße","address.houseNumber":"6A","address.postalCode":"50667","address.locality":"Köln","address.countryCode":"DE"}`)}, "user:test")
	if err != nil {
		t.Fatal(err)
	}
	if wh["address.locality"] != "Köln" || wh["address.houseNumber"] != "6A" || wh["address"] != nil {
		t.Errorf("warehouse row = %v", wh)
	}
	var raw bson.D
	if err := s.DB().Collection(store.CollWarehouse).FindOne(ctx, bson.D{{Key: "code", Value: "WH2"}}).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	if addr, _ := lookup(raw, "address").(bson.D); lookup(addr, "street") != "Hafenstraße" || lookup(addr, "countryCode") != "DE" {
		t.Errorf("stored address = %v", lookup(raw, "address"))
	}
	// A change of one part keeps the others; a part can be cleared.
	wh, err = saveRow(ctx, en, warehouses, SaveRequest{ID: wh["id"].(string), Version: 1, Values: vals(`{"address.locality":"Bonn","address.houseNumber":null}`)}, "user:test")
	if err != nil || wh["address.locality"] != "Bonn" || wh["address.street"] != "Hafenstraße" || wh["address.houseNumber"] != nil {
		t.Errorf("changed warehouse = %v, %v", wh, err)
	}
	if res, err := en.Query(ctx, warehouses, Query{Filter: node(t, `{"field":"address.countryCode","op":"eq","value":"DE"}`), Search: "bonn"}); err != nil || res.Total != 1 {
		t.Errorf("filter by country and search the city: %+v, %v", res, err)
	}
	if res, err := en.Query(ctx, warehouses, Query{Group: []string{"address.countryCode"}, Aggregate: []string{"address.locality"}}); err != nil || len(res.Groups) != 2 {
		t.Errorf("groups by country: %+v, %v", res, err)
	}
	if h, err := en.History(ctx, warehouses, wh["id"].(string)); err != nil || h.Entries[0].Row["address.locality"] != "Bonn" || h.Entries[1].Row["address.locality"] != "Köln" {
		t.Errorf("history = %+v, %v", h, err)
	}

	// A user: the codes must exist; "*" for all; a temporary password.
	_, err = saveRow(ctx, en, users, SaveRequest{Values: vals(`{"username":"anna","roles":["ADMIN","NOPE"]}`)}, "user:test")
	if r := reason(err, "roles"); r != ReasonNoReference {
		t.Errorf("unknown role: %s", r)
	}
	row, secret, err := en.Save(ctx, users, SaveRequest{Values: vals(`{"username":"Anna","displayName":"Anna","roles":["ADMIN"],"warehouses":["WH1","WH2"],"companies":["*"]}`)}, "user:test")
	if err != nil {
		t.Fatal(err)
	}
	if row["username"] != "anna" || row["mustChangePassword"] != true || row["passwordHash"] != nil || len(secret) != 6 {
		t.Errorf("new user = %v, secret %q", row, secret)
	}
	login, err := store.FindLoginUser(ctx, s.DB(), "anna")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := password.Verify(secret, login.PasswordHash); !ok || err != nil {
		t.Errorf("the secret is not the password: %v, %v", ok, err)
	}
	// Set password: a new one, the old one no longer works, nothing of it in the history.
	id := row["id"].(string)
	if _, _, err := en.Action(ctx, users, "setPassword", ActionRequest{ID: id, Version: 9}, "user:test"); !errors.Is(err, store.ErrVersionConflict) {
		t.Errorf("set password with an old version: %v", err)
	}
	row, again, err := en.Action(ctx, users, "setPassword", ActionRequest{ID: id, Version: 1}, "user:test")
	if err != nil || row["version"] != int64(2) || len(again) != 6 {
		t.Fatalf("set password: %v, %q, %v", row, again, err)
	}
	login, _ = store.FindLoginUser(ctx, s.DB(), "anna")
	if ok, _ := password.Verify(again, login.PasswordHash); !ok || !login.MustChangePassword {
		t.Error("the new password does not work")
	}
	if ok, _ := password.Verify(secret, login.PasswordHash); ok && again != secret {
		t.Error("the old password still works")
	}
	h, err := en.History(ctx, users, id)
	if err != nil || !slices.Equal(h.Entries[0].Redacted, []string{"passwordHash"}) || h.Entries[0].Row["passwordHash"] != nil {
		t.Errorf("history = %+v, %v", h, err)
	}
	if _, _, err := en.Action(ctx, users, "nope", ActionRequest{ID: id, Version: 2}, "user:test"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown action: %v", err)
	}

	// The users of a role, warehouse or company: as with single references.
	if res, err := en.Query(ctx, users, Query{Filter: node(t, `{"field":"warehouses","op":"eq","value":"WH2"}`)}); err != nil || res.Total != 1 {
		t.Errorf("users of WH2: %+v, %v", res, err)
	}
	if err := en.Delete(ctx, warehouses, DeleteRequest{ID: wh["id"].(string), Version: 2}, "user:test"); !isInUse(err, "Users") {
		t.Errorf("delete a warehouse of a user: %v", err)
	}
	if vs, err := en.Values(ctx, users, ValuesQuery{Field: "warehouses"}); err != nil || len(vs) != 3 { // *, WH1, WH2 (admin has *)
		t.Errorf("values of warehouses: %+v, %v", vs, err)
	}

	// Locks: ADMIN is not changed; the own company and admin are not deleted.
	admin := findRow(t, en, roles, "ADMIN")
	if _, err := saveRow(ctx, en, roles, SaveRequest{ID: admin["id"].(string), Version: admin["version"].(int64), Values: vals(`{"name":"Boss"}`)}, "user:test"); !errors.Is(err, ErrLocked) {
		t.Errorf("change ADMIN: %v", err)
	}
	if err := en.Delete(ctx, roles, DeleteRequest{ID: admin["id"].(string), Version: admin["version"].(int64)}, "user:test"); !errors.Is(err, ErrLocked) {
		t.Errorf("delete ADMIN: %v", err)
	}
	own := findRow(t, en, companies, "OWN")
	if own, err = saveRow(ctx, en, companies, SaveRequest{ID: own["id"].(string), Version: own["version"].(int64), Values: vals(`{"name":"Us"}`)}, "user:test"); err != nil {
		t.Errorf("rename the own company: %v", err)
	} else if err := en.Delete(ctx, companies, DeleteRequest{ID: own["id"].(string), Version: own["version"].(int64)}, "user:test"); !errors.Is(err, ErrLocked) {
		t.Errorf("delete the own company: %v", err)
	}
	adminUser := findRow(t, en, users, "admin")
	if err := en.Delete(ctx, users, DeleteRequest{ID: adminUser["id"].(string), Version: adminUser["version"].(int64)}, "user:test"); !errors.Is(err, ErrLocked) {
		t.Errorf("delete admin: %v", err)
	}
	// Another role can be changed, also its permissions.
	picker, err := saveRow(ctx, en, roles, SaveRequest{Values: vals(`{"code":"PICKER","name":"Picker","permissions":["base.device:read","*:history"],"allowedDeviceTypes":["FORKLIFT"]}`)}, "user:test")
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := picker["permissions"].([]any); len(p) != 2 {
		t.Errorf("picker = %v", picker)
	}
	if err := en.Delete(ctx, roles, DeleteRequest{ID: picker["id"].(string), Version: 1}, "user:test"); err != nil {
		t.Errorf("delete PICKER: %v", err)
	}
	// A device type that a role may operate is in use.
	forklift := findRow(t, en, get("base.devicetype"), "WEB")
	if err := en.Delete(ctx, get("base.devicetype"), DeleteRequest{ID: forklift["id"].(string), Version: forklift["version"].(int64)}, "user:test"); !isInUse(err, "Roles") {
		t.Errorf("delete WEB, which ADMIN operates: %v", err)
	}
}

func errString(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

func isInUse(err error, title string) bool {
	var ue *InUseError
	return errors.As(err, &ue) && slices.ContainsFunc(ue.Uses, func(u Use) bool { return u.Title == title })
}

// findRow returns the row of l whose key is key.
func findRow(t *testing.T, en *Engine, l *List, key string) Row {
	t.Helper()
	res, err := en.Query(t.Context(), l, Query{Filter: node(t, `{"field":"`+l.Key+`","op":"eq","value":"`+key+`"}`)})
	if err != nil || len(res.Rows) != 1 {
		t.Fatalf("%s %s: %+v, %v", l.ID, key, res, err)
	}
	return res.Rows[0]
}
