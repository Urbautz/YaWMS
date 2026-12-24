package list

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// TestItemTypes (MongoDB): the seeded tree, the parent (an item type, never
// the type itself or one below it), the selectors, and deleting a parent.
func TestItemTypes(t *testing.T) {
	ctx, en, s := testEngine(t)
	cat := testCatalog(t)
	types, _ := cat.Get(store.CollItemType)
	selectors, _ := cat.Get(store.CollSelector)
	vals := func(js string) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	var ve *ValidationError
	refused := func(err error, field, reason string) bool { return errors.As(err, &ve) && ve.Fields[field] == reason }
	save := func(req SaveRequest) (Row, error) { return saveRow(ctx, en, types, req, "user:test") }

	// The seeded tree: groups are not assignable, the types at the end are.
	if r := findRow(t, en, types, "GOODS"); r["parent"] != nil || r["assignable"] != false {
		t.Errorf("GOODS = %v", r)
	}
	if r := findRow(t, en, types, "BEVERAGES"); r["parent"] != "FOOD" || r["assignable"] != false {
		t.Errorf("BEVERAGES = %v", r)
	}
	if r := findRow(t, en, types, "BEV_ALCOHOLIC"); r["parent"] != "BEVERAGES" || r["assignable"] != true || r["description"] != "Alcoholic beverages" {
		t.Errorf("BEV_ALCOHOLIC = %v", r)
	}
	if r := findRow(t, en, types, "PALLET"); r["parent"] != "HU_TYPES" || r["assignable"] != true {
		t.Errorf("PALLET = %v", r)
	}

	// A deleted seeded type comes back with the next bootstrap (yawms dad -init).
	glass := findRow(t, en, types, "GLASSWARE")
	if err := en.Delete(ctx, types, DeleteRequest{ID: glass["id"].(string), Version: glass["version"].(int64)}, "user:test"); err != nil {
		t.Fatalf("delete GLASSWARE: %v", err)
	}
	if res, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"}); err != nil ||
		!slices.Equal(res.Created, []string{"mas.itemtype GLASSWARE"}) || len(res.Updated) != 0 {
		t.Errorf("second bootstrap: %+v, %v", res, err)
	}

	// A new type under a seeded one; assignable unless said otherwise.
	sub, err := save(SaveRequest{Values: vals(`{"code":"WINE","description":"Wine","parent":"BEV_ALCOHOLIC","skuRules":"vintage, alcohol by volume"}`)})
	if err != nil || sub["assignable"] != true || sub["skuRules"] != "vintage, alcohol by volume" {
		t.Fatalf("WINE: %v %v", sub, err)
	}
	if _, err := save(SaveRequest{Values: vals(`{"code":"CIDER","description":"Cider","parent":"NOPE"}`)}); !refused(err, "parent", ReasonNoReference) {
		t.Errorf("unknown parent: %v", err)
	}
	if _, err := save(SaveRequest{Values: vals(`{"code":"NODESC"}`)}); !refused(err, "description", ReasonRequired) {
		t.Errorf("without description: %v", err)
	}

	// Never the type itself or one below it.
	food := findRow(t, en, types, "FOOD")
	change := func(r Row, js string) (Row, error) {
		return save(SaveRequest{ID: r["id"].(string), Version: r["version"].(int64), Values: vals(js)})
	}
	if _, err := change(food, `{"parent":"FOOD"}`); !refused(err, "parent", ReasonCycle) {
		t.Errorf("parent itself: %v", err)
	}
	if _, err := change(food, `{"parent":"WINE"}`); !refused(err, "parent", ReasonCycle) {
		t.Errorf("parent below: %v", err)
	}
	// Moved elsewhere, and back to the top.
	if r, err := change(sub, `{"parent":"BEVERAGES"}`); err != nil || r["parent"] != "BEVERAGES" {
		t.Errorf("move WINE: %v %v", r, err)
	} else if r, err = change(r, `{"parent":null}`); err != nil || r["parent"] != nil {
		t.Errorf("WINE to the top: %v %v", r, err)
	}

	// The seeded Store-In selectors on the seeded types.
	for code, sel := range map[string]string{"DAIRY": store.CooledSelector, "FROZEN_FOOD": store.FrozenSelector, "MOBILE_DEVICES": store.HighValueSelector, "PHARMA": store.HighValueSelector} {
		if got := rowCodes(findRow(t, en, types, code)["storeInSelector"]); !slices.Equal(got, []string{sel}) {
			t.Errorf("%s: Store-In selectors %v, want %s", code, got, sel)
		}
	}
	if r := findRow(t, en, selectors, store.FrozenSelector); r["type"] != "storeIn" || !slices.Equal(rowCodes(r["usableOn"]), []string{"mas.itemtype.storeInSelector"}) {
		t.Errorf("%s = %v", store.FrozenSelector, r)
	}
	if got := rowCodes(findRow(t, en, types, "BAKERY")["storeInSelector"]); len(got) != 0 {
		t.Errorf("BAKERY: Store-In selectors %v", got)
	}

	// The selectors: only those that can be used on the field.
	for _, js := range []string{
		`{"code":"COOL","name":"Cool zone","type":"storeIn","usableOn":["mas.itemtype.storeInSelector"]}`,
		`{"code":"KANBAN","name":"Kanban","type":"replenishment","usableOn":["mas.itemtype.replenishmentSelector"]}`,
		`{"code":"FEFO","name":"First expired, first out","type":"supply","usableOn":["mas.itemtype.outboundSelector"]}`,
	} {
		if _, err := saveRow(ctx, en, selectors, SaveRequest{Values: vals(js)}, "user:test"); err != nil {
			t.Fatalf("selector %s: %v", js, err)
		}
	}
	dairy := findRow(t, en, types, "DAIRY")
	if _, err := change(dairy, `{"storeInSelector":["`+store.PalletRackSelector+`"]}`); !refused(err, "storeInSelector", ReasonFiltered) {
		t.Errorf("selector of mas.hut: %v", err)
	}
	if _, err := change(dairy, `{"storeInSelector":["FEFO"]}`); !refused(err, "storeInSelector", ReasonFiltered) {
		t.Errorf("selector of another field of mas.itemtype: %v", err)
	}
	if ts, err := en.Targets(ctx, types, "storeInSelector", ""); err != nil || len(ts) != 4 {
		t.Errorf("Store-In selectors offered: %v %v", ts, err)
	}
	dairy, err = change(dairy, `{"storeInSelector":["COOL"],"replenishmentSelector":["KANBAN"],"outboundSelector":["FEFO"]}`)
	if err != nil || !slices.Equal(rowCodes(dairy["storeInSelector"]), []string{"COOL"}) ||
		!slices.Equal(rowCodes(dairy["replenishmentSelector"]), []string{"KANBAN"}) || !slices.Equal(rowCodes(dairy["outboundSelector"]), []string{"FEFO"}) {
		t.Errorf("selectors of DAIRY: %v %v", dairy, err)
	}
	for code, title := range map[string]string{"COOL": "Item types (Store-In)", "KANBAN": "Item types (Replenishment)", "FEFO": "Item types (Outbound)"} {
		r := findRow(t, en, selectors, code)
		if err := en.Delete(ctx, selectors, DeleteRequest{ID: r["id"].(string), Version: r["version"].(int64)}, "user:test"); !isInUse(err, title) {
			t.Errorf("delete selector %s: %v", code, err)
		}
	}

	// A parent cannot be deleted while types are below it.
	food = findRow(t, en, types, "FOOD")
	if err := en.Delete(ctx, types, DeleteRequest{ID: food["id"].(string), Version: food["version"].(int64)}, "user:test"); !isInUse(err, "Subtypes") {
		t.Errorf("delete FOOD: %v", err)
	}
}
