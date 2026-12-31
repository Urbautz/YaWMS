package yawmstest

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

func init() {
	register("list.individualCollections", tbAction(listIndividualCollections))
	register("list.indexedProperties", tbAction(listIndexedProperties))
	register("list.tableProperties", tbAction(listTableProperties))
}

// Moved from internal/list/custom_integration_test.go.

// TestIndividualCollections (MongoDB): the list, form values, references and
// filters of an individual collection, and what disabling it does.
func listIndividualCollections(t *TB) {
	t.Parallel()
	ctx, _, s := testEngine(t)
	files := loadFiles(t)
	live := store.NewLive(s.DB(), files)
	var cat *list.Catalog
	var en *list.Engine
	save := func(c store.CustomCollection) (store.CustomCollection, error) {
		t.Helper()
		check := func(d store.Definitions) []store.Issue { return list.NewCatalog(d.All, d.Custom).Check(c.Collection) }
		saved, err := live.SaveCustom(ctx, c, check, "user:admin", "test", slog.New(slog.DiscardHandler))
		if err == nil {
			d, err := live.Current(ctx)
			if err != nil {
				t.Fatal(err)
			}
			cat = list.NewCatalog(d.All, d.Custom)
			en = newEngine(d.Store, cat)
		}
		return saved, err
	}
	must := func(c store.CustomCollection) store.CustomCollection {
		t.Helper()
		saved, err := save(c)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	decimals := 2
	supplier := must(store.CustomCollection{Collection: "ind.supplier", Title: "Suppliers", Active: true, History: true, Properties: []store.Property{
		{Name: "region", Title: "Region", Type: store.PropChoice, Active: true, Options: []store.StatusValue{{Value: "eu", Title: "Europe"}, {Value: "us", Title: "America"}}},
		store.NameProperty(),
	}})
	pallet := must(store.CustomCollection{Collection: "ind.pallet", Title: "Pallets", Active: true, History: false, Properties: []store.Property{
		{Name: "supplier", Title: "Supplier", Type: store.PropReference, Active: true, RefersTo: "ind.supplier", Filter: `{"field":"region","op":"eq","value":"eu"}`},
		{Name: "price", Title: "Price", Type: store.PropCurrency, Currency: "EUR", Active: true, Min: "0", Required: true},
		{Name: "weight", Title: "Weight", Type: store.PropNumber, Unit: "kg", Active: true, Decimals: &decimals, Max: "1500"},
		{Name: "expiry", Title: "Expiry", Type: store.PropDate, Active: true, Min: "2026-01-01"},
		{Name: "url", Title: "Link", Type: store.PropLink, Active: true},
		{Name: "state", Title: "State", Type: store.PropStatus, Active: true, Options: []store.StatusValue{{Value: "new", Title: "New"}, {Value: "sent", Title: "Sent"}, {Value: "lost", Title: "Lost"}},
			Initial: []string{"new"}, Transitions: []store.Transition{{From: "new", To: []string{"sent"}}}},
		store.NameProperty(),
	}})
	row := func(id, js string, version int64) (list.Row, error) {
		t.Helper()
		l, ok := cat.Get(id)
		if !ok {
			t.Fatalf("no list %s", id)
		}
		req := list.SaveRequest{Version: version}
		if err := json.Unmarshal([]byte(js), &req); err != nil {
			t.Fatal(err)
		}
		return saveRow(ctx, en, l, req, "user:anna")
	}
	create := func(id, js string) list.Row {
		t.Helper()
		r, err := row(id, js, 0)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	refused := func(id, js, field, want string) {
		t.Helper()
		_, err := row(id, js, 1)
		var ve *list.ValidationError
		if !errors.As(err, &ve) || ve.Fields[field] != want {
			t.Errorf("%s: %v, want %s: %s", js, err, field, want)
		}
	}
	create("ind.supplier", `{"values":{"code":"S1","name":"One","region":"eu"}}`)
	create("ind.supplier", `{"values":{"code":"S2","name":"Two","region":"us"}}`)
	p1 := create("ind.pallet", `{"values":{"code":"P1","name":"First","supplier":"S1","price":"12.50","weight":10.25,"expiry":"2026-12-24","url":"https://example.com/x"}}`)
	if p1["state"] != "new" || p1["expiry"] != "2026-12-24" || p1["price"] != "12.50" {
		t.Errorf("P1 = %v", p1)
	}
	base := `{"values":{"code":"P2","name":"Second","price":1,`
	refused("ind.pallet", `{"values":{"code":"P2","name":"x"}}`, "price", list.ReasonRequired)
	refused("ind.pallet", base+`"supplier":"S2"}}`, "supplier", list.ReasonFiltered)
	refused("ind.pallet", base+`"supplier":"S9"}}`, "supplier", list.ReasonNoReference)
	refused("ind.pallet", base+`"weight":1.255}}`, "weight", list.ReasonDecimals)
	refused("ind.pallet", base+`"weight":1500.01}}`, "weight", list.ReasonTooLarge)
	refused("ind.pallet", `{"values":{"code":"P2","name":"x","price":-1}}`, "price", list.ReasonTooSmall)
	refused("ind.pallet", base+`"expiry":"2025-12-31"}}`, "expiry", list.ReasonTooSmall)
	refused("ind.pallet", base+`"expiry":"2026-02-30"}}`, "expiry", list.ReasonInvalid)
	refused("ind.pallet", base+`"url":"javascript:alert(1)"}}`, "url", list.ReasonLink)
	refused("ind.pallet", base+`"state":"sent"}}`, "state", list.ReasonInitial)
	refused("ind.pallet", `{"values":{"code":"P1","name":"x","price":1}}`, "code", list.ReasonDuplicate)
	refused("ind.pallet", `{"id":"`+p1["id"].(string)+`","values":{"state":"lost"}}`, "state", list.ReasonTransition)

	pallets, _ := cat.Get("ind.pallet")
	suppliers, _ := cat.Get("ind.supplier")
	ts, err := en.Targets(ctx, pallets, "supplier", "")
	if err != nil || !slices.Equal(ts, []list.Target{{Code: "S1", Name: "One"}}) {
		t.Errorf("targets = %v, %v", ts, err)
	}
	if ts, _ := en.Targets(ctx, pallets, "supplier", "zz"); len(ts) != 0 {
		t.Errorf("targets zz = %v", ts)
	}
	q := func(js string) list.Query {
		var q list.Query
		if err := json.Unmarshal([]byte(js), &q); err != nil {
			t.Fatal(err)
		}
		return q
	}
	for _, filter := range []string{
		`{"field":"expiry","op":"between","values":["2026-12-01","2026-12-31"]}`, `{"field":"state","op":"in","values":["new","sent"]}`,
		`{"field":"price","op":"gt","value":12}`, `{"field":"supplier","op":"eq","value":"S1"}`,
	} {
		res, err := en.Query(ctx, pallets, q(`{"filter":`+filter+`,"totals":true,"aggregate":["price:sum","state","expiry:max"]}`))
		if err != nil || res.Total != 1 || res.Totals.Aggregates["price"].Sum != "12.50" || res.Totals.Aggregates["expiry"].Max != "2026-12-24" {
			t.Errorf("%s: %+v, %v", filter, res, err)
		}
	}
	if res, err := en.Query(ctx, pallets, q(`{"group":["expiry"]}`)); err != nil || len(res.Groups) != 1 || res.Groups[0].Key != "2026-12-24" {
		t.Errorf("grouped by day: %+v, %v", res, err)
	}

	// No history, no past states.
	if _, err := en.Query(ctx, pallets, list.Query{AsOf: time.Now().Format(time.RFC3339)}); err == nil {
		t.Error("as of works without history")
	}
	if _, err := en.History(ctx, pallets, p1["id"].(string)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("history without history: %v", err)
	}

	// References: the supplier is in use, and shows its pallets.
	s1, _ := en.Query(ctx, suppliers, q(`{"filter":{"field":"code","op":"eq","value":"S1"}}`))
	var use *list.InUseError
	del := list.DeleteRequest{ID: s1.Rows[0]["id"].(string), Version: 1}
	if err := en.Delete(ctx, suppliers, del, "user:anna"); !errors.As(err, &use) || use.Uses[0] != (list.Use{Title: "Pallets", Count: 1}) {
		t.Errorf("delete S1: %v", err)
	}
	if rel := suppliers.Meta().Related; !reflect.DeepEqual(rel, []list.Relation{{List: "ind.pallet", Field: "supplier", Title: "Pallets"}}) {
		t.Errorf("related = %v", rel)
	}

	// What a filter elsewhere uses cannot go.
	broken := supplier
	broken.Properties = []store.Property{}
	if _, err := save(broken); err == nil || !strings.Contains(err.Error(), "used.ind.pallet.supplier: filter") {
		t.Errorf("removing region: %v", err)
	}
	bad := pallet
	bad.Properties = slices.Clone(pallet.Properties)
	bad.Properties[0].Filter = `{"field":"nope","op":"eq","value":1}`
	if _, err := save(bad); err == nil || !strings.Contains(err.Error(), "properties.0.filter: filter") {
		t.Errorf("a filter on an unknown field: %v", err)
	}

	// The list of the collections themselves.
	colls, _ := cat.Get("base.collection")
	names := func(js string) string {
		t.Helper()
		res, err := en.Query(ctx, colls, q(js))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range res.Rows {
			out = append(out, fmt.Sprintf("%v/%v/%v/%v", r["collection"], r["title"], r["kind"], r["propertyCount"]))
		}
		return strings.Join(out, " ")
	}
	if got := names(`{}`); got != "ind.pallet/Pallets/individual/7 ind.supplier/Suppliers/individual/2 base.company/Companies/yawms/0 base.country/Countries/yawms/0 base.devicetype/Device types/yawms/0 "+
		"base.device/Devices/yawms/0 mas.hutstack/HU type stacking/yawms/0 mas.hut/Handling unit types/yawms/0 mas.itemhut/Item HU types/yawms/0 mas.itemtype/Item types/yawms/0 mas.item/Items/yawms/0 "+
		"base.language/Languages/yawms/0 base.locationdefinition/Location definitions/yawms/0 mas.locationgroup/Location groups/yawms/0 "+
		"base.locationranking/Location rankings/yawms/0 base.numberrange/Number ranges/yawms/0 base.rule/Plausibility rules/yawms/0 base.role/Roles/yawms/0 base.selector/Selectors/yawms/0 base.strategy/Strategies/yawms/0 "+
		"base.user/Users/yawms/0 base.warehouse/Warehouses/yawms/0 base.workflowstep/Workflow steps/yawms/0 base.workflowtrigger/Workflow triggers/yawms/0 base.workflowdefinition/Workflows/yawms/0" {
		t.Errorf("collections = %s", got)
	}
	if got := names(`{"filter":{"field":"history","op":"eq","value":false}}`); !strings.HasPrefix(got, "ind.pallet/") || strings.Contains(got, " ind.") {
		t.Errorf("collections without history = %s", got)
	}
	if got := names(`{"search":"device t"}`); got != "base.devicetype/Device types/yawms/0" {
		t.Errorf("search = %s", got)
	}
	if res, err := en.Query(ctx, colls, q(`{"group":["kind"]}`)); err != nil || len(res.Groups) != 2 || res.Groups[1].Count != 23 {
		t.Errorf("by kind: %+v, %v", res, err)
	}
	devID := collectionID("base.device").Hex()
	if r, err := en.Row(ctx, colls, devID); err != nil || r["title"] != "Devices" || r["version"] != nil {
		t.Errorf("row of base.device = %v, %v", r, err)
	}
	if r, err := en.Row(ctx, colls, pallet.ID.Hex()); err != nil || r["title"] != "Pallets" {
		t.Errorf("row of ind.pallet = %v, %v", r, err)
	}
	if _, err := saveRow(ctx, en, colls, list.SaveRequest{ID: pallet.ID.Hex(), Version: 1}, "user:anna"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("saving a definition as a row: %v", err)
	}
	if err := en.Delete(ctx, colls, list.DeleteRequest{ID: pallet.ID.Hex(), Version: 1}, "user:anna"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleting a definition: %v", err)
	}

	// Disabled: not reachable, but its records still count.
	pallet.Active = false
	pallet = must(pallet)
	if _, ok := cat.Get("ind.pallet"); ok || len(cat.Menu()[0].Items) != 1 {
		t.Error("a disabled collection can be reached")
	}
	suppliers, _ = cat.Get("ind.supplier")
	if len(suppliers.Meta().Related) != 0 {
		t.Error("a disabled collection shows as related")
	}
	if err := en.Delete(ctx, suppliers, del, "user:anna"); !errors.As(err, &use) {
		t.Errorf("delete S1 while pallets are disabled: %v", err)
	}
	pallet.Active = true
	must(pallet)
	if l, ok := cat.Get("ind.pallet"); !ok {
		t.Error("enabled again, but not there")
	} else if r, err := en.Row(ctx, l, p1["id"].(string)); err != nil || r["supplier"] != "S1" {
		t.Errorf("P1 after enabling: %v, %v", r, err)
	}
	// A disabled target: values stay, new ones are refused.
	supplier.Active = false
	must(supplier)
	refused("ind.pallet", base+`"supplier":"S1"}}`, "supplier", list.ReasonNoReference)

	// Properties of a list of YaWMS.
	must(store.CustomCollection{Collection: "base.device", Properties: []store.Property{
		{Name: "price", Title: "Price", Type: store.PropCurrency, Currency: "EUR", Active: true},
		{Name: "old", Title: "Old", Type: store.PropText, Active: false},
	}, Statuses: []store.StatusExtension{{Field: "status", Values: []store.StatusValue{{Value: "scrapped", Title: "Scrapped", BehavesLike: "defective"}},
		Transitions: []store.Transition{{From: "defective", To: []string{"scrapped"}}}}}})
	if r, err := en.Row(ctx, colls, devID); err != nil || r["propertyCount"] != int64(2) || r["version"] != int64(1) || r["title"] != "Devices" {
		t.Errorf("row of the customized base.device = %v, %v", r, err)
	}
	devices, _ := cat.Get("base.device")
	f, ok := devices.Field("ind_price")
	if _, old := devices.Field("ind_old"); !ok || f.Currency != "EUR" || old {
		t.Errorf("device fields: %+v, inactive shown %v", f, old)
	}
	if st, _ := devices.Field("status"); len(st.Options) != 5 || st.Options[4].System || !slices.Contains(st.Transitions["defective"], "scrapped") {
		t.Errorf("status = %+v", st)
	}
	create("base.device", `{"values":{"code":"FL-1","name":"F","deviceType":"FORKLIFT","ind_price":"99.90"}}`)
	// And of the master data.
	must(store.CustomCollection{Collection: store.CollHUType, Properties: []store.Property{
		{Name: "material", Title: "Material", Type: store.PropText, Active: true},
	}})
	if huts, _ := cat.Get(store.CollHUType); !slices.ContainsFunc(huts.Fields, func(f list.Field) bool { return f.Name == "ind_material" }) {
		t.Errorf("mas.hut fields: %+v", huts.Fields)
	}
	if _, err := save(store.CustomCollection{Collection: "ind.dup", Title: "Dup", Properties: []store.Property{{Name: "x", Title: "Code", Type: store.PropText, Active: true}}}); err == nil {
		t.Error("a title of a standard field was accepted")
	}
}

// TestIndexedProperties (MongoDB): the index of a property is built, replaced
// and dropped with its settings; a unique one refuses a value twice, but not
// two records without one, and cannot be switched on while values repeat.
func listIndexedProperties(t *TB) {
	t.Parallel()
	ctx, _, s := testEngine(t)
	live := store.NewLive(s.DB(), loadFiles(t))
	var en *list.Engine
	var cat *list.Catalog
	save := func(c store.CustomCollection) (store.CustomCollection, error) {
		t.Helper()
		saved, err := live.SaveCustom(ctx, c, nil, "user:admin", "test", slog.New(slog.DiscardHandler))
		if err == nil {
			d, err := live.Current(ctx)
			if err != nil {
				t.Fatal(err)
			}
			cat = list.NewCatalog(d.All, d.Custom)
			en = newEngine(d.Store, cat)
		}
		return saved, err
	}
	indexes := func() string {
		t.Helper()
		specs, err := s.DB().Collection("ind.box").Indexes().ListSpecifications(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, ix := range specs {
			names = append(names, ix.Name)
		}
		slices.Sort(names)
		return strings.Join(names, " ")
	}
	box, err := save(store.CustomCollection{Collection: "ind.box", Title: "Boxes", Active: true, History: true, Properties: []store.Property{
		store.NameProperty(),
		{Name: "serial", Title: "Serial", Type: store.PropText, Active: true, Index: true, Unique: true},
		{Name: "batch", Title: "Batch", Type: store.PropText, Active: true, Index: true},
		{Name: "layers", Title: "Layers", Type: store.PropNumber, Active: true, Index: true},
		{Name: "color", Title: "Color", Type: store.PropChoice, Active: true, Index: true,
			Options: []store.StatusValue{{Value: "red", Title: "Bright red"}, {Value: "blue", Title: "Navy"}}},
		{Name: "count", Title: "Count", Type: store.PropInt, Active: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got := indexes(); got != "_id_ code_unique idx_batch idx_color idx_layers uniq_serial" {
		t.Errorf("indexes = %s", got)
	}
	l, _ := cat.Get("ind.box")
	put := func(js string) error {
		t.Helper()
		var req list.SaveRequest
		if err := json.Unmarshal([]byte(js), &req); err != nil {
			t.Fatal(err)
		}
		_, err := saveRow(ctx, en, l, req, "user:anna")
		return err
	}
	for _, js := range []string{`{"values":{"code":"A","serial":"S1","batch":"B","layers":12.5,"color":"red","count":77}}`,
		`{"values":{"code":"B","batch":"B","layers":3,"color":"blue"}}`, `{"values":{"code":"C","batch":"B"}}`} {
		if err := put(js); err != nil {
			t.Fatalf("%s: %v", js, err)
		}
	}
	// The quick search finds the indexed properties, not the others.
	if !slices.Equal(l.Search, []string{"code", "name", "serial", "batch", "layers", "color"}) {
		t.Errorf("search = %v", l.Search)
	}
	for search, want := range map[string]string{"s1": "A", "12,5": "A", "bright": "A", "navy b": "B", "3": "B", "77": "", "blue": "", "x": ""} {
		res, err := en.Query(ctx, l, list.Query{Search: search})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range res.Rows {
			got = append(got, r["code"].(string))
		}
		if strings.Join(got, " ") != want {
			t.Errorf("search %q = %v, want %s", search, got, want)
		}
	}
	var ve *list.ValidationError
	if err := put(`{"values":{"code":"D","serial":"S1"}}`); !errors.As(err, &ve) || ve.Fields["serial"] != list.ReasonDuplicate {
		t.Errorf("a serial twice: %v", err)
	}
	if err := put(`{"values":{"code":"A","serial":"S2"}}`); !errors.As(err, &ve) || ve.Fields["code"] != list.ReasonDuplicate {
		t.Errorf("a code twice: %v", err)
	}

	// The batch cannot be unique while three boxes share one.
	box.Properties[2].Unique = true
	if _, err := save(box); err == nil || !strings.Contains(err.Error(), "properties.2.unique: notUnique") {
		t.Errorf("unique batch: %v", err)
	}
	var de *store.DefinitionError
	if errors.As(err, &de) && de.Issues[0].Count != 3 {
		t.Errorf("issues = %+v", de.Issues)
	}
	// Serial only indexed, batch without: the stale indexes go.
	box.Properties[2].Unique, box.Properties[2].Index, box.Properties[1].Unique = false, false, false
	if box, err = save(box); err != nil {
		t.Fatal(err)
	}
	if got := indexes(); got != "_id_ code_unique idx_color idx_layers idx_serial" {
		t.Errorf("indexes = %s", got)
	}
	if err := put(`{"values":{"code":"D","serial":"S1"}}`); err != nil {
		t.Errorf("a serial twice, not unique: %v", err)
	}
}

// TestTableProperties (MongoDB): an own property of type rows is a table
// field: its columns are checked per row, it is searched in its texts and
// filtered like other tables.
func listTableProperties(t *TB) {
	t.Parallel()
	ctx, _, s := testEngine(t)
	live := store.NewLive(s.DB(), loadFiles(t))
	if _, err := live.SaveCustom(ctx, store.CustomCollection{Collection: "ind.shelf", Title: "Shelves", Active: true, History: true, Properties: []store.Property{
		store.NameProperty(),
		{Name: "parts", Title: "Parts", Type: store.PropRows, Active: true, MaxRows: 3, Columns: []store.Property{
			{Name: "part", Title: "Part", Type: store.PropText, Required: true, MaxLength: 20},
			{Name: "qty", Title: "Quantity", Type: store.PropInt, Min: "1"},
			{Name: "weight", Title: "Weight", Type: store.PropNumber, Unit: "kg"},
			{Name: "spare", Title: "Spare", Type: store.PropBool},
			{Name: "size", Title: "Size", Type: store.PropChoice, Options: []store.StatusValue{{Value: "s", Title: "Small"}, {Value: "l", Title: "Large"}}},
		}},
	}}, nil, "user:admin", "test", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	d, err := live.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cat := list.NewCatalog(d.All, d.Custom)
	en := newEngine(d.Store, cat)
	l, _ := cat.Get("ind.shelf")
	f, ok := l.Field("parts")
	if !ok || f.Type != list.TypeRows || f.MaxRows != 3 || len(f.Fields) != 5 || !f.Fields[0].Required || f.Fields[2].Unit != "kg" || len(f.Fields[4].Options) != 2 {
		t.Fatalf("parts = %+v", f)
	}
	if !slices.Contains(l.Search, "parts") {
		t.Errorf("search = %v", l.Search)
	}
	put := func(js string) error {
		t.Helper()
		var req list.SaveRequest
		if err := json.Unmarshal([]byte(js), &req); err != nil {
			t.Fatal(err)
		}
		_, err := saveRow(ctx, en, l, req, "user:anna")
		return err
	}
	if err := put(`{"values":{"code":"S1","parts":[{"part":"Bolt","qty":4,"weight":"0.25","size":"s"},{"part":"Nut","spare":true}]}}`); err != nil {
		t.Fatal(err)
	}
	var ve *list.ValidationError
	if err := put(`{"values":{"code":"S2","parts":[{"qty":0,"size":"x"}]}}`); !errors.As(err, &ve) ||
		ve.Fields["parts.0.part"] != list.ReasonRequired || ve.Fields["parts.0.qty"] == "" || ve.Fields["parts.0.size"] != list.ReasonInvalid {
		t.Errorf("a wrong row: %v", err)
	}
	if err := put(`{"values":{"code":"S3","parts":[{"part":"a"},{"part":"b"},{"part":"c"},{"part":"d"}]}}`); !errors.As(err, &ve) || ve.Fields["parts"] == "" {
		t.Errorf("four rows: %v", err)
	}
	for search, want := range map[string]int{"bolt": 1, "nut": 1, "screw": 0} {
		if res, err := en.Query(ctx, l, list.Query{Search: search}); err != nil || len(res.Rows) != want {
			t.Errorf("search %q: %d rows, %v", search, len(res.Rows), err)
		}
	}
	res, err := en.Query(ctx, l, list.Query{Filter: node(t, `{"field":"parts","op":"like","value":"n*"}`)})
	if err != nil || len(res.Rows) != 1 {
		t.Errorf("filter: %v, %v", res, err)
	}
}
