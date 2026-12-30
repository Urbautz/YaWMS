package yawmstest

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

func init() {
	register("list.itemHUTypes", tbAction(listItemHUTypes))
	register("list.recalculateItemHUT", tbAction(listRecalculateItemHUT))
}

// Moved from internal/list/itemhut_integration_test.go.

// TestItemHUTypes (MongoDB): the item's function "Assign handling unit
// types" with its dialog data, calculated and typed quantities, changes and
// removals in one go, version conflicts and refused rows; the list of the
// entries, and what they keep from being deleted.
func listItemHUTypes(t *TB) {
	ctx, en, _ := testEngine(t)
	cat := testCatalog(t)
	items, _ := cat.Get(store.CollItem)
	huts, _ := cat.Get(store.CollHUType)
	entries, _ := cat.Get(store.CollItemHUT)
	companies, _ := cat.Get(store.CollCompany)
	var ve *list.ValidationError
	refused := func(err error, field, reason string) bool { return errors.As(err, &ve) && ve.Fields[field] == reason }
	save := func(l *list.List, js string) (list.Row, error) {
		return saveRow(ctx, en, l, list.SaveRequest{Values: values(t, js)}, "user:test")
	}

	if _, err := save(companies, `{"code":"ACME","name":"Acme","address.street":"Main St","address.locality":"Town","address.countryCode":"US","currency":"USD"}`); err != nil {
		t.Fatal(err)
	}
	// 300 × 200 × 100 mm upright, 10 kg: 16 per layer on an EUR pallet, 18
	// layers in its 1,800 mm, but only 150 within its 1,500 kg.
	box, err := save(items, `{"company":"OWN","sku":"Box-1","thisSideUp":true,"gross.lengthMm":300,"gross.widthMm":200,"gross.heightMm":100,
		"grossWeightMg":10000000}`)
	if err != nil {
		t.Fatal(err)
	}
	acmeBox, err := save(items, `{"company":"ACME","sku":"Box-1"}`)
	if err != nil {
		t.Fatal(err)
	}
	pole, err := save(items, `{"company":"OWN","sku":"Pole","thisSideUp":true,"gross.lengthMm":100,"gross.widthMm":100,"gross.heightMm":2000}`)
	if err != nil {
		t.Fatal(err)
	}

	type data = list.AssignData
	dialog := func(r list.Row) data {
		t.Helper()
		d, err := en.ActionData(ctx, items, "assignHUTypes", r["id"].(string))
		if err != nil {
			t.Fatal(err)
		}
		return d.(data)
	}
	assign := func(r list.Row, p string) error {
		_, _, err := en.Action(ctx, items, "assignHUTypes", list.ActionRequest{ID: r["id"].(string), Version: r["version"].(int64),
			Params: json.RawMessage(p)}, "user:test")
		return err
	}

	d := dialog(box)
	if len(d.Entries) != 0 || len(d.HUTypes) != 2 || d.HUTypes[0].Code != store.EURPalletCode || d.HUTypes[1].Code != store.PlasticBoxCode {
		t.Fatalf("dialog = %+v", d)
	}
	if _, err := en.ActionData(ctx, items, "nope", box["id"].(string)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown action: %v", err)
	}
	if _, err := en.ActionData(list.WithCompanies(ctx, []string{"ACME"}), items, "assignHUTypes", box["id"].(string)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an item of another company: %v", err)
	}

	// Refused rows, each at its place; nothing written.
	for _, tt := range []struct {
		item                  list.Row
		params, field, reason string
	}{
		{box, `{"rows":[{"hut":"EUR1"}]}`, "rows.0.maxQty", list.ReasonRequired},
		{box, `{"rows":[{"hut":"EUR1","maxQty":0}]}`, "rows.0.maxQty", list.ReasonTooSmall},
		{box, `{"rows":[{"hut":"NOPE","maxQty":1}]}`, "rows.0.hut", list.ReasonNoReference},
		{box, `{"rows":[{"hut":"EUR1","maxQty":1},{"hut":"EUR1","calculate":true}]}`, "rows.1.hut", list.ReasonDuplicate},
		{box, `{"rows":[{"hut":"EUR1","maxQty":1,"pattern":"` + strings.Repeat("x", 501) + `"}]}`, "rows.0.pattern", list.ReasonTooLongText},
		{box, `{"rows":[{"hut":"EUR1","maxQty":1}],"extra":1}`, "rows", list.ReasonInvalid},
		{pole, `{"rows":[{"hut":"PB6440","calculate":true}]}`, "rows.0.calculate", list.ReasonDoesNotFit},
		{acmeBox, `{"rows":[{"hut":"EUR1","calculate":true}]}`, "rows.0.calculate", list.ReasonNoMeasures},
	} {
		if err := assign(tt.item, tt.params); !refused(err, tt.field, tt.reason) {
			t.Errorf("%s: %v, want %s at %s", tt.params, err, tt.reason, tt.field)
		}
	}
	if d := dialog(box); len(d.Entries) != 0 {
		t.Fatalf("written: %+v", d.Entries)
	}

	// Calculated and typed in.
	if err := assign(box, `{"rows":[{"hut":"EUR1","calculate":true},{"hut":"PB6440","maxQty":10,"pattern":" by hand "}]}`); err != nil {
		t.Fatal(err)
	}
	d = dialog(box)
	if len(d.Entries) != 2 {
		t.Fatalf("entries = %+v", d.Entries)
	}
	eur, pb := d.Entries[0], d.Entries[1]
	if eur.HUT != "EUR1" || eur.MaxQty != 150 || !eur.Calculated ||
		eur.Pattern != "Gross 300 × 200 × 100 mm · 18 layers × 16 (height up, 4 × 4) · limited by weight (288 → 150)" {
		t.Errorf("EUR1 = %+v", eur)
	}
	if pb.HUT != "PB6440" || pb.MaxQty != 10 || pb.Calculated || pb.Pattern != "by hand" {
		t.Errorf("PB6440 = %+v", pb)
	}

	// The dialog of before: what changed since is a conflict.
	for _, p := range []string{
		`{"rows":[{"hut":"EUR1","calculate":true}]}`, // EUR1 exists now
		`{"rows":[{"id":"` + eur.ID + `","version":9,"hut":"EUR1","maxQty":1}],"removed":[{"id":"` + pb.ID + `","version":1}]}`,
		`{"rows":[{"id":"` + eur.ID + `","version":1,"hut":"EUR1","maxQty":1}]}`, // PB6440 neither kept nor removed
		`{"rows":[{"id":"` + eur.ID + `","version":1,"hut":"PB6440","maxQty":1}],"removed":[{"id":"` + pb.ID + `","version":1}]}`,
	} {
		if err := assign(box, p); !errors.Is(err, store.ErrVersionConflict) {
			t.Errorf("%s: %v", p, err)
		}
	}

	// Changed and removed in one go; unchanged rows are not written.
	if err := assign(box, `{"rows":[{"id":"`+eur.ID+`","version":1,"hut":"EUR1","maxQty":100}],"removed":[{"id":"`+pb.ID+`","version":1}]}`); err != nil {
		t.Fatal(err)
	}
	d = dialog(box)
	if len(d.Entries) != 1 || d.Entries[0] != (list.AssignEntry{ID: eur.ID, Version: 2, HUT: "EUR1", MaxQty: 100}) {
		t.Errorf("entries = %+v", d.Entries)
	}
	if err := assign(box, `{"rows":[{"id":"`+eur.ID+`","version":2,"hut":"EUR1","maxQty":100}]}`); err != nil {
		t.Fatal(err)
	}
	if d := dialog(box); d.Entries[0].Version != 2 {
		t.Errorf("unchanged written: %+v", d.Entries)
	}
	h, err := en.History(ctx, entries, eur.ID)
	if err != nil || len(h.Entries) != 2 {
		t.Errorf("history = %+v, %v", h, err)
	}

	// The list: a new entry is typed in, a changed quantity no longer calculated.
	row, err := save(entries, `{"company":"OWN","sku":"Box-1","hut":"PB6440","maxQty":5}`)
	if err != nil || row["calculated"] != false || row["active"] != true {
		t.Fatalf("PB6440: %v %v", row, err)
	}
	if _, err := save(entries, `{"company":"OWN","sku":"Box-1","hut":"PB6440","maxQty":5}`); !refused(err, "hut", list.ReasonDuplicate) {
		t.Errorf("twice: %v", err)
	}
	if _, err := save(entries, `{"company":"OWN","sku":"Nope","hut":"PB6440","maxQty":5}`); !refused(err, "sku", list.ReasonNoReference) {
		t.Errorf("unknown item: %v", err)
	}
	if _, err := save(entries, `{"company":"OWN","sku":"Box-1","hut":"PB6440","maxQty":5,"calculated":true}`); !refused(err, "calculated", list.ReasonReadOnly) {
		t.Errorf("calculated typed in: %v", err)
	}
	can, err := save(items, `{"company":"OWN","sku":"Can","thisSideUp":true,"net.lengthMm":100,"net.widthMm":100,"net.heightMm":100}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := assign(can, `{"rows":[{"hut":"EUR1","calculate":true}]}`); err != nil {
		t.Fatal(err)
	}
	pd := dialog(can)
	if len(pd.Entries) != 1 || !pd.Entries[0].Calculated || pd.Entries[0].MaxQty != 1728 { // 12 × 8, 18 layers; no weight
		t.Fatalf("Can: %+v", pd.Entries)
	}
	changed, err := saveRow(ctx, en, entries, list.SaveRequest{ID: pd.Entries[0].ID, Version: 1, Values: values(t, `{"maxQty":90}`)}, "user:test")
	if err != nil || changed["calculated"] != false || changed["maxQty"] != int64(90) {
		t.Errorf("changed: %v %v", changed, err)
	}

	// The item and the type have entries: not deleted; the item of another
	// company with the same SKU has none.
	del := func(l *list.List, r list.Row) error {
		return en.Delete(ctx, l, list.DeleteRequest{ID: r["id"].(string), Version: r["version"].(int64)}, "user:test")
	}
	if err := del(items, box); !isInUse(err, "HU types") {
		t.Errorf("delete Box-1: %v", err)
	}
	if err := del(huts, findRow(t, en, huts, store.EURPalletCode)); !isInUse(err, "Items") {
		t.Errorf("delete EUR1: %v", err)
	}
	if err := del(items, acmeBox); err != nil {
		t.Errorf("delete Box-1 of ACME: %v", err)
	}
	want := []list.Relation{
		{List: store.CollItemHUT, Field: "sku", Title: "HU types", With: map[string]string{"company": "company"}},
		{List: store.CollItem, Field: "family", Title: "Family", With: map[string]string{"company": "company"}, Siblings: true},
	}
	if rel := items.Meta().Related; !reflect.DeepEqual(rel, want) {
		t.Errorf("related = %+v", rel)
	}
	if entries.CompanyField != "company" {
		t.Errorf("company field = %q", entries.CompanyField)
	}
}

// TestRecalculateItemHUT (MongoDB): the function "Recalculate max. quantity"
// of the entries writes a calculated entry only if the result changed, and
// leaves one typed in as it is.
func listRecalculateItemHUT(t *TB) {
	ctx, en, _ := testEngine(t)
	cat := testCatalog(t)
	items, _ := cat.Get(store.CollItem)
	entries, _ := cat.Get(store.CollItemHUT)
	var ve *list.ValidationError

	box, err := saveRow(ctx, en, items, list.SaveRequest{Values: values(t, `{"company":"OWN","sku":"Box-1","thisSideUp":true,
		"gross.lengthMm":300,"gross.widthMm":200,"gross.heightMm":100,"grossWeightMg":10000000}`)}, "user:test")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := en.Action(ctx, items, "assignHUTypes", list.ActionRequest{ID: box["id"].(string), Version: box["version"].(int64),
		Params: json.RawMessage(`{"rows":[{"hut":"EUR1","calculate":true},{"hut":"PB6440","maxQty":10}]}`)}, "user:test"); err != nil {
		t.Fatal(err)
	}
	d, err := en.ActionData(ctx, items, "assignHUTypes", box["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	eur, pb := d.(list.AssignData).Entries[0], d.(list.AssignData).Entries[1]
	recalc := func(e list.AssignEntry, version int64) (list.Row, error) {
		row, _, err := en.Action(ctx, entries, "recalculate", list.ActionRequest{ID: e.ID, Version: version}, "user:test")
		return row, err
	}
	changeItem := func(js string) {
		t.Helper()
		var err error
		box, err = saveRow(ctx, en, items, list.SaveRequest{ID: box["id"].(string), Version: box["version"].(int64), Values: values(t, js)}, "user:test")
		if err != nil {
			t.Fatal(err)
		}
	}

	// Nothing changed: not written.
	row, err := recalc(eur, 1)
	if err != nil || row["version"] != int64(1) || row["maxQty"] != int64(150) {
		t.Fatalf("unchanged: %v %v", row, err)
	}
	// Lighter now: the space limits it.
	changeItem(`{"grossWeightMg":5000000}`)
	row, err = recalc(eur, 1)
	if err != nil || row["version"] != int64(2) || row["maxQty"] != int64(288) || row["calculated"] != true ||
		row["pattern"] != "Gross 300 × 200 × 100 mm · 18 layers × 16 (height up, 4 × 4)" {
		t.Fatalf("recalculated: %v %v", row, err)
	}
	if _, err := recalc(eur, 1); !errors.Is(err, store.ErrVersionConflict) {
		t.Errorf("stale: %v", err)
	}
	// Typed in: stays.
	row, err = recalc(pb, 1)
	if err != nil || row["version"] != int64(1) || row["maxQty"] != int64(10) {
		t.Errorf("typed in: %v %v", row, err)
	}
	// Heavier than the max. load: refused, the entry stays.
	changeItem(`{"grossWeightMg":2000000000}`)
	if _, err := recalc(eur, 2); !errors.As(err, &ve) || ve.Fields["maxQty"] != list.ReasonDoesNotFit {
		t.Errorf("does not fit: %v", err)
	}
	if a, ok := entries.Action("recalculate"); !ok || !a.Multi || a.Dialog != "" {
		t.Errorf("action = %+v", a)
	}
}
