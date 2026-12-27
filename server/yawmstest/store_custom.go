package yawmstest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"

	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func init() {
	register("store.saveCustom", tbAction(storeSaveCustom))
	register("store.historyOff", tbAction(storeHistoryOff))
	register("store.customNotApplied", tbAction(storeCustomNotApplied))
	register("store.collectionRights", tbAction(storeCollectionRights))
	register("store.saveTableProperty", tbAction(storeSaveTableProperty))
	register("store.upgradeCustom", tbAction(storeUpgradeCustom))
}

// Moved from internal/store/custom_test.go.

// TestUpgradeCustom (MongoDB): base.collection v2 gives the individual
// collections from before their name as a property, required as it was;
// until then LoadCustom adds it, so that their validator keeps the name.
func storeUpgradeCustom(t *TB) {
	t.Parallel()
	ctx, db := testDB(t)
	files := loadDefs(t)
	ensure(t, ctx, db, files)
	s := store.New(db, files)
	old := store.CustomCollection{Collection: "ind.Old", Title: "Old", Icon: "x", Active: true, History: true, Properties: []store.Property{}, Statuses: []store.StatusExtension{}}
	fields, err := customFields(old)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertVersioned(ctx, store.CollCustom, fields, "user:admin"); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(ctx, db, store.CollCustom, 1, "test"); err != nil {
		t.Fatal(err)
	}
	docs, err := store.LoadCustom(ctx, db)
	if err != nil || len(docs) != 1 || len(docs[0].Properties) != 1 || !reflect.DeepEqual(docs[0].Properties[0], formerName()) {
		t.Fatalf("before the upgrade: %+v, %v", docs, err)
	}
	log := slog.New(slog.DiscardHandler)
	for range 2 {
		if _, err := store.EnsureEffectiveSchema(ctx, db, files, "dad", log); err != nil {
			t.Fatal(err)
		}
	}
	docs, err = store.LoadCustom(ctx, db)
	if err != nil || len(docs) != 1 || len(docs[0].Properties) != 1 || !reflect.DeepEqual(docs[0].Properties[0], formerName()) || docs[0].Version != 2 {
		t.Fatalf("after the upgrade: %+v, %v", docs, err)
	}
	if _, err := store.New(db, store.Customize(files, docs)).InsertVersioned(ctx, "ind.Old", bson.D{e("code", "A"), e("name", "A")}, "user:anna"); err != nil {
		t.Errorf("a record with a name: %v", err)
	}
	// Removed after the upgrade, it stays removed.
	docs[0].Properties = []store.Property{}
	if _, err := store.NewLive(db, files).SaveCustom(ctx, docs[0], nil, "user:admin", "test", log); err == nil {
		t.Error("the name was removed although a record has one")
	}
}

// TestSaveCustom (MongoDB): a definition is applied at once, is seen by
// others, survives Dad's next start unchanged, and cannot break records.
func storeSaveCustom(t *TB) {
	t.Parallel()
	ctx, db, live, save := customDB(t)
	log := slog.New(slog.DiscardHandler)
	p, err := save(pallet())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := save(deviceExtras()); err != nil {
		t.Fatal(err)
	}
	_, err = save(pallet())
	wantIssue(t, err, "collection", store.IssueDuplicate, 0)

	// Applied: Dad finds nothing to do, and changes nothing.
	defs, err := store.EffectiveDefinitions(ctx, db, live.Files())
	if err != nil {
		t.Fatal(err)
	}
	if rep, err := store.CheckSchema(ctx, db, defs); err != nil || !rep.UpToDate() {
		t.Fatalf("after saving: %+v, %v", rep, err)
	}
	if _, err := store.EnsureEffectiveSchema(ctx, db, live.Files(), "dad", log); err != nil {
		t.Fatal(err)
	}
	var rec bson.M
	if err := db.Collection(store.CollSchema).FindOne(ctx, bson.D{e("_id", "ind.pallet")}).Decode(&rec); err != nil || rec["appliedBy"] != "test" {
		t.Errorf("record of ind.pallet = %v, %v", rec, err)
	}

	d, err := live.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := live.Current(ctx); again != d {
		t.Error("nothing changed, but Current returned new definitions")
	}
	s := d.Store
	insert := func(coll string, doc bson.D) any {
		t.Helper()
		id, err := s.InsertVersioned(ctx, coll, doc, "user:anna")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id := insert("ind.pallet", bson.D{e("code", "P1"), e("name", "One"), e("label", "abcdefgh"), e("layers", int64(12)), e("size", "half"), e("state", "new"), e("price", int64(5))})
	if _, err := s.InsertVersioned(ctx, "ind.pallet", bson.D{e("code", "P2"), e("name", "Two"), e("layers", int64(99)), e("state", "new")}, "user:anna"); err == nil {
		t.Error("the validator accepted 99 layers")
	}
	var se *store.StatusError
	if _, err := s.UpdateVersioned(ctx, "ind.pallet", id, 1, bson.D{e("state", "sent")}, "user:anna"); !errors.As(err, &se) {
		t.Errorf("new to sent: %v", err)
	}

	// Narrower than the records: refused, with their number.
	change := func(edit func(*store.CustomCollection)) error {
		t.Helper()
		c := p
		c.Properties = slices.Clone(p.Properties)
		edit(&c)
		saved, err := save(c)
		if err == nil {
			p = saved
		}
		return err
	}
	wantIssue(t, change(func(c *store.CustomCollection) { c.Properties[0].MaxLength = 5 }), "properties.0", store.IssueViolated, 1)
	wantIssue(t, change(func(c *store.CustomCollection) { c.Properties[2].Max = "10" }), "properties.2", store.IssueViolated, 1)
	wantIssue(t, change(func(c *store.CustomCollection) { c.Properties[8].Options = c.Properties[8].Options[:1] }), "properties.8", store.IssueViolated, 1)
	wantIssue(t, change(func(c *store.CustomCollection) { c.Properties[4].Currency = "USD" }), "properties.4.currency", store.IssueInUse, 1)
	wantIssue(t, change(func(c *store.CustomCollection) { c.Properties = c.Properties[1:] }), "removed.label", store.IssueInUse, 1)
	// Wider, removing what no record uses, and deactivating are fine.
	if err := change(func(c *store.CustomCollection) {
		c.Properties[0].MaxLength, c.Properties[2].Max, c.Properties[8].Active = 200, "100", false
		c.Properties = slices.Delete(c.Properties, 10, 11) // device
	}); err != nil {
		t.Fatal(err)
	}
	specs, err := db.Collection("ind.pallet").Indexes().ListSpecifications(ctx)
	if err != nil || slices.ContainsFunc(specs, func(x mongo.IndexSpecification) bool { return x.Name == "ref_device" }) {
		t.Errorf("the index of the removed reference is still there: %v", err)
	}
	stale := p
	stale.Version--
	if _, err := save(stale); !errors.Is(err, store.ErrVersionConflict) {
		t.Errorf("stale save: %v", err)
	}
	// The other process sees the change.
	if d2, err := live.Current(ctx); err != nil || d2 == d {
		t.Errorf("Current did not notice the change: %v", err)
	}

	// Own values of a system status cannot go while a device has them.
	d, _ = live.Current(ctx)
	dev, err := d.Store.InsertVersioned(ctx, store.CollDevice, bson.D{e("code", "FL-1"), e("name", "F"), e("deviceType", "FORKLIFT"), e("status", store.DeviceParked)}, "user:anna")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Store.UpdateVersioned(ctx, store.CollDevice, dev, 1, bson.D{e("status", "reserved")}, "user:anna"); err != nil {
		t.Errorf("parked to reserved: %v", err)
	}
	extras := d.Custom[slices.IndexFunc(d.Custom, func(c store.CustomCollection) bool { return c.Collection == store.CollDevice })]
	extras.Statuses = []store.StatusExtension{}
	_, err = save(extras)
	wantIssue(t, err, "statuses.status", store.IssueViolated, 1)

	// History of the definition itself.
	if h := historyOf(t, ctx, db, store.CollCustom, p.ID); len(h) != 2 || h[1]["changedBy"] != "user:admin" {
		t.Errorf("history of the definition: %v", h)
	}
}

// TestHistoryOff (MongoDB): without history nothing is recorded, but nobody
// overwrites another's change; switched on again, past states are right.
func storeHistoryOff(t *TB) {
	t.Parallel()
	ctx, db, live, save := customDB(t)
	c, err := save(store.CustomCollection{Collection: "ind.thing", Title: "Things", Active: true, History: false, Properties: []store.Property{store.NameProperty()}})
	if err != nil {
		t.Fatal(err)
	}
	storeOf := func() *store.Store {
		t.Helper()
		d, err := live.Current(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return d.Store
	}
	insert := func(code string) any {
		t.Helper()
		id, err := storeOf().InsertVersioned(ctx, "ind.thing", bson.D{e("code", code), e("name", code)}, "user:anna")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	rename := func(id any, version int64, name string) error {
		_, err := storeOf().UpdateVersioned(ctx, "ind.thing", id, version, bson.D{e("name", name)}, "user:anna")
		return err
	}
	a, b := insert("A"), insert("B")
	if err := rename(a, 1, "a2"); err != nil {
		t.Fatal(err)
	}
	if err := rename(a, 1, "a3"); !errors.Is(err, store.ErrVersionConflict) {
		t.Errorf("version conflict without history: %v", err)
	}
	if n, _ := db.Collection("ind.thing.history").CountDocuments(ctx, bson.D{}); n != 0 {
		t.Errorf("%d history entries without history", n)
	}

	set := func(on bool) {
		t.Helper()
		c.History = on
		if c, err = save(c); err != nil {
			t.Fatal(err)
		}
	}
	set(true)
	if h := historyOf(t, ctx, db, "ind.thing", a); len(h) != 1 || h[0]["op"] != "baseline" || h[0]["version"] != int64(2) {
		t.Errorf("baseline of A: %v", h)
	}
	if err := rename(a, 2, "a4"); err != nil {
		t.Fatal(err)
	}
	set(false)
	if err := rename(a, 3, "a5"); err != nil {
		t.Fatal(err)
	}
	if err := storeOf().DeleteVersioned(ctx, "ind.thing", b, 1, "user:anna"); err != nil {
		t.Fatal(err)
	}
	set(true)
	var ops []string
	for _, id := range []any{a, b} {
		for _, h := range historyOf(t, ctx, db, "ind.thing", id) {
			ops = append(ops, fmt.Sprintf("%v%v", h["op"], h["version"]))
		}
	}
	if got := strings.Join(ops, " "); got != "baseline2 update3 baseline4 baseline1 delete2" {
		t.Errorf("history = %s", got)
	}
	set(true) // unchanged: nothing is added
	if n, _ := db.Collection("ind.thing.history").CountDocuments(ctx, bson.D{}); n != 5 {
		t.Errorf("%d history entries, want 5", n)
	}
}

// TestCustomNotApplied (MongoDB): Dad applies a definition that was saved
// but not applied, and until then the system can run.
func storeCustomNotApplied(t *TB) {
	t.Parallel()
	ctx, db, live, _ := customDB(t)
	for _, c := range []store.CustomCollection{pallet(), deviceExtras()} {
		fields, err := c.Document()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.New(db, live.Files()).InsertVersioned(ctx, store.CollCustom, fields, "user:admin"); err != nil {
			t.Fatal(err)
		}
	}
	defs, err := store.EffectiveDefinitions(ctx, db, live.Files())
	if err != nil {
		t.Fatal(err)
	}
	if rep, err := store.CheckSchema(ctx, db, defs); err != nil || rep.UpToDate() || !rep.Usable() {
		t.Fatalf("not applied: up to date %v, usable %v, %v", rep.UpToDate(), rep.Usable(), err)
	}
	var log bytes.Buffer
	if _, err := store.EnsureEffectiveSchema(ctx, db, live.Files(), "dad", slog.New(slog.NewTextHandler(&log, nil))); err != nil {
		t.Fatal(err)
	}
	if rep, err := store.CheckSchema(ctx, db, defs); err != nil || !rep.UpToDate() {
		t.Errorf("after Dad: %+v, %v", rep, err)
	}
	if strings.Contains(log.String(), "changed outside") {
		t.Errorf("a customized validator is reported as drift:\n%s", log.String())
	}
}

// TestCollectionRights (MongoDB): the rights of a collection, per role.
func storeCollectionRights(t *TB) {
	t.Parallel()
	ctx, db, live, _ := customDB(t)
	s := store.New(db, live.Files())
	for code, perms := range map[string]bson.A{"ADMIN": {"*"}, "CLERK": {"ind.*:read", "ind.pallet:write", "base.device:read"}, "PICK": {}} {
		if _, err := s.InsertVersioned(ctx, store.CollRole, bson.D{e("code", code), e("name", code), e("permissions", perms), e("allowedDeviceTypes", bson.A{})}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	show := func() string {
		t.Helper()
		rs, err := s.CollectionRights(ctx, "ind.pallet")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rs {
			out = append(out, fmt.Sprintf("%s v%d %v %d", r.Role, r.Version, r.Rights, len(r.Inherited)))
		}
		return strings.Join(out, "; ")
	}
	if got := show(); got != "ADMIN v1 [] 6; CLERK v1 [read write] 1; PICK v1 [] 0" {
		t.Error(got)
	}
	if err := s.SetCollectionRights(ctx, "ind.pallet", []store.RoleRights{{Role: "CLERK", Version: 1}, {Role: "PICK", Version: 1, Rights: []string{"delete", "read"}}, {Role: "ADMIN", Version: 1}}, "user:admin"); err != nil {
		t.Fatal(err)
	}
	if got := show(); got != "ADMIN v1 [] 6; CLERK v2 [] 1; PICK v2 [read delete] 0" {
		t.Error(got)
	}
	// All or none.
	err := s.SetCollectionRights(ctx, "ind.pallet", []store.RoleRights{{Role: "CLERK", Version: 2, Rights: []string{"write"}}, {Role: "PICK", Version: 1}}, "user:admin")
	if !errors.Is(err, store.ErrVersionConflict) || !strings.Contains(show(), "CLERK v2 []") {
		t.Errorf("conflict: %v; %s", err, show())
	}
	if err := s.SetCollectionRights(ctx, "ind.pallet", []store.RoleRights{{Role: "PICK", Version: 2, Rights: []string{"write.password"}}}, "user:admin"); !errors.Is(err, store.ErrInvalidRight) {
		t.Errorf("invalid right: %v", err)
	}
	if p, err := store.RolePermissions(ctx, db, "CLERK"); err != nil || !slices.Equal(p, []string{"ind.*:read", "base.device:read"}) {
		t.Errorf("CLERK = %v, %v", p, err)
	}
}

// TestSaveTableProperty (MongoDB): the validator checks the rows; a column
// cannot be removed or narrowed while records are in the way.
func storeSaveTableProperty(t *TB) {
	t.Parallel()
	ctx, _, live, save := customDB(t)
	p, err := save(crates())
	if err != nil {
		t.Fatal(err)
	}
	d, err := live.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	row := func(kv ...any) bson.D {
		out := bson.D{}
		for i := 0; i < len(kv); i += 2 {
			out = append(out, e(kv[i].(string), kv[i+1]))
		}
		return out
	}
	if _, err := d.Store.InsertVersioned(ctx, "ind.crates", bson.D{e("code", "P1"), e("crates", bson.A{
		row("label", "A", "weight", bson.D{}, "packed", "2026-12-01"),
	})}, "user:anna"); err == nil {
		t.Error("the validator accepted an object as weight")
	}
	if _, err := d.Store.InsertVersioned(ctx, "ind.crates", bson.D{e("code", "P1"), e("crates", bson.A{row("label", "A", "colour", "red")})}, "user:anna"); err == nil {
		t.Error("the validator accepted an unknown column")
	}
	dec, _ := bson.ParseDecimal128("12.25")
	if _, err := d.Store.InsertVersioned(ctx, "ind.crates", bson.D{e("code", "P1"), e("crates", bson.A{
		row("label", "A", "weight", dec, "packed", "2026-12-01", "size", "l"),
		row("label", "B", "fragile", true),
	})}, "user:anna"); err != nil {
		t.Fatal(err)
	}

	change := func(edit func(cols *[]store.Property, p *store.Property)) error {
		t.Helper()
		c := p
		c.Properties = slices.Clone(p.Properties)
		c.Properties[1].Columns = slices.Clone(p.Properties[1].Columns)
		edit(&c.Properties[1].Columns, &c.Properties[1])
		saved, err := save(c)
		if err == nil {
			p = saved
		}
		return err
	}
	wantIssue(t, change(func(cols *[]store.Property, _ *store.Property) { *cols = slices.Delete(*cols, 2, 3) }), "properties.1.columns.removed.packed", store.IssueInUse, 1)
	wantIssue(t, change(func(cols *[]store.Property, _ *store.Property) { (*cols)[1].Decimals = ptr(1) }), "properties.1.columns.1.decimals", store.IssueViolated, 1)
	wantIssue(t, change(func(cols *[]store.Property, _ *store.Property) { (*cols)[2].Max = "2026-11-30" }), "properties.1.columns.2", store.IssueViolated, 1)
	wantIssue(t, change(func(cols *[]store.Property, _ *store.Property) { (*cols)[4].Options = (*cols)[4].Options[:1] }), "properties.1", store.IssueViolated, 1)
	wantIssue(t, change(func(cols *[]store.Property, _ *store.Property) { (*cols)[0].MinLength = 2 }), "properties.1", store.IssueViolated, 1)
	wantIssue(t, change(func(_ *[]store.Property, p *store.Property) { p.MaxRows = 1 }), "properties.1", store.IssueViolated, 1)
	// A new column, more rows and wider limits are fine; then the new one, unused, can go.
	if err := change(func(cols *[]store.Property, p *store.Property) {
		*cols = append(*cols, store.Property{Name: "note", Title: "Note", Type: store.PropText})
		p.MaxRows, (*cols)[0].MaxLength = 10, 20
	}); err != nil {
		t.Fatal(err)
	}
	if err := change(func(cols *[]store.Property, _ *store.Property) { *cols = (*cols)[:5] }); err != nil {
		t.Fatal(err)
	}
	if cols := p.Properties[1].Columns; len(cols) != 5 || cols[4].Name != "size" || cols[0].MaxLength != 20 || p.Properties[1].MaxRows != 10 {
		t.Errorf("saved: %+v", p.Properties[1])
	}
}

// customDB is a database with the schema and a Live on it.
func customDB(t *TB) (context.Context, *mongo.Database, *store.Live, func(store.CustomCollection) (store.CustomCollection, error)) {
	ctx, db := testDB(t)
	files := loadDefs(t)
	ensure(t, ctx, db, files)
	live := store.NewLive(db, files)
	return ctx, db, live, func(c store.CustomCollection) (store.CustomCollection, error) {
		return live.SaveCustom(ctx, c, nil, "user:admin", "test", slog.New(slog.DiscardHandler))
	}
}
