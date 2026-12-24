package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func ptr[T any](v T) *T { return &v }

func defOf(t *testing.T, defs []Collection, name string) Collection {
	t.Helper()
	i := slices.IndexFunc(defs, func(d Collection) bool { return d.Name == name })
	if i < 0 {
		t.Fatalf("no definition of %s", name)
	}
	return defs[i]
}

// pallet is an individual collection with a property of every type.
func pallet() CustomCollection {
	return CustomCollection{
		Collection: "ind.pallet", Title: "Pallets", Icon: "pallet", Active: true, History: true,
		Properties: []Property{
			{Name: "label", Title: "Label", Type: PropText, Active: true, MinLength: 2, MaxLength: 10},
			{Name: "remark", Title: "Remark", Type: PropLongText, Active: true},
			{Name: "layers", Title: "Layers", Type: PropInt, Active: true, Min: "0", Max: "20"},
			{Name: "weight", Title: "Weight", Type: PropNumber, Active: true, Min: "0", Max: "1500.5", Decimals: ptr(3), Unit: "kg"},
			{Name: "price", Title: "Price", Type: PropCurrency, Active: true, Currency: "eur"},
			{Name: "expiry", Title: "Expiry", Type: PropDate, Active: true, Min: "2020-01-01"},
			{Name: "packedAt", Title: "Packed at", Type: PropDateTime, Active: true},
			{Name: "fragile", Title: "Fragile", Type: PropBool, Active: true, Default: "true"},
			{Name: "size", Title: "Size", Type: PropChoice, Active: true, Options: []StatusValue{{Value: "eur", Title: "EUR"}, {Value: "half", Title: "Half"}}},
			{Name: "state", Title: "State", Type: PropStatus, Active: true,
				Options:     []StatusValue{{Value: "new", Title: "New"}, {Value: "packed", Title: "Packed"}, {Value: "sent", Title: "Sent"}},
				Initial:     []string{"new"},
				Transitions: []Transition{{From: "new", To: []string{"packed"}}, {From: "packed", To: []string{"sent", "new"}}}},
			{Name: "device", Title: "Device", Type: PropReference, Active: true, RefersTo: "base.device"},
			{Name: "url", Title: "Link", Type: PropLink, Active: true},
			NameProperty(),
		},
	}
}

// deviceExtras adds a property and the status "scrapped" to base.device.
func deviceExtras() CustomCollection {
	return CustomCollection{
		Collection: CollDevice,
		Properties: []Property{{Name: "value", Title: "Value", Type: PropCurrency, Active: true, Currency: "EUR"}},
		Statuses: []StatusExtension{{
			Field:       "status",
			Values:      []StatusValue{{Value: "scrapped", Title: "Scrapped", BehavesLike: DeviceDefective}, {Value: "reserved", Title: "Reserved", BehavesLike: DeviceParked}},
			Transitions: []Transition{{From: DeviceDefective, To: []string{"scrapped"}}, {From: DeviceParked, To: []string{"reserved"}}, {From: "reserved", To: []string{DeviceInUse}}},
		}},
	}
}

func TestCustomize(t *testing.T) {
	files := loadDefs(t)
	before, _ := bson.Marshal(defOf(t, files, CollDevice).Schema)
	p, d := pallet(), deviceExtras()
	p.normalize()
	d.normalize()
	if issues := p.check(nil, nil); len(issues) > 0 {
		t.Fatalf("pallet: %+v", issues)
	}
	base := defOf(t, files, CollDevice)
	if issues := d.check(&base, nil); len(issues) > 0 {
		t.Fatalf("device: %+v", issues)
	}
	defs := Customize(files, []CustomCollection{d, p})

	ind := defOf(t, defs, "ind.pallet")
	if !ind.History || !ind.Versioned || !ind.Custom || len(ind.Indexes) != 2 || defOf(t, defs, "ind.pallet.history").HistoryOf != "ind.pallet" {
		t.Errorf("ind.pallet = %+v", ind)
	}
	if r := ind.Statuses["state"]; !r.Allows("", "new") || r.Allows("", "packed") || !r.Allows("packed", "sent") || r.Allows("sent", "new") {
		t.Errorf("state rules = %+v", r)
	}
	dev := defOf(t, defs, CollDevice)
	props, _ := lookup(dev.Schema, "properties").(bson.D)
	enum := lookup(lookup(props, "status").(bson.D), "enum")
	if fmt.Sprint(enum) != "[parked in_use defective maintenance scrapped reserved]" || lookup(props, "ind_value") == nil {
		t.Errorf("device: status %v, ind_value %v", enum, lookup(props, "ind_value"))
	}
	r := dev.Statuses["status"]
	if !r.Allows(DeviceDefective, "scrapped") || r.Allows("scrapped", DeviceDefective) || r.Allows(DeviceDefective, DeviceParked) || r.Allows("", "scrapped") {
		t.Errorf("device status rules = %+v", r)
	}
	if next, ok := claimable(r, "reserved"); !ok || next != DeviceInUse {
		t.Errorf("reserved is claimable: %v, %q", ok, next)
	}
	if _, ok := claimable(r, "scrapped"); ok {
		t.Error("scrapped is claimable")
	}
	// The files' definitions are shared: they must not change.
	if after, _ := bson.Marshal(defOf(t, files, CollDevice).Schema); !bytes.Equal(before, after) || len(defOf(t, files, CollDevice).Statuses["status"].Values) != 4 {
		t.Error("Customize changed the definitions of the files")
	}
	if defs[0].Name != CollSchema {
		t.Errorf("first is %s", defs[0].Name)
	}

	// Whatever a document says, the merge works, and YaWMS wins.
	odd := []CustomCollection{
		{Collection: "ind.bad name"}, {Collection: "sys.session", Properties: []Property{{Name: "x", Type: PropText}}},
		{Collection: CollDevice, Properties: []Property{{Name: "a", Type: "nonsense"}, {Name: "b", Type: PropChoice}, {Name: "Bad Name", Type: PropText}, {Name: "ok", Type: PropText}},
			Statuses: []StatusExtension{{Field: "nope"}, {Field: "status",
				Values:      []StatusValue{{Value: DeviceParked, Title: "Mine"}, {Value: "x", Title: "X", BehavesLike: "nope"}},
				Transitions: []Transition{{From: DeviceDefective, To: []string{DeviceParked, "x"}}}}}},
		{Collection: "ind.A"}, {Collection: "ind.a"},
	}
	defs = Customize(files, odd)
	if len(defs) != len(files)+1 {
		t.Errorf("%d definitions, want %d", len(defs), len(files)+1)
	}
	dev = defOf(t, defs, CollDevice)
	props, _ = lookup(dev.Schema, "properties").(bson.D)
	if lookup(props, "ind_ok") == nil || lookup(props, "ind_a") != nil || lookup(props, "ind_b") != nil {
		t.Errorf("properties = %v", props)
	}
	if r := dev.Statuses["status"]; len(r.Values) != 4 || r.Allows(DeviceDefective, DeviceParked) || r.Values[0].Title != "Parked" {
		t.Errorf("a document changed rules of YaWMS: %+v", r)
	}
}

func TestCheckDefinition(t *testing.T) {
	files := loadDefs(t)
	device := defOf(t, files, CollDevice)
	for name, tt := range map[string]struct {
		doc  func() CustomCollection
		edit func(c *CustomCollection)
		want string
	}{
		"name":             {pallet, func(c *CustomCollection) { c.Collection = "ind.Pal let" }, "collection: invalid"},
		"title":            {pallet, func(c *CustomCollection) { c.Title = " " }, "title: required"},
		"reserved":         {pallet, func(c *CustomCollection) { c.Properties[0].Name = "createdAt" }, "properties.0.name: reserved"},
		"keyword":          {pallet, func(c *CustomCollection) { c.Properties[0].Name = "between" }, "properties.0.name: reserved"},
		"duplicate name":   {pallet, func(c *CustomCollection) { c.Properties[1].Name = "LABEL"; c.Properties[1].Name = "labeL" }, "properties.1.name: duplicate"},
		"duplicate title":  {pallet, func(c *CustomCollection) { c.Properties[1].Title = "label" }, "properties.1.title: duplicate"},
		"type":             {pallet, func(c *CustomCollection) { c.Properties[0].Type = "x" }, "properties.0.type: invalid"},
		"max length":       {pallet, func(c *CustomCollection) { c.Properties[0].MaxLength = 5000 }, "properties.0.maxLength: outOfRange"},
		"min over max":     {pallet, func(c *CustomCollection) { c.Properties[2].Min = "21" }, "properties.2.max: outOfRange"},
		"whole number":     {pallet, func(c *CustomCollection) { c.Properties[2].Min = "0.5" }, "properties.2.min: invalid"},
		"currency":         {pallet, func(c *CustomCollection) { c.Properties[4].Currency = "" }, "properties.4.currency: required"},
		"day":              {pallet, func(c *CustomCollection) { c.Properties[5].Min = "2020-13-01" }, "properties.5.min: invalid"},
		"no options":       {pallet, func(c *CustomCollection) { c.Properties[8].Options = nil }, "properties.8.options: required"},
		"no initial":       {pallet, func(c *CustomCollection) { c.Properties[9].Initial = nil }, "properties.9.initial: required"},
		"transition":       {pallet, func(c *CustomCollection) { c.Properties[9].Transitions[0].To = []string{"x"} }, "properties.9.transitions.0: invalid"},
		"no target":        {pallet, func(c *CustomCollection) { c.Properties[10].RefersTo = "" }, "properties.10.refersTo: required"},
		"not customizable": {deviceExtras, func(c *CustomCollection) { c.Collection = CollConfig }, "collection: unknown"},
		"system value":     {deviceExtras, func(c *CustomCollection) { c.Statuses[0].Values[0].Value = DeviceParked }, "statuses.0.values.0.value: duplicate"},
		"behaves like":     {deviceExtras, func(c *CustomCollection) { c.Statuses[0].Values[0].BehavesLike = "" }, "statuses.0.values.0.behavesLike: required"},
		"system pair":      {deviceExtras, func(c *CustomCollection) { c.Statuses[0].Transitions[0].To = []string{DeviceParked} }, "statuses.0.transitions.0: system"},
		"unit":             {pallet, func(c *CustomCollection) { c.Properties[2].Unit = "pcs" }, "properties.2.unit: invalid"},
		"required hidden":  {pallet, func(c *CustomCollection) { c.Properties[0].Required, c.Properties[0].Hidden = true, true }, "properties.0.hidden: withRequired"},
		"required off":     {pallet, func(c *CustomCollection) { c.Properties[0].Required, c.Properties[0].Active = true, false }, "properties.0.active: withRequired"},
		"unknown field":    {deviceExtras, func(c *CustomCollection) { c.Statuses[0].Field = "name" }, "statuses.0.field: unknown"},
		"capitals":         {pallet, func(c *CustomCollection) { c.Collection = "ind.Pallet" }, "collection: invalid"},
		"unique alone":     {pallet, func(c *CustomCollection) { c.Properties[0].Unique = true }, "properties.0.unique: withoutIndex"},
		"index long text":  {pallet, func(c *CustomCollection) { c.Properties[1].Index = true }, "properties.1.index: invalid"},
		"unique choice":    {pallet, func(c *CustomCollection) { c.Properties[8].Index, c.Properties[8].Unique = true, true }, "properties.8.unique: invalid"},
		"name type":        {pallet, func(c *CustomCollection) { c.Properties[12].Type = PropInt }, "properties.12.type: invalid"},
		"name of YaWMS":    {deviceExtras, func(c *CustomCollection) { c.Properties[0].Name = "name" }, "properties.0.name: reserved"},
	} {
		c := tt.doc()
		tt.edit(&c)
		c.normalize()
		base := &device
		if c.Collection != CollDevice {
			d := defOf(t, files, CollConfig)
			base = &d
		}
		err := (&DefinitionError{Issues: c.check(base, nil)}).Error()
		if !strings.Contains(err, tt.want) {
			t.Errorf("%s: %q, want %q", name, err, tt.want)
		}
	}
	// Name, type and unit stay; a unit from before may stay as it is.
	old, now := pallet(), pallet()
	old.Properties[3].Unit = "pcs"
	now.Properties[3].Unit = "pcs"
	now.Collection, now.Properties[0].Type, now.Properties[10].RefersTo, now.Properties[2].Unit = "ind.other", PropInt, "base.devicetype", "kg"
	now.normalize()
	if err := (&DefinitionError{Issues: now.check(nil, &old)}).Error(); !strings.Contains(err, "collection: immutable, properties.0.type: immutable") ||
		!strings.Contains(err, "properties.10.refersTo: immutable") || !strings.Contains(err, "properties.2.unit: immutable") || strings.Contains(err, "properties.3.unit") {
		t.Error(err)
	}
	// Capitals that a collection from before has stay.
	old.Collection = "ind.Pallet"
	now = old
	now.normalize()
	if issues := now.check(nil, &old); len(issues) > 0 {
		t.Errorf("an older name: %v", issues)
	}
}

// TestUpgradeCustom (MongoDB): base.collection v2 gives the individual
// collections from before their name as a property, required as it was;
// until then LoadCustom adds it, so that their validator keeps the name.
func TestUpgradeCustom(t *testing.T) {
	t.Parallel()
	ctx, db := testDB(t)
	files := loadDefs(t)
	ensure(t, ctx, db, files)
	s := New(db, files)
	old := CustomCollection{Collection: "ind.Old", Title: "Old", Icon: "x", Active: true, History: true, Properties: []Property{}, Statuses: []StatusExtension{}}
	fields, err := old.fields()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertVersioned(ctx, CollCustom, fields, "user:admin"); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(ctx, db, CollCustom, 1, "test"); err != nil {
		t.Fatal(err)
	}
	docs, err := LoadCustom(ctx, db)
	if err != nil || len(docs) != 1 || len(docs[0].Properties) != 1 || !reflect.DeepEqual(docs[0].Properties[0], formerName()) {
		t.Fatalf("before the upgrade: %+v, %v", docs, err)
	}
	log := slog.New(slog.DiscardHandler)
	for range 2 {
		if _, err := EnsureEffectiveSchema(ctx, db, files, "dad", log); err != nil {
			t.Fatal(err)
		}
	}
	docs, err = LoadCustom(ctx, db)
	if err != nil || len(docs) != 1 || len(docs[0].Properties) != 1 || !reflect.DeepEqual(docs[0].Properties[0], formerName()) || docs[0].Version != 2 {
		t.Fatalf("after the upgrade: %+v, %v", docs, err)
	}
	if _, err := New(db, Customize(files, docs)).InsertVersioned(ctx, "ind.Old", bson.D{e("code", "A"), e("name", "A")}, "user:anna"); err != nil {
		t.Errorf("a record with a name: %v", err)
	}
	// Removed after the upgrade, it stays removed.
	docs[0].Properties = []Property{}
	if _, err := NewLive(db, files).SaveCustom(ctx, docs[0], nil, "user:admin", "test", log); err == nil {
		t.Error("the name was removed although a record has one")
	}
}

// customDB is a database with the schema and a Live on it.
func customDB(t *testing.T) (context.Context, *mongo.Database, *Live, func(CustomCollection) (CustomCollection, error)) {
	ctx, db := testDB(t)
	files := loadDefs(t)
	ensure(t, ctx, db, files)
	live := NewLive(db, files)
	return ctx, db, live, func(c CustomCollection) (CustomCollection, error) {
		return live.SaveCustom(ctx, c, nil, "user:admin", "test", slog.New(slog.DiscardHandler))
	}
}

func wantIssue(t *testing.T, err error, path, reason string, count int64) {
	t.Helper()
	var de *DefinitionError
	if !errors.As(err, &de) || !slices.Contains(de.Issues, Issue{Path: path, Reason: reason, Count: count}) {
		t.Errorf("err = %v, want %s: %s (%d)", err, path, reason, count)
	}
}

// TestSaveCustom (MongoDB): a definition is applied at once, is seen by
// others, survives Dad's next start unchanged, and cannot break records.
func TestSaveCustom(t *testing.T) {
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
	wantIssue(t, err, "collection", IssueDuplicate, 0)

	// Applied: Dad finds nothing to do, and changes nothing.
	defs, err := EffectiveDefinitions(ctx, db, live.Files())
	if err != nil {
		t.Fatal(err)
	}
	if rep, err := CheckSchema(ctx, db, defs); err != nil || !rep.UpToDate() {
		t.Fatalf("after saving: %+v, %v", rep, err)
	}
	if _, err := EnsureEffectiveSchema(ctx, db, live.Files(), "dad", log); err != nil {
		t.Fatal(err)
	}
	var rec bson.M
	if err := db.Collection(CollSchema).FindOne(ctx, bson.D{e("_id", "ind.pallet")}).Decode(&rec); err != nil || rec["appliedBy"] != "test" {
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
	var se *StatusError
	if _, err := s.UpdateVersioned(ctx, "ind.pallet", id, 1, bson.D{e("state", "sent")}, "user:anna"); !errors.As(err, &se) {
		t.Errorf("new to sent: %v", err)
	}

	// Narrower than the records: refused, with their number.
	change := func(edit func(*CustomCollection)) error {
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
	wantIssue(t, change(func(c *CustomCollection) { c.Properties[0].MaxLength = 5 }), "properties.0", IssueViolated, 1)
	wantIssue(t, change(func(c *CustomCollection) { c.Properties[2].Max = "10" }), "properties.2", IssueViolated, 1)
	wantIssue(t, change(func(c *CustomCollection) { c.Properties[8].Options = c.Properties[8].Options[:1] }), "properties.8", IssueViolated, 1)
	wantIssue(t, change(func(c *CustomCollection) { c.Properties[4].Currency = "USD" }), "properties.4.currency", IssueInUse, 1)
	wantIssue(t, change(func(c *CustomCollection) { c.Properties = c.Properties[1:] }), "removed.label", IssueInUse, 1)
	// Wider, removing what no record uses, and deactivating are fine.
	if err := change(func(c *CustomCollection) {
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
	if _, err := save(stale); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale save: %v", err)
	}
	// The other process sees the change.
	if d2, err := live.Current(ctx); err != nil || d2 == d {
		t.Errorf("Current did not notice the change: %v", err)
	}

	// Own values of a system status cannot go while a device has them.
	d, _ = live.Current(ctx)
	dev, err := d.Store.InsertVersioned(ctx, CollDevice, bson.D{e("code", "FL-1"), e("name", "F"), e("deviceType", "FORKLIFT"), e("status", DeviceParked)}, "user:anna")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Store.UpdateVersioned(ctx, CollDevice, dev, 1, bson.D{e("status", "reserved")}, "user:anna"); err != nil {
		t.Errorf("parked to reserved: %v", err)
	}
	extras := d.Custom[slices.IndexFunc(d.Custom, func(c CustomCollection) bool { return c.Collection == CollDevice })]
	extras.Statuses = []StatusExtension{}
	_, err = save(extras)
	wantIssue(t, err, "statuses.status", IssueViolated, 1)

	// History of the definition itself.
	if h := historyOf(t, ctx, db, CollCustom, p.ID); len(h) != 2 || h[1]["changedBy"] != "user:admin" {
		t.Errorf("history of the definition: %v", h)
	}
}

// TestHistoryOff (MongoDB): without history nothing is recorded, but nobody
// overwrites another's change; switched on again, past states are right.
func TestHistoryOff(t *testing.T) {
	t.Parallel()
	ctx, db, live, save := customDB(t)
	c, err := save(CustomCollection{Collection: "ind.thing", Title: "Things", Active: true, History: false, Properties: []Property{NameProperty()}})
	if err != nil {
		t.Fatal(err)
	}
	store := func() *Store {
		t.Helper()
		d, err := live.Current(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return d.Store
	}
	insert := func(code string) any {
		t.Helper()
		id, err := store().InsertVersioned(ctx, "ind.thing", bson.D{e("code", code), e("name", code)}, "user:anna")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	rename := func(id any, version int64, name string) error {
		_, err := store().UpdateVersioned(ctx, "ind.thing", id, version, bson.D{e("name", name)}, "user:anna")
		return err
	}
	a, b := insert("A"), insert("B")
	if err := rename(a, 1, "a2"); err != nil {
		t.Fatal(err)
	}
	if err := rename(a, 1, "a3"); !errors.Is(err, ErrVersionConflict) {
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
	if err := store().DeleteVersioned(ctx, "ind.thing", b, 1, "user:anna"); err != nil {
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
func TestCustomNotApplied(t *testing.T) {
	t.Parallel()
	ctx, db, live, _ := customDB(t)
	for _, c := range []CustomCollection{pallet(), deviceExtras()} {
		c.normalize()
		fields, err := c.fields()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := New(db, live.Files()).InsertVersioned(ctx, CollCustom, fields, "user:admin"); err != nil {
			t.Fatal(err)
		}
	}
	defs, err := EffectiveDefinitions(ctx, db, live.Files())
	if err != nil {
		t.Fatal(err)
	}
	if rep, err := CheckSchema(ctx, db, defs); err != nil || rep.UpToDate() || !rep.Usable() {
		t.Fatalf("not applied: up to date %v, usable %v, %v", rep.UpToDate(), rep.Usable(), err)
	}
	var log bytes.Buffer
	if _, err := EnsureEffectiveSchema(ctx, db, live.Files(), "dad", slog.New(slog.NewTextHandler(&log, nil))); err != nil {
		t.Fatal(err)
	}
	if rep, err := CheckSchema(ctx, db, defs); err != nil || !rep.UpToDate() {
		t.Errorf("after Dad: %+v, %v", rep, err)
	}
	if strings.Contains(log.String(), "changed outside") {
		t.Errorf("a customized validator is reported as drift:\n%s", log.String())
	}
}

// TestCollectionRights (MongoDB): the rights of a collection, per role.
func TestCollectionRights(t *testing.T) {
	t.Parallel()
	ctx, db, live, _ := customDB(t)
	s := New(db, live.Files())
	for code, perms := range map[string]bson.A{"ADMIN": {"*"}, "CLERK": {"ind.*:read", "ind.pallet:write", "base.device:read"}, "PICK": {}} {
		if _, err := s.InsertVersioned(ctx, CollRole, bson.D{e("code", code), e("name", code), e("permissions", perms), e("allowedDeviceTypes", bson.A{})}, "test"); err != nil {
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
	if err := s.SetCollectionRights(ctx, "ind.pallet", []RoleRights{{Role: "CLERK", Version: 1}, {Role: "PICK", Version: 1, Rights: []string{"delete", "read"}}, {Role: "ADMIN", Version: 1}}, "user:admin"); err != nil {
		t.Fatal(err)
	}
	if got := show(); got != "ADMIN v1 [] 6; CLERK v2 [] 1; PICK v2 [read delete] 0" {
		t.Error(got)
	}
	// All or none.
	err := s.SetCollectionRights(ctx, "ind.pallet", []RoleRights{{Role: "CLERK", Version: 2, Rights: []string{"write"}}, {Role: "PICK", Version: 1}}, "user:admin")
	if !errors.Is(err, ErrVersionConflict) || !strings.Contains(show(), "CLERK v2 []") {
		t.Errorf("conflict: %v; %s", err, show())
	}
	if err := s.SetCollectionRights(ctx, "ind.pallet", []RoleRights{{Role: "PICK", Version: 2, Rights: []string{"write.password"}}}, "user:admin"); !errors.Is(err, ErrInvalidRight) {
		t.Errorf("invalid right: %v", err)
	}
	if p, err := RolePermissions(ctx, db, "CLERK"); err != nil || !slices.Equal(p, []string{"ind.*:read", "base.device:read"}) {
		t.Errorf("CLERK = %v, %v", p, err)
	}
}

// crates is an individual collection with a table property: the crates of
// a pallet, with a label, a weight, a day, a yes/no and a choice column.
func crates() CustomCollection {
	return CustomCollection{
		Collection: "ind.crates", Title: "Crates", Icon: "pallet", Active: true, History: true,
		Properties: []Property{NameProperty(), {Name: "crates", Title: "Crates", Type: PropRows, Active: true, MaxRows: 5, Columns: []Property{
			{Name: "label", Title: "Label", Type: PropText, Required: true, MaxLength: 10},
			{Name: "weight", Title: "Weight", Type: PropNumber, Unit: "kg", Decimals: ptr(2), Hidden: true, Index: true},
			{Name: "packed", Title: "Packed", Type: PropDate},
			{Name: "fragile", Title: "Fragile", Type: PropBool, Required: true, Default: "true"},
			{Name: "size", Title: "Size", Type: PropChoice, Options: []StatusValue{{Value: "s", Title: "S"}, {Value: "l", Title: "L"}}},
		}}},
	}
}

func TestTableProperty(t *testing.T) {
	files := loadDefs(t)
	base := defOf(t, files, CollConfig)
	// A column is shown and active, without index and default; yes/no never required.
	c := crates()
	c.normalize()
	cols := c.Properties[1].Columns
	if w := cols[1]; !w.Active || w.Hidden || w.Index {
		t.Errorf("weight column: %+v", w)
	}
	if f := cols[3]; f.Required || f.Default != "" {
		t.Errorf("yes/no column: %+v", f)
	}
	if cols[0].MaxLength != 10 || !cols[0].Required {
		t.Errorf("label column: %+v", cols[0])
	}
	if issues := c.check(&base, nil); len(issues) > 0 {
		t.Fatalf("crates: %v", issues)
	}
	if idx, _ := Indexable(PropRows); idx {
		t.Error("a table can have an index")
	}
	s, ok := c.Properties[1].schema()
	at := func(d bson.D, path ...string) any {
		var v any = d
		for _, k := range path {
			x, _ := v.(bson.D)
			v = lookup(x, k)
		}
		return v
	}
	if !ok || at(s, "maxItems") != int32(5) || at(s, "items", "additionalProperties") != false ||
		at(s, "items", "properties", "label", "maxLength") != int32(10) || at(s, "items", "properties", "size", "enum") == nil {
		t.Errorf("schema: %v", s)
	}
	n := crates()
	n.Properties[1].MaxRows = 0
	if n.normalize(); n.Properties[1].MaxRows != defaultMaxRows {
		t.Errorf("default rows: %d", n.Properties[1].MaxRows)
	}

	for name, tt := range map[string]struct {
		edit func(p *Property)
		want string
	}{
		"no columns":     {func(p *Property) { p.Columns = nil }, "properties.1.columns: required"},
		"too many":       {func(p *Property) { p.Columns = slices.Repeat(p.Columns[:1], 11) }, "properties.1.columns: tooMany"},
		"rows":           {func(p *Property) { p.MaxRows = 101 }, "properties.1.maxRows: outOfRange"},
		"column type":    {func(p *Property) { p.Columns[0].Type = PropStatus }, "properties.1.columns.0.type: invalid"},
		"nested table":   {func(p *Property) { p.Columns[0].Type = PropRows }, "properties.1.columns.0.type: invalid"},
		"column name":    {func(p *Property) { p.Columns[0].Name = "Label" }, "properties.1.columns.0.name: invalid"},
		"same name":      {func(p *Property) { p.Columns[1].Name = "label" }, "properties.1.columns.1.name: duplicate"},
		"same title":     {func(p *Property) { p.Columns[1].Title = "LABEL" }, "properties.1.columns.1.title: duplicate"},
		"no title":       {func(p *Property) { p.Columns[1].Title = " " }, "properties.1.columns.1.title: required"},
		"column setting": {func(p *Property) { p.Columns[0].MaxLength = 5000 }, "properties.1.columns.0.maxLength: outOfRange"},
		"no values":      {func(p *Property) { p.Columns[4].Options = nil }, "properties.1.columns.4.options: required"},
		"column unit":    {func(p *Property) { p.Columns[1].Unit = "pcs" }, "properties.1.columns.1.unit: invalid"},
	} {
		c := crates()
		tt.edit(&c.Properties[1])
		c.normalize()
		if err := (&DefinitionError{Issues: c.check(&base, nil)}).Error(); !strings.Contains(err, tt.want) {
			t.Errorf("%s: %q, want %q", name, err, tt.want)
		}
	}
	// The type and unit of a saved column stay.
	old, now := crates(), crates()
	old.normalize()
	now.Properties[1].Columns[0].Type, now.Properties[1].Columns[1].Unit = PropLink, "g"
	now.normalize()
	if err := (&DefinitionError{Issues: now.check(nil, &old)}).Error(); !strings.Contains(err, "properties.1.columns.0.type: immutable") ||
		!strings.Contains(err, "properties.1.columns.1.unit: immutable") {
		t.Error(err)
	}
}

// TestSaveTableProperty (MongoDB): the validator checks the rows; a column
// cannot be removed or narrowed while records are in the way.
func TestSaveTableProperty(t *testing.T) {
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

	change := func(edit func(cols *[]Property, p *Property)) error {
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
	wantIssue(t, change(func(cols *[]Property, _ *Property) { *cols = slices.Delete(*cols, 2, 3) }), "properties.1.columns.removed.packed", IssueInUse, 1)
	wantIssue(t, change(func(cols *[]Property, _ *Property) { (*cols)[1].Decimals = ptr(1) }), "properties.1.columns.1.decimals", IssueViolated, 1)
	wantIssue(t, change(func(cols *[]Property, _ *Property) { (*cols)[2].Max = "2026-11-30" }), "properties.1.columns.2", IssueViolated, 1)
	wantIssue(t, change(func(cols *[]Property, _ *Property) { (*cols)[4].Options = (*cols)[4].Options[:1] }), "properties.1", IssueViolated, 1)
	wantIssue(t, change(func(cols *[]Property, _ *Property) { (*cols)[0].MinLength = 2 }), "properties.1", IssueViolated, 1)
	wantIssue(t, change(func(_ *[]Property, p *Property) { p.MaxRows = 1 }), "properties.1", IssueViolated, 1)
	// A new column, more rows and wider limits are fine; then the new one, unused, can go.
	if err := change(func(cols *[]Property, p *Property) {
		*cols = append(*cols, Property{Name: "note", Title: "Note", Type: PropText})
		p.MaxRows, (*cols)[0].MaxLength = 10, 20
	}); err != nil {
		t.Fatal(err)
	}
	if err := change(func(cols *[]Property, _ *Property) { *cols = (*cols)[:5] }); err != nil {
		t.Fatal(err)
	}
	if cols := p.Properties[1].Columns; len(cols) != 5 || cols[4].Name != "size" || cols[0].MaxLength != 20 || p.Properties[1].MaxRows != 10 {
		t.Errorf("saved: %+v", p.Properties[1])
	}
}
