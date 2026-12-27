package yawmstest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func init() {
	register("store.versionedLifecycle", tbAction(storeVersionedLifecycle))
	register("store.historyBaseline", tbAction(storeHistoryBaseline))
	register("store.historyWithoutValidator", tbAction(storeHistoryWithoutValidator))
	register("store.companyWarehouseAccess", tbAction(storeCompanyWarehouseAccess))
	register("store.addressUpgradeV2", tbAction(storeAddressUpgradeV2))
	register("store.purgeDatabase", tbAction(storePurgeDatabase))
	register("store.userUpgradeV4", tbAction(storeUserUpgradeV4))
	register("store.renamedCollections", tbAction(storeRenamedCollections))
	register("store.bootstrapUpdates", tbAction(storeBootstrapUpdates))
	register("store.writeVersioned", tbAction(storeWriteVersioned))
}

// Moved from internal/store/versioned_integration_test.go.

func storeVersionedLifecycle(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)

	// Bootstrap creates everything once, each with a "create" history entry.
	res, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"})
	if err != nil {
		t.Fatal(err)
	}
	// 17 single documents, the item types, the languages and the countries.
	count := func(coll string) int {
		n, err := db.Collection(coll).CountDocuments(ctx, bson.D{})
		if err != nil {
			t.Fatal(err)
		}
		return int(n)
	}
	if len(res.Created) != 17+len(store.SeedItemTypeList())+count(store.CollLanguage)+count(store.CollCountry) || !res.AdminHasInitialPassword {
		t.Fatalf("first bootstrap: %+v", res)
	}
	if res, err = store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"}); err != nil || len(res.Created) != 0 {
		t.Fatalf("second bootstrap must create nothing: %+v, %v", res, err)
	}

	// The user's history must not contain the password hash.
	var admin bson.M
	if err := db.Collection(store.CollUser).FindOne(ctx, bson.D{e("username", store.AdminUsername)}).Decode(&admin); err != nil {
		t.Fatal(err)
	}
	h := historyOf(t, ctx, db, store.CollUser, admin["_id"])
	if len(h) != 1 || h[0]["op"] != "create" || h[0]["changedBy"] != store.ActorDad {
		t.Fatalf("admin history: %v", h)
	}
	// driver v2 decodes nested documents as bson.D, even inside a bson.M
	if data := h[0]["data"].(bson.D); lookup(data, "passwordHash") != nil || lookup(data, "username") != store.AdminUsername {
		t.Errorf("history data: %v", data)
	}
	if r := h[0]["redacted"].(bson.A); len(r) != 1 || r[0] != "passwordHash" {
		t.Errorf("redacted = %v", r)
	}

	// Update with the right version: v1 → v2, history entry v2.
	var web bson.M
	if err := db.Collection(store.CollDeviceType).FindOne(ctx, bson.D{e("code", store.WebDeviceType)}).Decode(&web); err != nil {
		t.Fatal(err)
	}
	id := web["_id"]
	v, err := s.UpdateVersioned(ctx, store.CollDeviceType, id, 1, bson.D{e("name", "Web client")}, "user:test")
	if err != nil || v != 2 {
		t.Fatalf("update: v=%d err=%v", v, err)
	}

	// Stale version → conflict; unknown id → not found; managed field → rejected.
	if _, err := s.UpdateVersioned(ctx, store.CollDeviceType, id, 1, bson.D{e("name", "x")}, "user:test"); !errors.Is(err, store.ErrVersionConflict) {
		t.Errorf("stale update: want ErrVersionConflict, got %v", err)
	}
	if _, err := s.UpdateVersioned(ctx, store.CollDeviceType, bson.NewObjectID(), 1, bson.D{e("name", "x")}, "user:test"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown id: want ErrNotFound, got %v", err)
	}
	if _, err := s.UpdateVersioned(ctx, store.CollDeviceType, id, 2, bson.D{e("version", 9)}, "user:test"); err == nil {
		t.Error("updating a managed field must fail")
	}
	// Validator rejects the new state → nothing changes.
	if _, err := s.UpdateVersioned(ctx, store.CollDeviceType, id, 2, bson.D{e("name", "")}, "user:test"); err == nil {
		t.Error("invalid update must fail")
	}

	// Atomicity: if the history write fails, the update is rolled back.
	blocker := bson.D{e("docId", id), e("version", int64(3)), e("op", "update"), e("changedAt", time.Now()),
		e("changedBy", "test:blocker"), e("data", bson.D{})}
	if _, err := db.Collection(store.CollDeviceType+historySuffix).InsertOne(ctx, blocker); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateVersioned(ctx, store.CollDeviceType, id, 2, bson.D{e("name", "Never")}, "user:test"); err == nil {
		t.Fatal("update must fail when its history entry cannot be written")
	}
	var after bson.M
	_ = db.Collection(store.CollDeviceType).FindOne(ctx, bson.D{e("_id", id)}).Decode(&after)
	if after["name"] != "Web client" || versionOf(toD(after)) != 2 {
		t.Fatalf("update was not rolled back: %v", after)
	}
	if _, err := db.Collection(store.CollDeviceType+historySuffix).DeleteOne(ctx, bson.D{e("changedBy", "test:blocker")}); err != nil {
		t.Fatal(err)
	}

	// Delete: the document is gone, the history keeps its last state.
	if err := s.DeleteVersioned(ctx, store.CollDeviceType, id, 2, "user:test"); err != nil {
		t.Fatal(err)
	}
	if err := db.Collection(store.CollDeviceType).FindOne(ctx, bson.D{e("_id", id)}).Err(); !errors.Is(err, mongo.ErrNoDocuments) {
		t.Errorf("document still exists: %v", err)
	}
	h = historyOf(t, ctx, db, store.CollDeviceType, id)
	ops := ""
	for _, x := range h {
		ops += fmt.Sprintf("%v:%v ", x["version"], x["op"])
	}
	if ops != "1:create 2:update 3:delete " {
		t.Errorf("history = %s", ops)
	}

	// Not versioned → rejected.
	if _, err := s.InsertVersioned(ctx, store.CollSchema, bson.D{e("_id", "x")}, "user:test"); !errors.Is(err, store.ErrNotVersioned) {
		t.Errorf("want ErrNotVersioned, got %v", err)
	}

	// The schema is still up to date afterwards.
	rep, err := store.CheckSchema(ctx, db, defs)
	if err != nil || !rep.UpToDate() {
		t.Errorf("schema not up to date: %+v %v", rep, err)
	}
}

// TestHistoryBaseline: when history starts on a collection that already
// holds documents, each gets a "baseline" entry, exactly once.
func storeHistoryBaseline(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)

	now := time.Now().UTC().Truncate(time.Millisecond)
	legacy := bson.D{e("_id", bson.NewObjectID()), e("code", "FORKLIFT"), e("name", "Forklift"),
		e("maxWeightKg", 2500), e("active", true), e("createdAt", now), e("updatedAt", now), e("version", 4)}
	if _, err := db.Collection(store.CollDeviceType).InsertOne(ctx, legacy); err != nil {
		t.Fatal(err)
	}

	ensure(t, ctx, db, defs)
	ensure(t, ctx, db, defs) // second run must not add anything

	h := historyOf(t, ctx, db, store.CollDeviceType, lookup(legacy, "_id"))
	if len(h) != 1 || h[0]["op"] != "baseline" || h[0]["version"] != int64(4) {
		t.Fatalf("baseline: %v", h)
	}
}

// TestHistoryWithoutValidator: history collections have no validator, and an
// existing one (history template v1) is removed by the upgrade. Old entries of
// any shape stay readable and new ones of any shape are accepted.
func storeHistoryWithoutValidator(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	name := store.CollDevice + historySuffix

	// State left by history template v1: a validator and version 1.
	old := bson.D{e("$jsonSchema", bson.D{e("bsonType", "object"), e("required", bson.A{"docId"})})}
	if err := db.CreateCollection(ctx, name, options.CreateCollection().SetValidator(old)); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(ctx, db, name, 1, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Collection(name).InsertOne(ctx, bson.D{e("docId", "a"), e("version", 1)}); err != nil {
		t.Fatal(err)
	}

	ensure(t, ctx, db, defs)

	specs, err := db.ListCollectionSpecifications(ctx, bson.D{})
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, s := range specs {
		if !strings.HasSuffix(s.Name, historySuffix) {
			continue
		}
		checked++
		if ok, _ := validatorMatches(s.Options, nil); !ok {
			t.Errorf("%s still has a validator: %s", s.Name, s.Options)
		}
	}
	if checked == 0 {
		t.Fatal("no history collections found")
	}
	if rep, err := store.CheckSchema(ctx, db, defs); err != nil || !rep.UpToDate() {
		t.Fatalf("schema not up to date after upgrade: %v %+v", err, rep)
	}
	// An entry in a shape the old validator rejected (no docId) is accepted now.
	if _, err := db.Collection(name).InsertOne(ctx, bson.D{e("legacyShape", true)}); err != nil {
		t.Errorf("insert into history without validator: %v", err)
	}
}

// TestCompanyWarehouseAccess: initial company and warehouse, the address
// type, and the users' warehouse/company access lists, as enforced by MongoDB.
func storeCompanyWarehouseAccess(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)

	res, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"base.company OWN", "base.warehouse WH1"} {
		if !slices.Contains(res.Created, want) {
			t.Errorf("Created = %v, missing %s", res.Created, want)
		}
	}
	if got := strings.Join(res.PlaceholderAddress, ","); got != "base.company OWN,base.warehouse WH1" {
		t.Errorf("PlaceholderAddress = %s", got)
	}
	var admin bson.M
	if err := db.Collection(store.CollUser).FindOne(ctx, bson.D{e("username", "admin")}).Decode(&admin); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(admin["warehouses"], admin["companies"]) != "[*] [*]" {
		t.Errorf("admin access = %v %v", admin["warehouses"], admin["companies"])
	}

	addr := func(extra ...bson.E) bson.D {
		a := bson.D{e("countryCode", "DE"), e("street", "Hafenstraße"), e("houseNumber", "6A"),
			e("postalCode", "20457"), e("locality", "Hamburg")}
		return append(a, extra...)
	}
	wh := func(code string, address bson.D) bson.D {
		return bson.D{e("code", code), e("name", code), e("address", address), e("timeZone", "Europe/Berlin"), e("active", true)}
	}
	point := func(lon, lat float64) bson.E {
		return e("location", bson.D{e("type", "Point"), e("coordinates", bson.A{lon, lat})})
	}
	cases := []struct {
		name string
		doc  bson.D
		ok   bool
	}{
		{"full address", wh("A1", addr(point(9.99, 53.55), e("addressLines", bson.A{"Gebäude 3"}))), true},
		{"address lines instead of street", wh("A2", bson.D{e("countryCode", "JP"), e("addressLines", bson.A{"1-2-3 Marunouchi"}), e("locality", "Tokyo")}), true},
		{"neither street nor address lines", wh("A3", bson.D{e("countryCode", "DE"), e("locality", "Hamburg")}), false},
		{"lowercase country code", wh("A4", append(addr()[1:], e("countryCode", "de"))), false},
		{"unknown address field", wh("A5", addr(e("zip", "20457"))), false},
		{"latitude out of range", wh("A6", addr(point(9.99, 100))), false},
		{"empty address lines", wh("A7", addr(e("addressLines", bson.A{}))), false},
		{"bad time zone", bson.D{e("code", "A8"), e("name", "A8"), e("address", addr()), e("timeZone", "Europe Berlin"), e("active", true)}, false},
		{"no address", bson.D{e("code", "A9"), e("name", "A9"), e("active", true)}, false},
		{"placeholder address", wh("A10", store.PlaceholderAddress()), true},
	}
	for _, c := range cases {
		_, err := s.InsertVersioned(ctx, store.CollWarehouse, c.doc, "test")
		if (err == nil) != c.ok {
			t.Errorf("%s: ok=%v, err=%v", c.name, c.ok, err)
		}
	}

	_, err = s.InsertVersioned(ctx, store.CollCompany, bson.D{e("code", "ACME"), e("name", "Acme"), e("own", true), e("address", addr()), e("currency", "EUR"), e("active", true)}, "test")
	if !mongo.IsDuplicateKeyError(err) {
		t.Errorf("second own company: want duplicate key error, got %v", err)
	}
	if _, err := s.InsertVersioned(ctx, store.CollCompany, bson.D{e("code", "NOADDR"), e("name", "x"), e("own", false), e("active", true)}, "test"); err == nil {
		t.Error("company without address must be rejected")
	}
	if _, err := s.InsertVersioned(ctx, store.CollCompany, bson.D{e("code", "ACME"), e("name", "Acme"), e("own", false),
		e("address", addr()), e("currency", "USD"), e("vatId", "DE123456789"), e("gln", "4012345000009"), e("active", true)}, "test"); err != nil {
		t.Errorf("3PL client: %v", err)
	}

	user := func(name string, warehouses, companies bson.A) bson.D {
		return bson.D{e("username", name), e("passwordHash", fakeHash), e("roles", bson.A{}),
			e("warehouses", warehouses), e("companies", companies), e("active", true)}
	}
	access := []struct {
		name       string
		warehouses bson.A
		ok         bool
	}{
		{"all", bson.A{"*"}, true},
		{"none", bson.A{}, true},
		{"list", bson.A{"WH1", "A1"}, true},
		{"all plus a code", bson.A{"*", "WH1"}, false},
		{"star twice", bson.A{"*", "*"}, false},
		{"lowercase code", bson.A{"wh1"}, false},
		{"duplicate code", bson.A{"WH1", "WH1"}, false},
	}
	for i, c := range access {
		_, err := s.InsertVersioned(ctx, store.CollUser, user(fmt.Sprintf("u%d", i), c.warehouses, bson.A{"*"}), "test")
		if (err == nil) != c.ok {
			t.Errorf("warehouses %s %v: ok=%v, err=%v", c.name, c.warehouses, c.ok, err)
		}
	}
	if _, err := s.InsertVersioned(ctx, store.CollUser, bson.D{e("username", "nolists"), e("passwordHash", fakeHash),
		e("roles", bson.A{}), e("active", true)}, "test"); err == nil {
		t.Error("user without warehouses/companies must be rejected")
	}

	// A real address on WH1 removes it from the warning (A10 still has the
	// placeholder); a second run creates nothing.
	var wh1 bson.D
	if err := db.Collection(store.CollWarehouse).FindOne(ctx, bson.D{e("code", "WH1")}).Decode(&wh1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateVersioned(ctx, store.CollWarehouse, lookup(wh1, "_id"), versionOf(wh1), bson.D{e("address", addr())}, "test"); err != nil {
		t.Fatal(err)
	}
	res, err = store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Created) != 0 || strings.Join(res.PlaceholderAddress, ",") != "base.company OWN,base.warehouse A10" {
		t.Errorf("second bootstrap: created %v, placeholder address %v", res.Created, res.PlaceholderAddress)
	}
}

// TestAddressUpgradeV2: companies and warehouses from v1 (address optional)
// without an address get the placeholder, through versioned updates.
func storeAddressUpgradeV2(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)

	now := time.Now().UTC().Truncate(time.Millisecond)
	ids := map[string]any{}
	for _, coll := range []string{store.CollCompany, store.CollWarehouse} {
		doc := bson.D{e("_id", bson.NewObjectID()), e("code", "OLD"), e("name", "Old"), e("active", true),
			e("createdAt", now), e("updatedAt", now), e("version", int64(1))}
		if coll == store.CollCompany {
			doc = append(doc, e("own", false))
		}
		if _, err := db.Collection(coll).InsertOne(ctx, doc); err != nil {
			t.Fatal(err)
		}
		if err := recordVersion(ctx, db, coll, 1, "test"); err != nil {
			t.Fatal(err)
		}
		ids[coll] = lookup(doc, "_id")
	}

	ensure(t, ctx, db, defs)

	for coll, id := range ids {
		var got bson.D
		if err := db.Collection(coll).FindOne(ctx, bson.D{e("_id", id)}).Decode(&got); err != nil {
			t.Fatal(err)
		}
		a, _ := lookup(got, "address").(bson.D)
		if lookup(a, "countryCode") != store.PlaceholderCountry || versionOf(got) != 2 {
			t.Errorf("%s: address %v, version %d", coll, a, versionOf(got))
		}
		var ops []string
		for _, h := range historyOf(t, ctx, db, coll, id) {
			ops = append(ops, fmt.Sprintf("%v:%v", h["version"], h["op"]))
		}
		if got := strings.Join(ops, " "); got != "1:baseline 2:update" {
			t.Errorf("%s history: %s", coll, got)
		}
	}
}

// TestPurgeDatabase: the purge guard.
func storePurgeDatabase(t *TB) {
	ctx, db := testDB(t)

	// empty database: nothing to do
	if purged, err := store.PurgeDatabase(ctx, db); err != nil || purged {
		t.Fatalf("empty: purged=%v err=%v", purged, err)
	}

	// collections but no base.config: refused
	if _, err := db.Collection("base.other").InsertOne(ctx, bson.D{e("x", 1)}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PurgeDatabase(ctx, db); !errors.Is(err, store.ErrPurgeNotAllowed) {
		t.Fatalf("no config: want ErrPurgeNotAllowed, got %v", err)
	}

	// purgeAllowed: false (the default of a new database): refused
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	if _, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PurgeDatabase(ctx, db); !errors.Is(err, store.ErrPurgeNotAllowed) {
		t.Fatalf("purgeAllowed false: want ErrPurgeNotAllowed, got %v", err)
	}
	if n, _ := db.ListCollectionNames(ctx, bson.D{}); len(n) == 0 {
		t.Fatal("refused purge deleted data")
	}

	// purgeAllowed: true: dropped
	if _, err := s.SetPurgeAllowed(ctx, true, "test"); err != nil {
		t.Fatal(err)
	}
	if purged, err := store.PurgeDatabase(ctx, db); err != nil || !purged {
		t.Fatalf("allowed: purged=%v err=%v", purged, err)
	}
	if n, _ := db.ListCollectionNames(ctx, bson.D{}); len(n) != 0 {
		t.Fatalf("collections left after purge: %v", n)
	}

	// re-created after a purge (as cmd/testreset does): purgeable again
	ensure(t, ctx, db, defs)
	if _, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms", PurgeAllowed: true}); err != nil {
		t.Fatal(err)
	}
	if c, err := store.LoadSystemConfig(ctx, db); err != nil || !c.PurgeAllowed {
		t.Fatalf("after re-create: %+v, %v", c, err)
	}
}

// TestUserUpgradeV4: users from before v4 get warehouses/companies (ADMIN:
// all, others: none) through versioned updates, after baseline history.
func storeUserUpgradeV4(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)

	now := time.Now().UTC().Truncate(time.Millisecond)
	legacy := func(name, role string) bson.D {
		return bson.D{e("_id", bson.NewObjectID()), e("username", name), e("passwordHash", fakeHash),
			e("roles", bson.A{role}), e("active", true), e("createdAt", now), e("updatedAt", now), e("version", int64(1))}
	}
	admin, clerk := legacy("boss", store.AdminRole), legacy("clerk", "CLERK")
	if _, err := db.Collection(store.CollUser).InsertMany(ctx, []any{admin, clerk}); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(ctx, db, store.CollUser, 3, "test"); err != nil {
		t.Fatal(err)
	}

	ensure(t, ctx, db, defs)
	ensure(t, ctx, db, defs) // idempotent

	for _, c := range []struct {
		doc  bson.D
		want string
	}{{admin, "[*] [*]"}, {clerk, "[] []"}} {
		var got bson.M
		if err := db.Collection(store.CollUser).FindOne(ctx, bson.D{e("_id", lookup(c.doc, "_id"))}).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if s := fmt.Sprint(got["warehouses"], got["companies"]); s != c.want || got["version"] != int64(2) {
			t.Errorf("%s: access %s version %v, want %s version 2", lookup(c.doc, "username"), s, got["version"], c.want)
		}
		var ops []string
		for _, h := range historyOf(t, ctx, db, store.CollUser, lookup(c.doc, "_id")) {
			ops = append(ops, fmt.Sprintf("%v:%v:%v", h["version"], h["op"], h["changedBy"]))
		}
		if got := strings.Join(ops, " "); got != "1:baseline:system:dad 2:update:system:dad" {
			t.Errorf("%s history: %s", lookup(c.doc, "username"), got)
		}
	}
}

// TestRenamedCollections: Dad renames a collection with a former name,
// together with its history and its record in base.schema, also when it was
// stopped halfway; nothing is lost and nothing changes.
func storeRenamedCollections(t *TB) {
	ctx, db := testDB(t)
	now := loadDefs(t)
	// The definitions as they were before: every renamed collection by its former name.
	before := slices.Clone(now)
	for i, d := range before {
		if d.FormerName != "" {
			before[i].Name, before[i].FormerName = d.FormerName, ""
			before[i].Upgrade = nil
			if d.HistoryOf != "" {
				before[i].HistoryOf = strings.TrimSuffix(d.FormerName, historySuffix)
			}
		}
	}
	ensure(t, ctx, db, before)
	old := store.New(db, before)
	rec := bson.NewObjectID()
	id, err := old.InsertVersioned(ctx, "base.comment", bson.D{
		e("list", "base.device"), e("record", rec), e("text", "kept"), e("author", "anna")}, "user:anna")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := store.CheckSchema(ctx, db, now)
	if err != nil || rep.UpToDate() || len(rep.TooNew()) > 0 {
		t.Fatalf("CheckSchema before: %v, %+v", err, rep)
	}
	// Stopped halfway: the views are renamed, their record is not.
	if err := db.Client().Database("admin").RunCommand(ctx, bson.D{
		e("renameCollection", db.Name()+".base.view"), e("to", db.Name()+"."+store.CollView)}).Err(); err != nil {
		t.Fatal(err)
	}

	for range 2 { // the second run finds nothing to do
		ensure(t, ctx, db, now)
		rep, err = store.CheckSchema(ctx, db, now)
		if err != nil || !rep.UpToDate() || len(rep.Warnings) > 0 {
			t.Fatalf("CheckSchema after: %v, %+v", err, rep)
		}
	}
	cs, _, err := store.New(db, now).Comments(ctx, store.RecordRef{List: "base.device", Collection: store.CollDevice, ID: rec})
	if err != nil || len(cs) != 1 || cs[0].ID != id || cs[0].Text != "kept" {
		t.Errorf("comments after the rename: %v, %+v", err, cs)
	}
	if h := historyOf(t, ctx, db, store.CollComment, id); len(h) != 1 || h[0]["op"] != "create" {
		t.Errorf("history after the rename: %v", h)
	}
	versions, err := schemaVersions(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	names, err := db.ListCollectionNames(ctx, bson.D{})
	if err != nil {
		t.Fatal(err)
	}
	for name, former := range store.FormerNames() {
		if versions[former] != 0 || versions[name] == 0 || slices.Contains(names, former) || !slices.Contains(names, name) {
			t.Errorf("%s → %s: records %d → %d, collections %v", former, name, versions[former], versions[name], names)
		}
	}
}

// TestBootstrapUpdates: an empty database has no initial data; Bootstrap
// (yawms dad -init) creates it, and on a second run gives changed seeded
// documents their seeded values back and recreates deleted ones, but keeps
// what the admin entered: the system configuration, the own company, the
// first warehouse and the admin's password.
func storeBootstrapUpdates(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)

	if st, err := store.CheckInitialData(ctx, s, "wms"); err != nil || st.Initialized {
		t.Fatalf("empty database: %+v, %v", st, err)
	}
	if _, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"}); err != nil {
		t.Fatal(err)
	}
	if st, err := store.CheckInitialData(ctx, s, "wms"); err != nil || !st.Initialized || !st.AdminHasInitialPassword {
		t.Fatalf("after bootstrap: %+v, %v", st, err)
	}

	change := func(coll string, filter, set bson.D, unset ...string) {
		t.Helper()
		var d bson.D
		if err := db.Collection(coll).FindOne(ctx, filter).Decode(&d); err != nil {
			t.Fatalf("%s %v: %v", coll, filter, err)
		}
		if _, err := s.UpdateVersionedUnset(ctx, coll, lookup(d, "_id"), versionOf(d), set, unset, "user:admin"); err != nil {
			t.Fatalf("change %s %v: %v", coll, filter, err)
		}
	}
	change(store.CollHUType, bson.D{e("code", store.EURPalletCode)}, bson.D{e("name", "Pallet"), e("outside.heightMm", int64(150)), e("owner", "Pool A")})
	change(store.CollRole, bson.D{e("code", store.AdminRole)}, bson.D{e("allowedDeviceTypes", bson.A{store.WebDeviceType, store.ForkliftDeviceType})})
	change(store.CollItemType, bson.D{e("code", "GOODS")}, bson.D{e("parent", "SUPPLIES")})
	change(store.CollItemType, bson.D{e("code", "DAIRY")}, bson.D{e("description", "Milk")}, "parent")
	change(store.CollUser, bson.D{e("username", store.AdminUsername)}, bson.D{e("passwordHash", fakeHash), e("mustChangePassword", false)})
	change(store.CollCompany, bson.D{e("own", true)}, bson.D{e("name", "Acme Logistics")})
	change(store.CollConfig, bson.D{e("_id", store.SystemConfigID)}, bson.D{e("passwordMinLength", int64(12))})
	if _, err := db.Collection(store.CollItemType).DeleteOne(ctx, bson.D{e("code", "GLASSWARE")}); err != nil {
		t.Fatal(err)
	}

	res, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(res.Updated)
	if got := strings.Join(res.Updated, ","); got != "base.role ADMIN,mas.hut EUR1,mas.itemtype DAIRY,mas.itemtype GOODS" {
		t.Errorf("Updated = %s", got)
	}
	if got := strings.Join(res.Created, ","); got != "mas.itemtype GLASSWARE" {
		t.Errorf("Created = %s", got)
	}
	if res.AdminHasInitialPassword {
		t.Error("the admin's own password must stay")
	}

	get := func(coll string, filter bson.D) bson.M {
		t.Helper()
		var m bson.M
		if err := db.Collection(coll).FindOne(ctx, filter).Decode(&m); err != nil {
			t.Fatalf("%s %v: %v", coll, filter, err)
		}
		return m
	}
	eur := get(store.CollHUType, bson.D{e("code", store.EURPalletCode)})
	if eur["name"] != "EUR pallet" || lookup(eur["outside"].(bson.D), "heightMm") != int64(144) || eur["owner"] != "Pool A" {
		t.Errorf("EUR1 = %v", eur)
	}
	if r := get(store.CollRole, bson.D{e("code", store.AdminRole)}); fmt.Sprint(r["allowedDeviceTypes"]) != "[WEB]" {
		t.Errorf("ADMIN = %v", r)
	}
	if it := get(store.CollItemType, bson.D{e("code", "GOODS")}); it["parent"] != nil {
		t.Errorf("GOODS = %v", it)
	}
	if it := get(store.CollItemType, bson.D{e("code", "DAIRY")}); it["parent"] != "FOOD" || it["description"] != "Dairy and eggs" {
		t.Errorf("DAIRY = %v", it)
	}
	if u := get(store.CollUser, bson.D{e("username", store.AdminUsername)}); u["passwordHash"] != fakeHash || u["mustChangePassword"] != false {
		t.Errorf("admin = %v", u)
	}
	if c := get(store.CollCompany, bson.D{e("own", true)}); c["name"] != "Acme Logistics" {
		t.Errorf("own company = %v", c)
	}
	if c := get(store.CollConfig, bson.D{e("_id", store.SystemConfigID)}); c["passwordMinLength"] != int64(12) {
		t.Errorf("system configuration = %v", c)
	}

	// Nothing left to do.
	if res, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"}); err != nil || len(res.Created)+len(res.Updated) != 0 {
		t.Errorf("third bootstrap: %+v, %v", res, err)
	}
}

// TestWriteVersioned: several writes in one transaction, all of them or
// none, each with its history entry at the same time.
func storeWriteVersioned(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	coll := store.CollDeviceType
	dt := func(code string) bson.D { return bson.D{e("code", code), e("name", code), e("active", true)} }
	count := func(filter bson.D) int64 {
		t.Helper()
		n, err := db.Collection(coll).CountDocuments(ctx, filter)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	// A failing write takes the others with it.
	err := s.WriteVersioned(ctx, []store.VersionedOp{
		{Coll: coll, Insert: dt("A")},
		{Coll: coll, ID: bson.NewObjectID(), Version: 1, Set: bson.D{e("name", "x")}},
	}, "user:test")
	if !errors.Is(err, store.ErrNotFound) || count(bson.D{e("code", "A")}) != 0 {
		t.Fatalf("failed write: %v", err)
	}
	if err := s.WriteVersioned(ctx, []store.VersionedOp{{Coll: coll, Insert: dt("A")}, {Coll: coll, Insert: dt("B")}}, "user:test"); err != nil {
		t.Fatal(err)
	}
	var a, b struct {
		ID bson.ObjectID `bson:"_id"`
	}
	if err := db.Collection(coll).FindOne(ctx, bson.D{e("code", "A")}).Decode(&a); err != nil {
		t.Fatal(err)
	}
	if err := db.Collection(coll).FindOne(ctx, bson.D{e("code", "B")}).Decode(&b); err != nil {
		t.Fatal(err)
	}
	err = s.WriteVersioned(ctx, []store.VersionedOp{
		{Coll: coll, ID: a.ID, Version: 1, Set: bson.D{e("name", "Alpha")}},
		{Coll: coll, ID: b.ID, Version: 2, Delete: true},
	}, "user:test")
	if !errors.Is(err, store.ErrVersionConflict) || count(bson.D{e("name", "Alpha")}) != 0 {
		t.Fatalf("stale delete: %v", err)
	}
	if err := s.WriteVersioned(ctx, []store.VersionedOp{
		{Coll: coll, ID: a.ID, Version: 1, Set: bson.D{e("name", "Alpha")}},
		{Coll: coll, ID: b.ID, Version: 1, Delete: true},
	}, "user:test"); err != nil {
		t.Fatal(err)
	}
	if count(bson.D{e("name", "Alpha"), e("version", int64(2))}) != 1 || count(bson.D{e("code", "B")}) != 0 {
		t.Error("not written")
	}
	var hist []struct {
		Op        string    `bson:"op"`
		ChangedAt time.Time `bson:"changedAt"`
	}
	cur, err := db.Collection(store.HistoryOf(coll)).Find(ctx, bson.D{e("docId", bson.D{e("$in", bson.A{a.ID, b.ID})}), e("op", bson.D{e("$ne", "create")})})
	if err != nil {
		t.Fatal(err)
	}
	if err := cur.All(ctx, &hist); err != nil {
		t.Fatal(err)
	}
	if len(hist) != 2 || !hist[0].ChangedAt.Equal(hist[1].ChangedAt) {
		t.Errorf("history = %+v", hist)
	}
	if err := s.WriteVersioned(ctx, nil, "user:test"); err != nil {
		t.Errorf("nothing: %v", err)
	}
}
