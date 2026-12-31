package yawmstest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func init() {
	register("store.upgradeCompany", tbAction(storeUpgradeCompany))
	register("store.upgradeItem", tbAction(storeUpgradeItem))
	register("store.upgradeSelector", tbAction(storeUpgradeSelector))
	register("store.upgradeHUType", tbAction(storeUpgradeHUType))
	register("store.upgradeWorkflowRun", tbAction(storeUpgradeWorkflowRun))
	register("store.upgradeWorkflowFamily", tbAction(storeUpgradeWorkflowFamily))
	register("store.upgradeLocationDefinition", tbAction(storeUpgradeLocationDefinition))
	register("store.upgradeLocationRanking", tbAction(storeUpgradeLocationRanking))
	register("store.roleUpgradeV3", tbAction(storeRoleUpgradeV3))
}

// Moved from internal/store/company_upgrade_test.go.

// TestUpgradeCompany: a company of v1 (no address, no currency) and one of
// v2 (no currency) get what they lack, each with a history entry; a company
// that has a currency keeps it, and running it again changes nothing.
func storeUpgradeCompany(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	at := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	// As v1 and v2 wrote them, bypassing the validator, which refuses them.
	if err := db.RunCommand(ctx, bson.D{e("collMod", store.CollCompany), e("validationLevel", "off")}).Err(); err != nil {
		t.Fatal(err)
	}
	addr := bson.D{e("countryCode", "DE"), e("street", "Hauptstr."), e("locality", "Berlin")}
	if _, err := db.Collection(store.CollCompany).InsertMany(ctx, []any{
		bson.D{e("code", "V1"), e("name", "V1"), e("own", false), e("active", true), e("createdAt", at), e("updatedAt", at), e("version", int64(1))},
		bson.D{e("code", "V2"), e("name", "V2"), e("own", false), e("address", addr), e("active", true), e("createdAt", at), e("updatedAt", at), e("version", int64(1))},
		bson.D{e("code", "CH"), e("name", "CH"), e("own", false), e("address", addr), e("currency", "CHF"), e("active", true),
			e("createdAt", at), e("updatedAt", at), e("version", int64(1))},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.RunCommand(ctx, bson.D{e("collMod", store.CollCompany), e("validationLevel", "strict")}).Err(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := upgradeCompany(ctx, s, 1); err != nil {
			t.Fatal(err)
		}
	}
	for code, want := range map[string]struct {
		currency, country string
		version           int64
	}{"V1": {"EUR", store.PlaceholderCountry, 2}, "V2": {"EUR", "DE", 2}, "CH": {"CHF", "DE", 1}} {
		var d bson.D
		if err := db.Collection(store.CollCompany).FindOne(ctx, bson.D{e("code", code)}).Decode(&d); err != nil {
			t.Fatal(err)
		}
		a, _ := lookup(d, "address").(bson.D)
		if lookup(d, "currency") != want.currency || lookup(a, "countryCode") != want.country || versionOf(d) != want.version {
			t.Errorf("%s upgraded: %v", code, d)
		}
	}
	if n, err := db.Collection(store.HistoryOf(store.CollCompany)).CountDocuments(ctx, bson.D{e("op", "update")}); err != nil || n != 2 {
		t.Errorf("history entries: %d, %v", n, err)
	}
}

// TestUpgradeItem: items of v1 keep their first GTIN as the text of v2, the
// others become other IDs of type GTIN, an empty list goes; every item gets
// thisSideUp false (v3); each change has a history entry, and running it
// again changes nothing.
func storeUpgradeItem(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	at := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	// As v1 wrote them, bypassing the validator, which refuses them.
	if err := db.RunCommand(ctx, bson.D{e("collMod", store.CollItem), e("validationLevel", "off")}).Err(); err != nil {
		t.Fatal(err)
	}
	item := func(sku string, more ...bson.E) bson.D {
		d := bson.D{e("company", "OWN"), e("sku", sku), e("dataStatus", "new"), e("itemType", "UNKNOWN"),
			e("foldable", false), e("nestable", false), e("container", false),
			e("customs", bson.D{e("dualUse", false), e("dangerousGoods", false), e("excise", false), e("cbam", false), e("eudr", false)}),
			e("createdAt", at), e("updatedAt", at), e("version", int64(1))}
		return append(d, more...)
	}
	if _, err := db.Collection(store.CollItem).InsertMany(ctx, []any{
		item("ONE", e("gtin", bson.A{"4006381333931"})),
		item("TWO", e("gtin", bson.A{"4006381333931", "96385074"}), e("otherIds", bson.A{bson.D{e("type", "MPN"), e("value", "A-1")}})),
		item("NONE", e("gtin", bson.A{})),
		item("NEW", e("gtin", "12345")),
		item("UP", e("thisSideUp", true)),
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.RunCommand(ctx, bson.D{e("collMod", store.CollItem), e("validationLevel", "strict")}).Err(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := upgradeItem(ctx, s, 1); err != nil {
			t.Fatal(err)
		}
	}
	for sku, want := range map[string]struct {
		gtin    any
		ids     int
		version int64
	}{
		"ONE": {"4006381333931", 0, 2}, "TWO": {"4006381333931", 2, 2}, "NONE": {nil, 0, 2}, "NEW": {"12345", 0, 2}, "UP": {nil, 0, 1},
	} {
		var d struct {
			GTIN       any      `bson:"gtin"`
			OtherIDs   []bson.M `bson:"otherIds"`
			Version    int64    `bson:"version"`
			ThisSideUp *bool    `bson:"thisSideUp"`
		}
		if err := db.Collection(store.CollItem).FindOne(ctx, bson.D{e("sku", sku)}).Decode(&d); err != nil {
			t.Fatal(err)
		}
		if d.GTIN != want.gtin || len(d.OtherIDs) != want.ids || d.Version != want.version {
			t.Errorf("%s: %+v, want %+v", sku, d, want)
		}
		if d.ThisSideUp == nil || *d.ThisSideUp != (sku == "UP") {
			t.Errorf("%s: thisSideUp %v", sku, d.ThisSideUp)
		}
		if sku == "TWO" && (d.OtherIDs[1]["type"] != "GTIN" || d.OtherIDs[1]["value"] != "96385074") {
			t.Errorf("TWO: other IDs %v", d.OtherIDs)
		}
	}
	if n, err := db.Collection(store.CollItem+".history").CountDocuments(ctx, bson.D{e("changedBy", store.ActorDad)}); err != nil || n != 4 {
		t.Errorf("history entries: %d, %v", n, err)
	}
}

// TestUpgradeSelector: a selector as v1 wrote it gets usableOn and loses
// sorting and strategy; one of v2 gets the selector fields of its
// collections instead of them: those of YaWMS and the own ones, none of a
// collection without any. Both with a history entry; running it again
// changes nothing.
func storeUpgradeSelector(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	at := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	// As v1 and v2 wrote them, and a device with an own selector property;
	// bypassing the validators, which refuse them.
	for _, coll := range []string{store.CollSelector, store.CollCustom} {
		if err := db.RunCommand(ctx, bson.D{e("collMod", coll), e("validationLevel", "off")}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Collection(store.CollCustom).InsertOne(ctx, bson.D{e("collection", store.CollDevice), e("active", true), e("history", true),
		e("properties", bson.A{bson.D{e("name", "chargeSelector"), e("title", "Charge selector"), e("type", "selector"), e("active", true)}})}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Collection(store.CollSelector).InsertMany(ctx, []any{
		bson.D{e("code", "DEFAULT"), e("name", "Default"), e("type", "storeIn"),
			e("sorting", int64(0)), e("strategy", "FIFO"), e("createdAt", at), e("updatedAt", at), e("version", int64(1))},
		bson.D{e("code", "MANY"), e("name", "Many"), e("type", "storeIn"),
			e("collections", bson.A{store.CollItemType, store.CollWarehouse, store.CollDevice}), e("createdAt", at), e("updatedAt", at), e("version", int64(1))},
	}); err != nil {
		t.Fatal(err)
	}
	for _, coll := range []string{store.CollSelector, store.CollCustom} {
		if err := db.RunCommand(ctx, bson.D{e("collMod", coll), e("validationLevel", "strict")}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := upgradeSelector(ctx, s, 1); err != nil {
			t.Fatal(err)
		}
	}
	get := func(code string) bson.D {
		t.Helper()
		var d bson.D
		if err := db.Collection(store.CollSelector).FindOne(ctx, bson.D{e("code", code)}).Decode(&d); err != nil {
			t.Fatal(err)
		}
		if lookup(d, "collections") != nil || lookup(d, "sorting") != nil || lookup(d, "strategy") != nil || versionOf(d) != 2 {
			t.Errorf("%s upgraded: %v", code, d)
		}
		return d
	}
	if u, ok := lookup(get("DEFAULT"), "usableOn").(bson.A); !ok || len(u) != 0 {
		t.Errorf("DEFAULT usableOn = %v", u)
	}
	many := get("MANY")
	if got := fmt.Sprint(lookup(many, "usableOn")); got != "[mas.itemtype.storeInSelector mas.itemtype.replenishmentSelector mas.itemtype.outboundSelector base.device.ind_chargeSelector]" {
		t.Errorf("MANY usableOn = %s", got)
	}
	// Valid now: a change is accepted.
	if _, err := s.UpdateVersioned(ctx, store.CollSelector, lookup(many, "_id"), 2, bson.D{e("usableOn", bson.A{"mas.hut.storeInSelector"})}, store.ActorDad); err != nil {
		t.Fatal(err)
	}
}

// TestUpgradeHUType: from v2, a selector code becomes a list and the seeded
// types without one get theirs; from v3 only the name changes. Both store
// storeInSelector instead of huTypeSelector, drop its index, and change
// nothing when run again.
func storeUpgradeHUType(t *TB) {
	for _, tc := range []struct {
		from int
		docs map[string]any      // huTypeSelector by type code; nil: none
		want map[string][]string // storeInSelector afterwards; nil: none, unchanged
	}{
		{2, map[string]any{store.EURPalletCode: nil, store.PlasticBoxCode: nil, "BOX": "MINE", "OTHER": nil},
			map[string][]string{store.EURPalletCode: {store.PalletRackSelector}, store.PlasticBoxCode: {store.PickShelfSelector}, "BOX": {"MINE"}, "OTHER": nil}},
		{3, map[string]any{store.EURPalletCode: bson.A{"MINE", store.PalletRackSelector}, store.PlasticBoxCode: nil, "BOX": bson.A{}},
			map[string][]string{store.EURPalletCode: {"MINE", store.PalletRackSelector}, store.PlasticBoxCode: nil, "BOX": {}}},
	} {
		t.Run(fmt.Sprintf("from v%d", tc.from), func(t *TB) {
			ctx, db := testDB(t)
			defs := loadDefs(t)
			ensure(t, ctx, db, defs)
			s := store.New(db, defs)
			// As the version before wrote them; bypassing the validator, which refuses them.
			coll := db.Collection(store.CollHUType)
			if err := db.RunCommand(ctx, bson.D{e("collMod", store.CollHUType), e("validationLevel", "off")}).Err(); err != nil {
				t.Fatal(err)
			}
			at := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
			for code, sel := range tc.docs {
				d := slicesDeleteKey(eurPallet(), "storeInSelector")
				for i := range d {
					if d[i].Key == "code" {
						d[i].Value = code
					}
				}
				d = append(d, e("createdAt", at), e("updatedAt", at), e("version", int64(1)))
				if sel != nil {
					d = append(d, e("huTypeSelector", sel))
				}
				if _, err := coll.InsertOne(ctx, d); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := coll.Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{e("huTypeSelector", 1)},
				Options: options.Index().SetName("huTypeSelector")}); err != nil {
				t.Fatal(err)
			}
			if err := db.RunCommand(ctx, bson.D{e("collMod", store.CollHUType), e("validationLevel", "strict")}).Err(); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := upgradeHUType(ctx, s, tc.from); err != nil {
					t.Fatal(err)
				}
			}
			for code, want := range tc.want {
				var got bson.D
				if err := coll.FindOne(ctx, bson.D{e("code", code)}).Decode(&got); err != nil {
					t.Fatal(err)
				}
				sel, has := lookup(got, "storeInSelector").(bson.A)
				var codes []string
				for _, c := range sel {
					codes = append(codes, c.(string))
				}
				changed := tc.docs[code] != nil || want != nil
				if lookup(got, "huTypeSelector") != nil || has != (want != nil) || !slices.Equal(codes, want) || (versionOf(got) == 2) != changed {
					t.Errorf("%s: %v, want %v", code, got, want)
				}
			}
			specs, err := coll.Indexes().ListSpecifications(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, ix := range specs {
				if ix.Name == "huTypeSelector" {
					t.Error("index huTypeSelector is still there")
				}
			}
		})
	}
}

// TestUpgradeWorkflowRun: v3 takes the cancelled runs out of their objects'
// workflowRuns, with a history entry; other runs stay, an object that is
// gone is left alone, and running it again changes nothing.
func storeUpgradeWorkflowRun(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	at := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	// As v2 left them: valid documents, since Dad's upgrade runs with the
	// validators in place.
	a, b, gone := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	item := func(id bson.ObjectID, sku string, runs ...string) bson.D {
		return bson.D{e("_id", id), e("company", "OWN"), e("sku", sku), e("dataStatus", "new"), e("itemType", "UNKNOWN"),
			e("thisSideUp", false), e("foldable", false), e("nestable", false), e("container", false),
			e("customs", bson.D{e("dualUse", false), e("dangerousGoods", false), e("excise", false), e("cbam", false), e("eudr", false)}),
			e("workflowRuns", runs), e("createdAt", at), e("updatedAt", at), e("version", int64(1))}
	}
	run := func(code, status string, record bson.ObjectID) bson.D {
		return bson.D{e("_id", bson.NewObjectID()), e("code", code), e("workflow", store.MaintainItemWorkflow), e("trigger", "ITEM_CREATED"),
			e("event", store.EventCreate), e("list", store.CollItem), e("record", record), e("status", status),
			e("createdAt", at), e("updatedAt", at), e("version", int64(1))}
	}
	if _, err := db.Collection(store.CollItem).InsertMany(ctx, []any{item(a, "A", "1", "2", "3"), item(b, "B", "4")}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Collection(store.CollWorkflowRun).InsertMany(ctx, []any{
		run("1", store.RunCancelled, a), run("2", store.RunActive, a), run("3", store.RunCancelled, a), run("4", store.RunDone, b), run("5", store.RunCancelled, gone),
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := upgradeWorkflowRun(ctx, s, 2); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[bson.ObjectID]struct {
		runs    []string
		version int64
	}{a: {[]string{"2"}, 2}, b: {[]string{"4"}, 1}} {
		var d struct {
			Runs    []string `bson:"workflowRuns"`
			Version int64    `bson:"version"`
		}
		if err := db.Collection(store.CollItem).FindOne(ctx, bson.D{e("_id", id)}).Decode(&d); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(d.Runs, want.runs) || d.Version != want.version {
			t.Errorf("%v: %+v, want %+v", id, d, want)
		}
	}
	if n, err := db.Collection(store.CollItem+".history").CountDocuments(ctx, bson.D{e("changedBy", store.ActorDad)}); err != nil || n != 1 {
		t.Errorf("history entries: %d, %v", n, err)
	}
}

// storeUpgradeWorkflowFamily: v2 of base.workflowtrigger makes the property
// of a change trigger its one property (fields) and leaves the others; v4 of
// base.workflowstep creates Maintain item family, with its trigger and its
// steps. Running them again changes nothing.
func storeUpgradeWorkflowFamily(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	at := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	trigger := func(code, event, field string) bson.D {
		d := bson.D{e("_id", bson.NewObjectID()), e("code", code), e("workflow", "OLD"), e("list", store.CollItem), e("event", event)}
		if field != "" {
			d = append(d, e("field", field))
		}
		return append(d, e("onePerObject", true), e("active", true), e("createdAt", at), e("updatedAt", at), e("version", int64(1)))
	}
	// As v1 wrote them, before the validator of v2 was in place.
	if _, err := db.Collection(store.CollWorkflowTrigger).InsertMany(ctx, []any{trigger("OLD_CHANGED", store.EventChange, "abcClass"),
		trigger("OLD_CREATED", store.EventCreate, "")}, options.InsertMany().SetBypassDocumentValidation(true)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := upgradeWorkflowTrigger(ctx, s, 1); err != nil {
			t.Fatal(err)
		}
	}
	for code, want := range map[string]struct {
		fields  []string
		version int64
	}{"OLD_CHANGED": {[]string{"abcClass"}, 2}, "OLD_CREATED": {nil, 1}} {
		var d bson.D
		if err := db.Collection(store.CollWorkflowTrigger).FindOne(ctx, bson.D{e("code", code)}).Decode(&d); err != nil {
			t.Fatal(err)
		}
		r := list.EncodeRow(d)
		if _, has := r["field"]; has || !slices.Equal(rowCodes(r["fields"]), want.fields) || r["version"] != want.version {
			t.Errorf("%s upgraded: %v", code, r)
		}
	}

	for range 2 {
		if err := upgradeWorkflowStep(ctx, s, 3); err != nil {
			t.Fatal(err)
		}
	}
	var steps []struct {
		Code   string `bson:"code"`
		Type   string `bson:"type"`
		Parent string `bson:"parent"`
	}
	cur, err := db.Collection(store.CollWorkflowStep).Find(ctx, bson.D{e("workflow", store.MaintainFamilyWorkflow)}, options.Find().SetSort(bson.D{e("seq", 1)}))
	if err != nil {
		t.Fatal(err)
	}
	if err := cur.All(ctx, &steps); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, st := range steps {
		got = append(got, st.Code+"="+st.Type+"/"+st.Parent)
	}
	if want := []string{"FAMILY_APPROVE=approval/", "FAMILY_ITEMS=loop/", "FAMILY_COPY=copy/FAMILY_ITEMS", "FAMILY_HUTS=loop/FAMILY_ITEMS",
		"FAMILY_HUT_UPSERT=upsert/FAMILY_HUTS"}; !slices.Equal(got, want) {
		t.Errorf("steps = %v, want %v", got, want)
	}
	var tr struct {
		Fields  []string `bson:"fields"`
		QueueBy []string `bson:"queueBy"`
		Version int64    `bson:"version"`
	}
	if err := db.Collection(store.CollWorkflowTrigger).FindOne(ctx, bson.D{e("code", "FAMILY_CHANGED")}).Decode(&tr); err != nil ||
		!slices.Contains(tr.Fields, "grossWeightMg") || !slices.Equal(tr.QueueBy, []string{"company", "family"}) || tr.Version != 1 {
		t.Errorf("FAMILY_CHANGED = %+v, %v", tr, err)
	}
	if n, err := db.Collection(store.CollWorkflow).CountDocuments(ctx, bson.D{e("code", store.MaintainFamilyWorkflow)}); err != nil || n != 1 {
		t.Errorf("Maintain item family: %d, %v", n, err)
	}
}

// TestRoleUpgradeV3 (MongoDB): permissions in another format than
// <menu point>:<right> are removed, through a versioned update; valid ones
// and roles without invalid ones stay untouched.
func storeRoleUpgradeV3(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)

	now := time.Now().UTC().Truncate(time.Millisecond)
	role := func(code string, perms ...any) bson.D {
		return bson.D{e("_id", bson.NewObjectID()), e("code", code), e("name", code), e("permissions", bson.A(perms)),
			e("allowedDeviceTypes", bson.A{}), e("createdAt", now), e("updatedAt", now), e("version", int64(1))}
	}
	legacy := role("LEGACY", "inventory.read", "base.user:read", "inventory.*", "*:history")
	clean := role("CLEAN", "*")
	if _, err := db.Collection(store.CollRole).InsertMany(ctx, []any{legacy, clean}); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(ctx, db, store.CollRole, 2, "test"); err != nil {
		t.Fatal(err)
	}

	ensure(t, ctx, db, defs)
	ensure(t, ctx, db, defs) // idempotent

	for _, c := range []struct {
		doc     bson.D
		perms   string
		version int64
	}{{legacy, "[base.user:read *:history]", 2}, {clean, "[*]", 1}} {
		code := lookup(c.doc, "code").(string)
		perms, err := store.RolePermissions(ctx, db, code)
		if err != nil {
			t.Fatal(err)
		}
		var got bson.M
		if err := db.Collection(store.CollRole).FindOne(ctx, bson.D{e("code", code)}).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(perms) != c.perms || got["version"] != c.version {
			t.Errorf("%s: permissions %v version %v, want %s version %d", code, perms, got["version"], c.perms, c.version)
		}
	}
	var ops []string
	for _, h := range historyOf(t, ctx, db, store.CollRole, lookup(legacy, "_id")) {
		ops = append(ops, fmt.Sprintf("%v:%v:%v", h["version"], h["op"], h["changedBy"]))
	}
	if got := strings.Join(ops, " "); got != "1:baseline:system:dad 2:update:system:dad" {
		t.Errorf("history: %s", got)
	}

	// The validator now refuses the old format.
	if _, err := store.New(db, defs).InsertVersioned(ctx, store.CollRole, bson.D{e("code", "NEW"), e("name", "New"),
		e("permissions", bson.A{"inventory.read"}), e("allowedDeviceTypes", bson.A{})}, "test"); err == nil {
		t.Error("old-format permission accepted")
	}
	if _, err := store.RolePermissions(ctx, db, "NOPE"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown role: %v", err)
	}
}

// storeUpgradeLocationDefinition: v2 makes the trigger LOCDEF_CHANGED of
// MAINTAIN_LOCATIONS watch the derived dimensions too, once.
func storeUpgradeLocationDefinition(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	coll := db.Collection(store.CollWorkflowTrigger)
	filter := bson.D{e("code", "LOCDEF_CHANGED")}
	var before struct {
		Fields  []string `bson:"fields"`
		Version int64    `bson:"version"`
	}
	if err := coll.FindOne(ctx, filter).Decode(&before); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(before.Fields, "derivedDimensions") {
		t.Errorf("seeded fields %v: without derivedDimensions", before.Fields)
	}
	old := slices.DeleteFunc(slices.Clone(before.Fields), func(f string) bool { return f == "derivedDimensions" })
	if _, err := coll.UpdateOne(ctx, filter, bson.D{e("$set", bson.D{e("fields", old)})}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := runUpgrade(ctx, s, store.CollLocationDefinition, 1); err != nil {
			t.Fatal(err)
		}
	}
	var after struct {
		Fields  []string `bson:"fields"`
		Version int64    `bson:"version"`
	}
	if err := coll.FindOne(ctx, filter).Decode(&after); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(after.Fields, append(old, "derivedDimensions")) || after.Version != before.Version+1 {
		t.Errorf("upgraded: fields %v, version %d (was %d)", after.Fields, after.Version, before.Version)
	}
}

// storeUpgradeLocationRanking: v3 gives each ranking the warehouse of its
// definition, once.
func storeUpgradeLocationRanking(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	at := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	std := bson.D{e("createdAt", at), e("updatedAt", at), e("version", int64(1))}
	// As v2 wrote them: without a warehouse.
	if _, err := db.Collection(store.CollLocationDefinition).InsertOne(ctx, append(bson.D{e("code", "WH1-OLD"), e("warehouse", "WH1")}, std...),
		options.InsertOne().SetBypassDocumentValidation(true)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Collection(store.CollLocationRanking).InsertOne(ctx, append(bson.D{e("definition", "WH1-OLD"), e("rankingType", "pick"),
		e("method", "sorting"), e("active", true)}, std...), options.InsertOne().SetBypassDocumentValidation(true)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := runUpgrade(ctx, s, store.CollLocationRanking, 2); err != nil {
			t.Fatal(err)
		}
	}
	var got struct {
		Warehouse string `bson:"warehouse"`
		Version   int64  `bson:"version"`
	}
	if err := db.Collection(store.CollLocationRanking).FindOne(ctx, bson.D{e("definition", "WH1-OLD")}).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.Warehouse != "WH1" || got.Version != 2 {
		t.Errorf("upgraded: warehouse %q, version %d", got.Warehouse, got.Version)
	}
}
