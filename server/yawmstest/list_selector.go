package yawmstest

import (
	"encoding/json"
	"errors"
	"log/slog"
	"slices"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

func init() {
	register("list.strategiesAndSelectors", tbAction(listStrategiesAndSelectors))
}

// Moved from internal/list/selector_integration_test.go.

// TestStrategiesAndSelectors (MongoDB): strategies with a condition, and
// selector fields that name only selectors that can be used on their
// collection: storeInSelector of mas.hut and an own property of the type
// selector.
func listStrategiesAndSelectors(t *TB) {
	ctx, _, s := testEngine(t)
	live := store.NewLive(s.DB(), loadFiles(t))
	var ve *list.ValidationError
	refused := func(err error, field, reason string) bool { return errors.As(err, &ve) && ve.Fields[field] == reason }

	// A device has an own selector property.
	check := func(d store.Definitions) []store.Issue {
		return list.NewCatalog(d.All, d.Custom).Check(store.CollDevice)
	}
	if _, err := live.SaveCustom(ctx, store.CustomCollection{Collection: store.CollDevice, Active: true, History: true, Properties: []store.Property{
		{Name: "chargeSelector", Title: "Charge selector", Type: store.PropSelector, Active: true},
	}}, check, "user:admin", "test", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	d, err := live.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cat := list.NewCatalog(d.All, d.Custom)
	en := newEngine(d.Store, cat)
	get := func(id string) *list.List {
		l, ok := cat.Get(id)
		if !ok {
			t.Fatalf("no list %s", id)
		}
		return l
	}
	strategies, selectors, huts, devices := get(store.CollStrategy), get(store.CollSelector), get(store.CollHUType), get(store.CollDevice)
	vals := func(js string) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	save := func(l *list.List, req list.SaveRequest) (list.Row, error) {
		return saveRow(ctx, en, l, req, "user:test")
	}

	// Strategies.
	if r, err := save(strategies, list.SaveRequest{Values: vals(`{"code":"FIFO","name":"First in, first out","type":"storeIn","condition":"oldest first\nthen nearest"}`)}); err != nil ||
		r["condition"] != "oldest first\nthen nearest" {
		t.Fatalf("strategy: %v %v", r, err)
	}
	if _, err := save(strategies, list.SaveRequest{Values: vals(`{"code":"X","name":"X","type":"picking"}`)}); !refused(err, "type", list.ReasonInvalid) {
		t.Errorf("unknown type: %v", err)
	}

	// Selectors: offered are the selector fields of the lists, those of YaWMS and the own ones.
	f, _ := selectors.Field("usableOn")
	offered := func(value, title string) bool {
		return slices.ContainsFunc(f.Options, func(o store.StatusValue) bool { return o.Value == value && o.Title == title })
	}
	if !offered("mas.hut.storeInSelector", "Handling unit types › Store-In selector") ||
		!offered("mas.itemtype.outboundSelector", "Item types › Outbound selector") ||
		!offered("base.device.ind_chargeSelector", "Devices › Charge selector") ||
		!offered("base.locationdefinition.storeInSelector", "Location definitions › Store-In selection") || len(f.Options) != 6 {
		t.Errorf("selector fields offered: %v", f.Options)
	}
	if _, err := save(selectors, list.SaveRequest{Values: vals(`{"code":"HU","name":"HU","type":"huType","usableOn":["mas.hut.storeInSelector","base.device.ind_chargeSelector"]}`)}); err != nil {
		t.Fatal(err)
	}
	if r, err := save(selectors, list.SaveRequest{Values: vals(`{"code":"DEV","name":"Devices only","type":"supply","usableOn":["base.device.ind_chargeSelector"]}`)}); err != nil ||
		len(rowCodes(r["usableOn"])) != 1 {
		t.Fatalf("selector: %v %v", r, err)
	}
	if r, err := save(selectors, list.SaveRequest{Values: vals(`{"code":"NONE","name":"Nowhere","type":"report"}`)}); err != nil || r["usableOn"] == nil {
		t.Fatalf("selector usable nowhere: %v %v", r, err)
	}
	for _, bad := range []string{"mas.hut", "Not a field", "mas.hut.store.in"} {
		if _, err := save(selectors, list.SaveRequest{Values: vals(`{"code":"BAD","name":"Bad","type":"report","usableOn":["` + bad + `"]}`)}); !refused(err, "usableOn", list.ReasonPattern) {
			t.Errorf("usable on %q: %v", bad, err)
		}
	}

	// The seeded selectors, on the seeded types.
	for hut, sel := range map[string]string{store.EURPalletCode: store.PalletRackSelector, store.PlasticBoxCode: store.PickShelfSelector} {
		r := findRow(t, en, selectors, sel)
		if r["type"] != "storeIn" || !slices.Equal(rowCodes(r["usableOn"]), []string{"mas.hut.storeInSelector", "base.locationdefinition.storeInSelector"}) {
			t.Errorf("selector %s = %v", sel, r)
		}
		if got := rowCodes(findRow(t, en, huts, hut)["storeInSelector"]); !slices.Equal(got, []string{sel}) {
			t.Errorf("%s: selectors %v, want %s", hut, got, sel)
		}
	}

	// The selector field of a handling unit type takes any number of selectors, only those that can be used on it.
	eur := findRow(t, en, huts, store.EURPalletCode)
	change := func(js string) (list.Row, error) {
		return save(huts, list.SaveRequest{ID: eur["id"].(string), Version: eur["version"].(int64), Values: vals(js)})
	}
	if _, err := change(`{"storeInSelector":["HU","DEV"]}`); !refused(err, "storeInSelector", list.ReasonFiltered) {
		t.Errorf("selector of another field: %v", err)
	}
	if _, err := change(`{"storeInSelector":["HU","NOPE"]}`); !refused(err, "storeInSelector", list.ReasonNoReference) {
		t.Errorf("unknown selector: %v", err)
	}
	if r, err := change(`{"storeInSelector":["PALLETRACK","HU"]}`); err != nil || !slices.Equal(rowCodes(r["storeInSelector"]), []string{"PALLETRACK", "HU"}) {
		t.Errorf("Store-In selectors: %v %v", r, err)
	}
	if ts, err := en.Targets(ctx, huts, "storeInSelector", ""); err != nil || len(ts) != 3 {
		t.Errorf("selectors offered on mas.hut: %v %v", ts, err)
	}

	// So does an own property of the type selector, for its collection.
	dev, err := save(devices, list.SaveRequest{Values: vals(`{"code":"FL-9","name":"Forklift","deviceType":"FORKLIFT","status":"parked","ind_chargeSelector":["DEV","NONE"]}`)})
	if !refused(err, "ind_chargeSelector", list.ReasonFiltered) {
		t.Errorf("own selector of another collection: %v %v", dev, err)
	}
	if dev, err = save(devices, list.SaveRequest{Values: vals(`{"code":"FL-9","name":"Forklift","deviceType":"FORKLIFT","status":"parked","ind_chargeSelector":["DEV","HU"]}`)}); err != nil ||
		len(rowCodes(dev["ind_chargeSelector"])) != 2 {
		t.Fatalf("own selectors: %v %v", dev, err)
	}
	if ts, err := en.Targets(ctx, devices, "ind_chargeSelector", ""); err != nil || len(ts) != 2 {
		t.Errorf("selectors offered on base.device: %v %v", ts, err)
	}

	// A selector that is used cannot be deleted.
	for code, title := range map[string]string{"HU": "Handling unit types", "DEV": "Devices"} {
		r := findRow(t, en, selectors, code)
		if err := en.Delete(ctx, selectors, list.DeleteRequest{ID: r["id"].(string), Version: r["version"].(int64)}, "user:test"); !isInUse(err, title) {
			t.Errorf("delete %s: %v", code, err)
		}
	}
}
