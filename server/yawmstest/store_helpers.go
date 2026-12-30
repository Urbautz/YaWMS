package yawmstest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/schema"
)

// Helpers of the tests moved from internal/store: the few internals of the
// store they need, rebuilt on the database as it is stored.

func e(key string, value any) bson.E { return bson.E{Key: key, Value: value} }

const historySuffix = ".history"

// lookup returns the value of key in d, or nil.
func lookup(d bson.D, key string) any {
	for _, el := range d {
		if el.Key == key {
			return el.Value
		}
	}
	return nil
}

// versionOf returns the "version" field of a document, whatever its numeric type.
func versionOf(d bson.D) int64 { return toInt64(lookup(d, "version")) }

func toInt64(x any) int64 {
	switch v := x.(type) {
	case int32:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	}
	return 0
}

// nowMillis is the current time at BSON date precision.
func nowMillis() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

func toD(m bson.M) bson.D {
	d := bson.D{}
	for k, v := range m {
		d = append(d, e(k, v))
	}
	return d
}

// slicesDeleteKey returns d without the element key.
func slicesDeleteKey(d bson.D, key string) bson.D {
	out := bson.D{}
	for _, x := range d {
		if x.Key != key {
			out = append(out, x)
		}
	}
	return out
}

func codes(list []store.CodeName) string {
	var out []string
	for _, c := range list {
		out = append(out, c.Code)
	}
	return strings.Join(out, " ")
}

func validPreferences() store.Preferences {
	return store.Preferences{
		DecimalSeparator: ",", ThousandsSeparator: ".", CurrencyPosition: "after", CurrencySpace: true,
		CurrencyDecimals: "currency", CurrencyNegative: "leading", DateFormat: "DD.MM.YYYY", TimeFormat: "24h",
		ShowSeconds: false, TimeZone: "Europe/Berlin", WeightUnit: "kg", LengthUnit: "m",
	}
}

func ensure(t *TB, ctx context.Context, db *mongo.Database, defs []store.Collection) {
	t.Helper()
	if err := store.EnsureSchema(ctx, db, defs, "test", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
}

func historyOf(t *TB, ctx context.Context, db *mongo.Database, coll string, id any) []bson.M {
	t.Helper()
	cur, err := db.Collection(coll+historySuffix).Find(ctx, bson.D{e("docId", id)},
		options.Find().SetSort(bson.D{e("version", 1)}))
	if err != nil {
		t.Fatal(err)
	}
	var out []bson.M
	if err := cur.All(ctx, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// deviceState is a device's status and version as stored.
type deviceState struct {
	ID      bson.ObjectID `bson:"_id"`
	Status  string        `bson:"status"`
	Version int64         `bson:"version"`
}

func findDevice(ctx context.Context, s *store.Store, code string) (deviceState, error) {
	var d deviceState
	err := s.DB().Collection(store.CollDevice).FindOne(ctx, bson.D{e("code", code)}).Decode(&d)
	return d, err
}

// setStatus changes a device's status as a user would.
func setStatus(t *TB, ctx context.Context, s *store.Store, code, status string) {
	t.Helper()
	d, err := findDevice(ctx, s, code)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateVersioned(ctx, store.CollDevice, d.ID, d.Version, bson.D{e("status", status)}, "user:test"); err != nil {
		t.Fatalf("%s to %s: %v", code, status, err)
	}
}

// recordVersion records version as the applied schema version of name in
// base.schema, as Dad does.
func recordVersion(ctx context.Context, db *mongo.Database, name string, version int, appliedBy string) error {
	_, err := db.Collection(store.CollSchema).UpdateOne(ctx, bson.D{e("_id", name)},
		bson.D{e("$set", bson.D{e("version", version), e("appliedAt", time.Now().UTC()), e("appliedBy", appliedBy)})},
		options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("record version in %s: %w", store.CollSchema, err)
	}
	return nil
}

// schemaVersions reads the recorded version of every collection.
func schemaVersions(ctx context.Context, db *mongo.Database) (map[string]int, error) {
	cur, err := db.Collection(store.CollSchema).Find(ctx, bson.D{})
	if err != nil {
		return nil, err
	}
	var recs []struct {
		Name    string `bson:"_id"`
		Version int    `bson:"version"`
	}
	if err := cur.All(ctx, &recs); err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, r := range recs {
		out[r.Name] = r.Version
	}
	return out, nil
}

// validatorMatches compares the stored collection options with the wanted
// validator, as Dad does (store/schema.go); want nil: no validator.
func validatorMatches(opts bson.Raw, want bson.D) (bool, error) {
	got, ok := opts.Lookup("validator").DocumentOK()
	if want == nil {
		if !ok {
			return true, nil
		}
		elems, err := got.Elements()
		return err == nil && len(elems) == 0, err
	}
	wantRaw, err := bson.Marshal(want)
	if err != nil {
		return false, err
	}
	if !ok || !bytes.Equal(got, wantRaw) {
		return false, nil
	}
	if level, ok := opts.Lookup("validationLevel").StringValueOK(); ok && level != "strict" {
		return false, nil
	}
	if action, ok := opts.Lookup("validationAction").StringValueOK(); ok && action != "error" {
		return false, nil
	}
	return true, nil
}

// runUpgrade runs the upgrade of coll from version from as Dad does: the
// older version recorded in base.schema, then EnsureSchema.
func runUpgrade(ctx context.Context, s *store.Store, coll string, from int) error {
	if err := recordVersion(ctx, s.DB(), coll, from, "test"); err != nil {
		return err
	}
	defs, err := store.LoadDefinitions(schema.FS)
	if err != nil {
		return err
	}
	return store.EnsureSchema(ctx, s.DB(), defs, "test", slog.New(slog.DiscardHandler))
}

// The upgrades the moved tests call, each through EnsureSchema.
func upgradeCompany(ctx context.Context, s *store.Store, from int) error {
	return runUpgrade(ctx, s, store.CollCompany, from)
}
func upgradeItem(ctx context.Context, s *store.Store, from int) error {
	return runUpgrade(ctx, s, store.CollItem, from)
}
func upgradeSelector(ctx context.Context, s *store.Store, from int) error {
	return runUpgrade(ctx, s, store.CollSelector, from)
}
func upgradeHUType(ctx context.Context, s *store.Store, from int) error {
	return runUpgrade(ctx, s, store.CollHUType, from)
}
func upgradeWorkflowRun(ctx context.Context, s *store.Store, from int) error {
	return runUpgrade(ctx, s, store.CollWorkflowRun, from)
}
func upgradeWorkflowTrigger(ctx context.Context, s *store.Store, from int) error {
	return runUpgrade(ctx, s, store.CollWorkflowTrigger, from)
}
func upgradeWorkflowStep(ctx context.Context, s *store.Store, from int) error {
	return runUpgrade(ctx, s, store.CollWorkflowStep, from)
}
func upgradeNumberRange(ctx context.Context, s *store.Store, from int) error {
	return runUpgrade(ctx, s, store.CollNumberRange, from)
}
func upgradeCommandHistory(ctx context.Context, s *store.Store, from int) error {
	return runUpgrade(ctx, s, store.CollCommandHistory, from)
}

const fakeHash = "$argon2id$v=19$m=65536,t=3,p=4$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"

// fileBucket is the GridFS bucket of the documents' files.
const fileBucket = "sys.file"

// customFields is the document of base.collection as the store writes c.
func customFields(c store.CustomCollection) (bson.D, error) {
	raw, err := bson.Marshal(c)
	if err != nil {
		return nil, err
	}
	var d bson.D
	if err := bson.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	out := bson.D{}
	for _, x := range d {
		if x.Key != "_id" && x.Key != "version" {
			out = append(out, x)
		}
	}
	return out, nil
}

// formerName is the name property that individual collections from before
// base.collection v2 get: required, as the name was.
func formerName() store.Property {
	p := store.NameProperty()
	p.Required, p.MinLength = true, 1
	return p
}

// eurPallet is the handling unit type EUR1 as the initial data has it
// (store/bootstrap.go).
func eurPallet() bson.D {
	measures := func(l, w, h int64) bson.D { return bson.D{e("lengthMm", l), e("widthMm", w), e("heightMm", h)} }
	return bson.D{
		e("code", store.EURPalletCode),
		e("name", "EUR pallet"),
		e("description", "Wooden flat pallet, EN 13698-1 (created by YaWMS at first start)"),
		e("loadType", "onTop"),
		e("outside", measures(1200, 800, 144)),
		e("loadSpace", measures(1200, 800, 1800)),
		e("flexible", bson.D{e("length", false), e("width", false), e("height", true)}),
		e("taraMg", int64(25_000_000)),
		e("maxLoadMg", int64(1_500_000_000)),
		e("maxStack", int64(1)),
		e("deleteWhenEmpty", false),
		e("reusable", true),
		e("storeInSelector", bson.A{store.PalletRackSelector}),
		e("active", true),
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// Copied from internal/store/custom_test.go, which keeps them for its unit tests.

// pallet is an individual collection with a property of every type.
func pallet() store.CustomCollection {
	return store.CustomCollection{
		Collection: "ind.pallet", Title: "Pallets", Icon: "pallet", Active: true, History: true,
		Properties: []store.Property{
			{Name: "label", Title: "Label", Type: store.PropText, Active: true, MinLength: 2, MaxLength: 10},
			{Name: "remark", Title: "Remark", Type: store.PropLongText, Active: true},
			{Name: "layers", Title: "Layers", Type: store.PropInt, Active: true, Min: "0", Max: "20"},
			{Name: "weight", Title: "Weight", Type: store.PropNumber, Active: true, Min: "0", Max: "1500.5", Decimals: ptr(3), Unit: "kg"},
			{Name: "price", Title: "Price", Type: store.PropCurrency, Active: true, Currency: "eur"},
			{Name: "expiry", Title: "Expiry", Type: store.PropDate, Active: true, Min: "2020-01-01"},
			{Name: "packedAt", Title: "Packed at", Type: store.PropDateTime, Active: true},
			{Name: "fragile", Title: "Fragile", Type: store.PropBool, Active: true, Default: "true"},
			{Name: "size", Title: "Size", Type: store.PropChoice, Active: true, Options: []store.StatusValue{{Value: "eur", Title: "EUR"}, {Value: "half", Title: "Half"}}},
			{Name: "state", Title: "State", Type: store.PropStatus, Active: true,
				Options:     []store.StatusValue{{Value: "new", Title: "New"}, {Value: "packed", Title: "Packed"}, {Value: "sent", Title: "Sent"}},
				Initial:     []string{"new"},
				Transitions: []store.Transition{{From: "new", To: []string{"packed"}}, {From: "packed", To: []string{"sent", "new"}}}},
			{Name: "device", Title: "Device", Type: store.PropReference, Active: true, RefersTo: "base.device"},
			{Name: "url", Title: "Link", Type: store.PropLink, Active: true},
			store.NameProperty(),
		},
	}
}

// deviceExtras adds a property and the status "scrapped" to base.device.
func deviceExtras() store.CustomCollection {
	return store.CustomCollection{
		Collection: store.CollDevice,
		Properties: []store.Property{{Name: "value", Title: "Value", Type: store.PropCurrency, Active: true, Currency: "EUR"}},
		Statuses: []store.StatusExtension{{
			Field:       "status",
			Values:      []store.StatusValue{{Value: "scrapped", Title: "Scrapped", BehavesLike: store.DeviceDefective}, {Value: "reserved", Title: "Reserved", BehavesLike: store.DeviceParked}},
			Transitions: []store.Transition{{From: store.DeviceDefective, To: []string{"scrapped"}}, {From: store.DeviceParked, To: []string{"reserved"}}, {From: "reserved", To: []string{store.DeviceInUse}}},
		}},
	}
}

func wantIssue(t *TB, err error, path, reason string, count int64) {
	t.Helper()
	var de *store.DefinitionError
	if !errors.As(err, &de) || !slices.Contains(de.Issues, store.Issue{Path: path, Reason: reason, Count: count}) {
		t.Errorf("err = %v, want %s: %s (%d)", err, path, reason, count)
	}
}

// crates is an individual collection with a table property: the crates of
// a pallet, with a label, a weight, a day, a yes/no and a choice column.
func crates() store.CustomCollection {
	return store.CustomCollection{
		Collection: "ind.crates", Title: "Crates", Icon: "pallet", Active: true, History: true,
		Properties: []store.Property{store.NameProperty(), {Name: "crates", Title: "Crates", Type: store.PropRows, Active: true, MaxRows: 5, Columns: []store.Property{
			{Name: "label", Title: "Label", Type: store.PropText, Required: true, MaxLength: 10},
			{Name: "weight", Title: "Weight", Type: store.PropNumber, Unit: "kg", Decimals: ptr(2), Hidden: true, Index: true},
			{Name: "packed", Title: "Packed", Type: store.PropDate},
			{Name: "fragile", Title: "Fragile", Type: store.PropBool, Required: true, Default: "true"},
			{Name: "size", Title: "Size", Type: store.PropChoice, Options: []store.StatusValue{{Value: "s", Title: "S"}, {Value: "l", Title: "L"}}},
		}}},
	}
}

func ptr[T any](v T) *T { return &v }
