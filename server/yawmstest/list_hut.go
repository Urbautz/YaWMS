package yawmstest

import (
	"encoding/json"
	"errors"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func init() {
	register("list.handlingUnitTypes", tbAction(listHandlingUnitTypes))
}

// Moved from internal/list/hut_integration_test.go.

// TestHandlingUnitTypes: the seeded EUR pallet, types stored in mm and mg,
// and the stacking entries with their checks.
func listHandlingUnitTypes(t *TB) {
	ctx, en, s := testEngine(t)
	cat := testCatalog(t)
	huts, _ := cat.Get(store.CollHUType)
	stacks, _ := cat.Get(store.CollHUStack)
	vals := func(js string) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(js), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	var ve *list.ValidationError
	refused := func(err error, field, reason string) bool { return errors.As(err, &ve) && ve.Fields[field] == reason }

	eur := findRow(t, en, huts, store.EURPalletCode)
	if eur["outside.lengthMm"] != int64(1200) || eur["loadSpace.heightMm"] != int64(1800) || eur["taraMg"] != int64(25_000_000) ||
		eur["maxLoadMg"] != int64(1_500_000_000) || eur["loadType"] != "onTop" || eur["flexible.height"] != true || eur["reusable"] != true {
		t.Errorf("EUR1 = %v", eur)
	}
	pb := findRow(t, en, huts, store.PlasticBoxCode)
	if pb["loadType"] != "inside" || pb["outside.lengthMm"] != int64(600) || pb["outside.heightMm"] != int64(400) ||
		pb["loadSpace.lengthMm"] != int64(595) || pb["loadSpace.heightMm"] != int64(395) {
		t.Errorf("%s = %v", store.PlasticBoxCode, pb)
	}
	if on := findRow(t, en, stacks, store.PlasticBoxCode); on["lower"] != store.EURPalletCode || on["perLayer"] != int64(4) || on["maxLayers"] != int64(4) {
		t.Errorf("%s on %s = %v", store.PlasticBoxCode, store.EURPalletCode, on)
	}
	// Bootstrap again: nothing new.
	if res, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"}); err != nil || len(res.Created) != 0 {
		t.Errorf("second bootstrap: %v, %v", res.Created, err)
	}

	box := func(code string) list.Row {
		t.Helper()
		r, err := saveRow(ctx, en, huts, list.SaveRequest{Values: vals(`{"code":"` + code + `","name":"Box","loadType":"inside",
			"outside.lengthMm":600,"outside.widthMm":400,"outside.heightMm":300,
			"loadSpace.lengthMm":580,"loadSpace.widthMm":380,"loadSpace.heightMm":280,
			"flexible.height":true,"taraMg":350000,"maxLoadMg":20000000,"maxStack":4}`)}, "user:test")
		if err != nil {
			t.Fatalf("box %s: %v", code, err)
		}
		return r
	}
	a := box("BOXA")
	box("BOXB")
	box("BOXC")
	var stored bson.D
	if err := s.DB().Collection(store.CollHUType).FindOne(ctx, bson.D{{Key: "code", Value: "BOXA"}}).Decode(&stored); err != nil {
		t.Fatal(err)
	}
	if _, ok := lookup(lookup(stored, "outside").(bson.D), "lengthMm").(int64); !ok || lookup(stored, "maxLoadMg") != int64(20000000) {
		t.Errorf("stored = %v", stored)
	}
	// The load space of a box cannot be higher than the box.
	if _, err := saveRow(ctx, en, huts, list.SaveRequest{ID: a["id"].(string), Version: 1, Values: vals(`{"loadSpace.heightMm":301}`)}, "user:test"); !refused(err, "loadSpace.heightMm", list.ReasonRule) {
		t.Errorf("load space above the box: %v", err)
	}

	stack := func(js string) (list.Row, error) {
		return saveRow(ctx, en, stacks, list.SaveRequest{Values: vals(js)}, "user:test")
	}
	if _, err := stack(`{"upper":"BOXA","lower":"BOXA","perLayer":1,"maxLayers":1}`); !refused(err, "lower", list.ReasonRule) {
		t.Errorf("same type: %v", err)
	}
	if _, err := stack(`{"upper":"BOXA","lower":"NOPE","perLayer":1,"maxLayers":1}`); !refused(err, "lower", list.ReasonNoReference) {
		t.Errorf("unknown type: %v", err)
	}
	onEUR, err := stack(`{"upper":"BOXA","lower":"EUR1","perLayer":4,"maxLayers":5}`)
	if err != nil || onEUR["active"] != true || len(rowCodes(onEUR["sameLayer"])) != 0 {
		t.Fatalf("BOXA on EUR1: %v %v", onEUR, err)
	}
	// The same box on another carrier, but each pair once.
	onBox, err := stack(`{"upper":"BOXA","lower":"BOXC","perLayer":1,"maxLayers":1}`)
	if err != nil {
		t.Fatalf("BOXA on BOXC: %v", err)
	}
	if _, err := stack(`{"upper":"BOXA","lower":"EUR1","perLayer":2,"maxLayers":2}`); !refused(err, "lower", list.ReasonDuplicate) {
		t.Errorf("pair twice: %v", err)
	}
	if _, err := saveRow(ctx, en, stacks, list.SaveRequest{ID: onBox["id"].(string), Version: 1, Values: vals(`{"lower":"EUR1"}`)}, "user:test"); !refused(err, "lower", list.ReasonDuplicate) {
		t.Errorf("changed to a pair that exists: %v", err)
	}

	// Same layer: only types that have an entry of their own for the carrier.
	same := list.SaveRequest{ID: onEUR["id"].(string), Version: 1, Values: vals(`{"sameLayer":["BOXB"]}`)}
	if _, err := saveRow(ctx, en, stacks, same, "user:test"); !refused(err, "sameLayer", list.ReasonNotOnLower) {
		t.Errorf("same layer without an entry: %v", err)
	}
	if _, err := saveRow(ctx, en, stacks, list.SaveRequest{ID: onEUR["id"].(string), Version: 1, Values: vals(`{"sameLayer":["BOXA"]}`)}, "user:test"); !refused(err, "sameLayer", list.ReasonRule) {
		t.Errorf("same layer with itself: %v", err)
	}
	if _, err := stack(`{"upper":"BOXB","lower":"EUR1","perLayer":6,"maxLayers":5}`); err != nil {
		t.Fatal(err)
	}
	if row, err := saveRow(ctx, en, stacks, same, "user:test"); err != nil || len(rowCodes(row["sameLayer"])) != 1 {
		t.Errorf("same layer: %v %v", row, err)
	}

	// A type that is used cannot be deleted.
	b := findRow(t, en, huts, "BOXB")
	if err := en.Delete(ctx, huts, list.DeleteRequest{ID: b["id"].(string), Version: b["version"].(int64)}, "user:test"); !isInUse(err, "Placed on") || !isInUse(err, "Same layer") {
		t.Errorf("delete BOXB: %v", err)
	}
	if err := en.Delete(ctx, huts, list.DeleteRequest{ID: eur["id"].(string), Version: eur["version"].(int64)}, "user:test"); !isInUse(err, "Carries") {
		t.Errorf("delete EUR1: %v", err)
	}
}
