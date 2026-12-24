package store

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/password"
)

// Initial master data that every installation needs. The admin user's
// initial password comes from the configuration
// (config.DefaultAdminInitialPassword unless overridden).
const (
	WebDeviceType      = "WEB"
	ForkliftDeviceType = "FORKLIFT"
	PalletJackType     = "PALLET_JACK"
	ManualDeviceType   = "MANUAL"
	AdminRole          = "ADMIN"
	AdminUsername      = "admin"
	OwnCompanyCode     = "OWN"
	FirstWarehouseCode = "WH1"
	EURPalletCode      = "EUR1"
	PlasticBoxCode     = "PB6440"
	// The Store-In selectors of the handling unit types: EUR1 goes to the
	// pallet rack, PB6440 to the picking shelf.
	PalletRackSelector = "PALLETRACK"
	PickShelfSelector  = "PICKSHELF"
)

// seedSelectors are the selectors created at the first start.
var seedSelectors = []struct{ code, name, description string }{
	{PalletRackSelector, "Pallet rack", "Store-In of handling unit types that go to the pallet rack (created by YaWMS at first start)"},
	{PickShelfSelector, "Picking shelf", "Store-In of handling unit types that go to the picking shelf (created by YaWMS at first start)"},
}

// seedStoreInSelectors are the Store-In selectors of the handling unit types
// created at the first start, by type.
var seedStoreInSelectors = map[string]string{EURPalletCode: PalletRackSelector, PlasticBoxCode: PickShelfSelector}

// PlaceholderCountry marks an address that nobody has entered yet: "ZZ" is
// the CLDR code for "unknown region", never a real country.
const PlaceholderCountry = "ZZ"

// PlaceholderAddress returns the address given to companies and warehouses
// until the real one is entered. It satisfies the address type, and Dad
// warns at every start while it is still in use.
func PlaceholderAddress() bson.D {
	return bson.D{
		e("countryCode", PlaceholderCountry),
		e("street", "Address not set"),
		e("locality", "Unknown"),
	}
}

// BootstrapOptions control Bootstrap.
type BootstrapOptions struct {
	// AdminPassword is used only when the admin user has to be created.
	AdminPassword string
	// PurgeAllowed is the purgeAllowed value of a newly created base.config.
	// It is true only for a database that test tooling has just purged
	// (cmd/testreset), so it stays purgeable; it never changes an existing
	// base.config.
	PurgeAllowed bool
}

// BootstrapResult reports what Bootstrap did.
type BootstrapResult struct {
	Created []string // e.g. "base.role ADMIN"
	// AdminHasInitialPassword is true while the admin user still has the
	// initial password, which is publicly known when it is the default.
	AdminHasInitialPassword bool
	// PlaceholderAddress lists active companies and warehouses that still
	// have the placeholder address, e.g. "base.company OWN".
	PlaceholderAddress []string
}

// seedDeviceTypes are the basic device types every installation starts with,
// besides WEB. Like all initial data they are created only while missing (by
// code) and never changed afterwards; deactivate one instead of deleting it,
// or it comes back at the next start.
var seedDeviceTypes = []struct {
	code, name, description string
	maxWeightKg             int64
}{
	{ForkliftDeviceType, "Forklift", "Counterbalance forklift; lifts pallets to rack levels", 2500},
	{PalletJackType, "Pallet jack", "Manual or electric pallet jack; moves pallets at floor level only", 2000},
	{ManualDeviceType, "Manual transport", "By hand or with a trolley or cart, without powered equipment", 25},
}

// eurPallet is the handling unit type EUR1, the EUR pallet (EN 13698-1):
// 1200 × 800 × 144 mm, about 25 kg, 1,500 kg load on top; measures in mm,
// weights in mg. The load height of 1,800 mm above it is a common limit.
func eurPallet() bson.D {
	measures := func(l, w, h int64) bson.D { return bson.D{e("lengthMm", l), e("widthMm", w), e("heightMm", h)} }
	return bson.D{
		e("code", EURPalletCode),
		e("name", "EUR pallet"),
		e("description", "Wooden flat pallet, EN 13698-1 (created by YaWMS at first start)"),
		e("loadType", "onTop"),
		e("outside", measures(1200, 800, 144)),
		e("loadSpace", measures(1200, 800, 1800)),
		// The height is that of the pallet with its load, which varies.
		e("flexible", bson.D{e("length", false), e("width", false), e("height", true)}),
		e("taraMg", int64(25_000_000)),
		e("maxLoadMg", int64(1_500_000_000)),
		e("maxStack", int64(1)),
		e("deleteWhenEmpty", false),
		e("reusable", true),
		e("storeInSelector", bson.A{seedStoreInSelectors[EURPalletCode]}),
		e("active", true),
	}
}

// plasticBox is the handling unit type PB6440: a plastic box of a quarter of
// the EUR pallet (600 × 400 mm), 400 mm high, its inside 5 mm less each way.
func plasticBox() bson.D {
	measures := func(l, w, h int64) bson.D { return bson.D{e("lengthMm", l), e("widthMm", w), e("heightMm", h)} }
	return bson.D{
		e("code", PlasticBoxCode),
		e("name", "Plastic box"),
		e("description", "Stackable plastic box, a quarter of the EUR pallet (created by YaWMS at first start)"),
		e("loadType", "inside"),
		e("outside", measures(600, 400, 400)),
		e("loadSpace", measures(595, 395, 395)),
		e("flexible", bson.D{e("length", false), e("width", false), e("height", false)}),
		e("taraMg", int64(2_500_000)),
		e("maxLoadMg", int64(50_000_000)),
		e("maxStack", int64(5)),
		e("deleteWhenEmpty", false),
		e("reusable", true),
		e("storeInSelector", bson.A{seedStoreInSelectors[PlasticBoxCode]}),
		e("active", true),
	}
}

// Bootstrap creates the documents every installation needs, if they are
// missing: the system configuration, the device types WEB, FORKLIFT,
// PALLET_JACK and MANUAL, the ADMIN role, the
// own company, a first warehouse, the Store-In selectors PALLETRACK and
// PICKSHELF, the handling unit types EUR1 and PB6440 with them and with the
// stacking of PB6440 on EUR1, and the admin user. Existing documents are
// never changed, so an administrator's edits (a new password, extra roles …)
// are kept. All inserts are versioned, so each new document gets a "create"
// history entry.
//
// The own company is looked up by own: true and the first warehouse by "any
// warehouse exists", so renaming or recoding them does not bring back the
// originals. Both start with the placeholder address.
func Bootstrap(ctx context.Context, s *Store, opts BootstrapOptions) (BootstrapResult, error) {
	var res BootstrapResult
	adminPassword := opts.AdminPassword

	type step struct {
		coll   string
		filter bson.D
		label  string
		doc    func() (bson.D, error)
	}
	steps := []step{
		{CollConfig, bson.D{e("_id", SystemConfigID)}, "base.config " + SystemConfigID, func() (bson.D, error) {
			return bson.D{
				e("_id", SystemConfigID),
				// false unless test tooling has just purged this database
				// (BootstrapOptions.PurgeAllowed); otherwise a database becomes
				// purgeable only through a deliberate change.
				e("purgeAllowed", opts.PurgeAllowed),
				e("maxChildren", bson.D{
					e("dad", DefaultMaxChildrenDad),
					e("mum", DefaultMaxChildrenMum),
				}),
				e("passwordMinLength", DefaultPasswordMinLength),
			}, nil
		}},
		{CollDeviceType, bson.D{e("code", WebDeviceType)}, "base.devicetype " + WebDeviceType, func() (bson.D, error) {
			return bson.D{
				e("code", WebDeviceType),
				e("name", "Web"),
				e("description", "Web client: browser on desktop, tablet or handheld; carries no load"),
				e("active", true),
			}, nil
		}},
	}
	for _, dt := range seedDeviceTypes {
		steps = append(steps, step{CollDeviceType, bson.D{e("code", dt.code)}, "base.devicetype " + dt.code, func() (bson.D, error) {
			return bson.D{
				e("code", dt.code),
				e("name", dt.name),
				e("description", dt.description),
				e("maxWeightKg", dt.maxWeightKg),
				e("active", true),
			}, nil
		}})
	}
	// Before the handling unit types, which name them.
	for _, sel := range seedSelectors {
		steps = append(steps, step{CollSelector, bson.D{e("code", sel.code)}, "base.selector " + sel.code, func() (bson.D, error) {
			return bson.D{
				e("code", sel.code),
				e("name", sel.name),
				e("description", sel.description),
				e("type", "storeIn"),
				e("collections", bson.A{CollHUType}),
			}, nil
		}})
	}
	steps = append(steps, []step{
		{CollRole, bson.D{e("code", AdminRole)}, "base.role " + AdminRole, func() (bson.D, error) {
			return bson.D{
				e("code", AdminRole),
				e("name", "Administrator"),
				e("description", "Full access (created by YaWMS at first start)"),
				e("permissions", bson.A{"*"}),
				e("allowedDeviceTypes", bson.A{WebDeviceType}),
			}, nil
		}},
		{CollCompany, bson.D{e("own", true)}, "base.company " + OwnCompanyCode, func() (bson.D, error) {
			return bson.D{
				e("code", OwnCompanyCode),
				e("name", "Own Company"),
				e("description", "The warehouse operator itself, for stock it owns (created by YaWMS at first start)"),
				e("own", true),
				e("address", PlaceholderAddress()),
				e("active", true),
			}, nil
		}},
		{CollWarehouse, bson.D{}, "base.warehouse " + FirstWarehouseCode, func() (bson.D, error) {
			return bson.D{
				e("code", FirstWarehouseCode),
				e("name", "Warehouse 1"),
				e("description", "Created by YaWMS at first start"),
				e("address", PlaceholderAddress()),
				e("active", true),
			}, nil
		}},
		{CollHUType, bson.D{e("code", EURPalletCode)}, "mas.hut " + EURPalletCode, func() (bson.D, error) {
			return eurPallet(), nil
		}},
		{CollHUType, bson.D{e("code", PlasticBoxCode)}, "mas.hut " + PlasticBoxCode, func() (bson.D, error) {
			return plasticBox(), nil
		}},
		// After both types, which it names. Like them it comes back when
		// deleted: deactivate it instead.
		{CollHUStack, bson.D{e("upper", PlasticBoxCode), e("lower", EURPalletCode)}, "mas.hutstack " + PlasticBoxCode + " on " + EURPalletCode, func() (bson.D, error) {
			return bson.D{
				e("upper", PlasticBoxCode),
				e("lower", EURPalletCode),
				e("perLayer", int64(4)),  // 600 × 400 is a quarter of 1200 × 800
				e("maxLayers", int64(4)), // 4 × 400 mm within the load height of 1800 mm
				e("sameLayer", bson.A{}),
				e("active", true),
			}, nil
		}},
		{CollUser, bson.D{e("username", AdminUsername)}, "base.user " + AdminUsername, func() (bson.D, error) {
			hash, err := password.Hash(adminPassword)
			if err != nil {
				return nil, fmt.Errorf("hash admin password: %w", err)
			}
			return bson.D{
				e("username", AdminUsername),
				e("displayName", "Administrator"),
				e("passwordHash", hash),
				e("mustChangePassword", true),
				e("roles", bson.A{AdminRole}),
				e("warehouses", bson.A{AccessAll}),
				e("companies", bson.A{AccessAll}),
				e("active", true),
			}, nil
		}},
	}...)

	for _, st := range steps {
		created, err := s.insertIfMissing(ctx, st.coll, st.filter, st.doc)
		if err != nil {
			return res, fmt.Errorf("bootstrap %s: %w", st.label, err)
		}
		if created {
			res.Created = append(res.Created, st.label)
		}
	}

	var admin struct {
		PasswordHash string `bson:"passwordHash"`
	}
	err := s.db.Collection(CollUser).FindOne(ctx, bson.D{e("username", AdminUsername)},
		options.FindOne().SetProjection(bson.D{e("passwordHash", 1)})).Decode(&admin)
	if err != nil {
		return res, fmt.Errorf("read admin user: %w", err)
	}
	if res.AdminHasInitialPassword, err = password.Verify(adminPassword, admin.PasswordHash); err != nil {
		return res, fmt.Errorf("check admin password: %w", err)
	}

	for _, coll := range []string{CollCompany, CollWarehouse} {
		codes, err := s.withPlaceholderAddress(ctx, coll)
		if err != nil {
			return res, err
		}
		for _, c := range codes {
			res.PlaceholderAddress = append(res.PlaceholderAddress, coll+" "+c)
		}
	}
	return res, nil
}

// withPlaceholderAddress returns the codes of active documents in coll whose
// address is still the placeholder.
func (s *Store) withPlaceholderAddress(ctx context.Context, coll string) ([]string, error) {
	cur, err := s.db.Collection(coll).Find(ctx,
		bson.D{e("active", true), e("address.countryCode", PlaceholderCountry)},
		options.Find().SetProjection(bson.D{e("code", 1)}).SetSort(bson.D{e("code", 1)}))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", coll, err)
	}
	var docs []struct {
		Code string `bson:"code"`
	}
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("read %s: %w", coll, err)
	}
	codes := make([]string, len(docs))
	for i, d := range docs {
		codes[i] = d.Code
	}
	return codes, nil
}

// insertIfMissing inserts (versioned) the document from doc unless one
// matching filter exists. doc is called only when needed, so the costly
// password hash is not computed on every start. A concurrent insert of the
// same document is not an error: the unique index decides the winner.
func (s *Store) insertIfMissing(ctx context.Context, coll string, filter bson.D, doc func() (bson.D, error)) (bool, error) {
	n, err := s.db.Collection(coll).CountDocuments(ctx, filter, options.Count().SetLimit(1))
	if err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	d, err := doc()
	if err != nil {
		return false, err
	}
	if _, err := s.InsertVersioned(ctx, coll, d, ActorDad); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
