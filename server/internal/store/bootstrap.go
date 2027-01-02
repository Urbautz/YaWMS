package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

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
	// The Store-In selectors of the item types (seedItemTypeTree): goods
	// that are kept cooled, frozen, or secured for their value.
	CooledSelector    = "COOLED"
	FrozenSelector    = "FROZEN"
	HighValueSelector = "HIGHVALUE"
)

// DefaultCurrency is the currency of the own company created at the first
// start, and of companies from before base.company v3.
const DefaultCurrency = "EUR"

// seedSelectors are the selectors of the initial data, all Store-In, and the
// selector field each can be used on.
var seedSelectors = []struct {
	code, name, description string
	usableOn                []string
}{
	// The rack and the shelf, also of the locations (base.locationdefinition).
	{PalletRackSelector, "Pallet rack", "Store-In of handling unit types that go to the pallet rack (created by YaWMS at first start)",
		[]string{SelectorUse(CollHUType, "storeInSelector"), SelectorUse(CollLocationDefinition, "storeInSelector")}},
	{PickShelfSelector, "Picking shelf", "Store-In of handling unit types that go to the picking shelf (created by YaWMS at first start)",
		[]string{SelectorUse(CollHUType, "storeInSelector"), SelectorUse(CollLocationDefinition, "storeInSelector")}},
	{CooledSelector, "Cooled", "Store-In of goods kept cooled, e.g. at 2–8 °C (created by YaWMS at first start)",
		[]string{SelectorUse(CollItemType, "storeInSelector")}},
	{FrozenSelector, "Frozen", "Store-In of goods kept frozen, e.g. at −18 °C or below (created by YaWMS at first start)",
		[]string{SelectorUse(CollItemType, "storeInSelector")}},
	{HighValueSelector, "High value", "Store-In of goods of high value, kept in a secured area (created by YaWMS at first start)",
		[]string{SelectorUse(CollItemType, "storeInSelector")}},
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

// BootstrapResult reports what Bootstrap did, and the state of the initial
// data afterwards.
type BootstrapResult struct {
	Created []string // e.g. "base.role ADMIN"
	Updated []string // existing documents that got seeded values back
	DataStatus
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

// ErrNotInitialized: the database has no initial data yet (no base.config):
// Dad must run once with -init (Bootstrap).
var ErrNotInitialized = errors.New("the database has no initial data: start Dad once with -init (yawms dad -init)")

// Bootstrap writes the initial data, which is what `yawms dad -init` does: the
// system configuration, the device types WEB, FORKLIFT, PALLET_JACK and
// MANUAL, the languages of ISO 639-1 (seedLanguages), the countries of ISO
// 3166-1 (seedCountries), the ADMIN role, the own company, a first warehouse, the Store-In
// selectors PALLETRACK and PICKSHELF, the handling unit types EUR1 and PB6440
// with them and with the stacking of PB6440 on EUR1, the tree of item types
// (seedItemTypeTree), the plausibility rules (seedRules), the number ranges
// and workflows (numberRangeSteps, seedWorkflows), and the admin user.
//
// Missing documents are created. Existing ones get the seeded values of
// their seeded fields back; their other fields (own properties …) stay. What
// the admin enters is never overwritten: the system configuration, the own
// company and the first warehouse are only created, and the admin user keeps
// its password. Every write is versioned, so it gets a history entry.
//
// The own company is looked up by own: true and the first warehouse by "any
// warehouse exists", so renaming or recoding them does not bring back the
// originals. Both start with the placeholder address.
func Bootstrap(ctx context.Context, s *Store, opts BootstrapOptions) (BootstrapResult, error) {
	var res BootstrapResult
	adminPassword := opts.AdminPassword

	steps := []seedStep{
		{coll: CollConfig, filter: bson.D{e("_id", SystemConfigID)}, label: "base.config " + SystemConfigID, createOnly: true, doc: func() (bson.D, error) {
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
				e("logKeepGoodMinutes", DefaultLogKeepGoodMinutes),
				e("logKeepErrorMinutes", DefaultLogKeepErrorMinutes),
				e("logKeepChangeMinutes", DefaultLogKeepChangeMinutes),
			}, nil
		}},
		{coll: CollDeviceType, filter: bson.D{e("code", WebDeviceType)}, label: "base.devicetype " + WebDeviceType, doc: func() (bson.D, error) {
			return bson.D{
				e("code", WebDeviceType),
				e("name", "Web"),
				e("description", "Web client: browser on desktop, tablet or handheld; carries no load"),
				e("active", true),
			}, nil
		}},
	}
	for _, dt := range seedDeviceTypes {
		steps = append(steps, seedStep{coll: CollDeviceType, filter: bson.D{e("code", dt.code)}, label: "base.devicetype " + dt.code, doc: func() (bson.D, error) {
			return bson.D{
				e("code", dt.code),
				e("name", dt.name),
				e("description", dt.description),
				e("maxWeightKg", dt.maxWeightKg),
				e("active", true),
			}, nil
		}})
	}
	// A language keeps being active or not: admins deactivate those not used.
	for _, l := range seedLanguages {
		steps = append(steps, seedStep{coll: CollLanguage, filter: bson.D{e("code", l[0])}, label: "base.language " + l[0], keep: []string{"active"},
			doc: func() (bson.D, error) {
				return bson.D{e("code", l[0]), e("name", l[1]), e("active", true)}, nil
			}})
	}
	// After the languages, which they name. A country keeps being active or
	// not; one outside the customs unions loses a union an admin gave it.
	for _, c := range seedCountries {
		st := seedStep{coll: CollCountry, filter: bson.D{e("code", c.code)}, label: "base.country " + c.code, keep: []string{"active"},
			doc: func() (bson.D, error) {
				langs := bson.A{}
				for _, l := range c.languages {
					langs = append(langs, l)
				}
				d := bson.D{e("code", c.code), e("name", c.name), e("alpha3", c.alpha3), e("numericCode", c.numeric), e("languages", langs)}
				if c.union != "" {
					d = append(d, e("customsUnion", c.union))
				}
				return append(d, e("active", true)), nil
			}}
		if c.union == "" {
			st.unset = []string{"customsUnion"}
		}
		steps = append(steps, st)
	}
	// Before the handling unit types and item types, which name them.
	for _, sel := range seedSelectors {
		steps = append(steps, seedStep{coll: CollSelector, filter: bson.D{e("code", sel.code)}, label: "base.selector " + sel.code, doc: func() (bson.D, error) {
			return bson.D{
				e("code", sel.code),
				e("name", sel.name),
				e("description", sel.description),
				e("type", "storeIn"),
				e("usableOn", toA(sel.usableOn)),
			}, nil
		}})
	}
	steps = append(steps, []seedStep{
		{coll: CollRole, filter: bson.D{e("code", AdminRole)}, label: "base.role " + AdminRole, doc: func() (bson.D, error) {
			return bson.D{
				e("code", AdminRole),
				e("name", "Administrator"),
				e("description", "Full access (created by YaWMS at first start)"),
				e("permissions", bson.A{"*"}),
				e("allowedDeviceTypes", bson.A{WebDeviceType}),
			}, nil
		}},
		{coll: CollCompany, filter: bson.D{e("own", true)}, label: "base.company " + OwnCompanyCode, createOnly: true, doc: func() (bson.D, error) {
			return bson.D{
				e("code", OwnCompanyCode),
				e("name", "Own Company"),
				e("description", "The warehouse operator itself, for stock it owns (created by YaWMS at first start)"),
				e("own", true),
				e("address", PlaceholderAddress()),
				e("currency", DefaultCurrency),
				e("active", true),
			}, nil
		}},
		{coll: CollWarehouse, filter: bson.D{}, label: "base.warehouse " + FirstWarehouseCode, createOnly: true, doc: func() (bson.D, error) {
			return bson.D{
				e("code", FirstWarehouseCode),
				e("name", "Warehouse 1"),
				e("description", "Created by YaWMS at first start"),
				e("address", PlaceholderAddress()),
				e("active", true),
			}, nil
		}},
		{coll: CollHUType, filter: bson.D{e("code", EURPalletCode)}, label: "mas.hut " + EURPalletCode, doc: func() (bson.D, error) {
			return eurPallet(), nil
		}},
		{coll: CollHUType, filter: bson.D{e("code", PlasticBoxCode)}, label: "mas.hut " + PlasticBoxCode, doc: func() (bson.D, error) {
			return plasticBox(), nil
		}},
		// After both types, which it names.
		{coll: CollHUStack, filter: bson.D{e("upper", PlasticBoxCode), e("lower", EURPalletCode)}, label: "mas.hutstack " + PlasticBoxCode + " on " + EURPalletCode, doc: func() (bson.D, error) {
			return bson.D{
				e("upper", PlasticBoxCode),
				e("lower", EURPalletCode),
				e("perLayer", int64(4)),  // 600 × 400 is a quarter of 1200 × 800
				e("maxLayers", int64(4)), // 4 × 400 mm within the load height of 1800 mm
				e("sameLayer", bson.A{}),
				e("active", true),
			}, nil
		}},
	}...)
	// Each item type after its parent; a type at the top loses a parent an
	// admin gave it.
	for _, it := range seedItemTypes() {
		st := seedStep{coll: CollItemType, filter: bson.D{e("code", it.code)}, label: "mas.itemtype " + it.code, doc: func() (bson.D, error) {
			d := bson.D{e("code", it.code), e("description", it.description)}
			if it.parent != "" {
				d = append(d, e("parent", it.parent))
			}
			d = append(d, e("assignable", it.assignable))
			if len(it.storeIn) > 0 {
				d = append(d, e("storeInSelector", it.storeIn))
			}
			return d, nil
		}}
		if it.parent == "" {
			st.unset = []string{"parent"}
		}
		steps = append(steps, st)
	}
	steps = append(steps, ruleSteps()...)
	steps = append(steps, numberRangeSteps()...)
	steps = append(steps, workflowSteps()...)
	steps = append(steps, seedStep{coll: CollUser, filter: bson.D{e("username", AdminUsername)}, label: "base.user " + AdminUsername,
		keep: []string{"passwordHash", "mustChangePassword"}, doc: func() (bson.D, error) {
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
		}})

	for _, st := range steps {
		created, updated, err := s.seed(ctx, st)
		if err != nil {
			return res, fmt.Errorf("bootstrap %s: %w", st.label, err)
		}
		if created {
			res.Created = append(res.Created, st.label)
		}
		if updated {
			res.Updated = append(res.Updated, st.label)
		}
	}

	var err error
	res.DataStatus, err = CheckInitialData(ctx, s, adminPassword)
	return res, err
}

// DataStatus is the state of the initial data, which Dad reports at every
// start.
type DataStatus struct {
	// Initialized: Bootstrap has run (base.config exists).
	Initialized bool
	// AdminHasInitialPassword is true while the admin user still has the
	// initial password, which is publicly known when it is the default.
	AdminHasInitialPassword bool
	// PlaceholderAddress lists active companies and warehouses that still
	// have the placeholder address, e.g. "base.company OWN".
	PlaceholderAddress []string
}

// CheckInitialData reports the state of the initial data, changing nothing.
// adminPassword is the admin user's initial password.
func CheckInitialData(ctx context.Context, s *Store, adminPassword string) (DataStatus, error) {
	var st DataStatus
	n, err := s.db.Collection(CollConfig).CountDocuments(ctx, bson.D{e("_id", SystemConfigID)}, options.Count().SetLimit(1))
	if err != nil {
		return st, fmt.Errorf("read %s: %w", CollConfig, err)
	}
	if st.Initialized = n > 0; !st.Initialized {
		return st, nil
	}

	var admin struct {
		PasswordHash string `bson:"passwordHash"`
	}
	err = s.db.Collection(CollUser).FindOne(ctx, bson.D{e("username", AdminUsername)},
		options.FindOne().SetProjection(bson.D{e("passwordHash", 1)})).Decode(&admin)
	switch {
	case errors.Is(err, mongo.ErrNoDocuments): // deleted: no initial password to warn about
	case err != nil:
		return st, fmt.Errorf("read admin user: %w", err)
	default:
		if st.AdminHasInitialPassword, err = password.Verify(adminPassword, admin.PasswordHash); err != nil {
			return st, fmt.Errorf("check admin password: %w", err)
		}
	}

	for _, coll := range []string{CollCompany, CollWarehouse} {
		codes, err := s.withPlaceholderAddress(ctx, coll)
		if err != nil {
			return st, err
		}
		for _, c := range codes {
			st.PlaceholderAddress = append(st.PlaceholderAddress, coll+" "+c)
		}
	}
	return st, nil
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

// seedStep is one document of the initial data.
type seedStep struct {
	coll   string
	filter bson.D // finds the document
	label  string
	// doc returns the seeded document. It is called only when needed, so
	// nothing costly (the password hash) is computed without need.
	doc func() (bson.D, error)
	// createOnly: an existing document is never changed, it holds what the
	// admin entered.
	createOnly bool
	// keep are seeded fields that only a new document gets (a password).
	keep []string
	// unset are fields that an existing document loses.
	unset []string
}

// seed creates the document of st if none matches its filter, and else
// (unless createOnly) sets its seeded fields that differ from the seed and
// removes its unset ones; both versioned. A concurrent insert of the same
// document is not an error: the unique index decides the winner.
func (s *Store) seed(ctx context.Context, st seedStep) (created, updated bool, err error) {
	var cur bson.D
	err = s.db.Collection(st.coll).FindOne(ctx, st.filter).Decode(&cur)
	if errors.Is(err, mongo.ErrNoDocuments) {
		d, err := st.doc()
		if err != nil {
			return false, false, err
		}
		if _, err := s.InsertVersioned(ctx, st.coll, d, ActorDad); err != nil {
			if mongo.IsDuplicateKeyError(err) {
				return false, false, nil
			}
			return false, false, err
		}
		return true, false, nil
	}
	if err != nil || st.createOnly {
		return false, false, err
	}
	d, err := st.doc()
	if err != nil {
		return false, false, err
	}
	var set bson.D
	for _, f := range d {
		if f.Key == "_id" || slices.Contains(st.keep, f.Key) {
			continue
		}
		if same, err := sameValue(lookup(cur, f.Key), f.Value); err != nil {
			return false, false, fmt.Errorf("compare %s: %w", f.Key, err)
		} else if !same {
			set = append(set, f)
		}
	}
	var unset []string
	for _, k := range st.unset {
		if lookup(cur, k) != nil {
			unset = append(unset, k)
		}
	}
	if len(set) == 0 && len(unset) == 0 {
		return false, false, nil
	}
	if _, err := s.UpdateVersionedUnset(ctx, st.coll, lookup(cur, "_id"), versionOf(cur), set, unset, ActorDad); err != nil {
		return false, false, err
	}
	return false, true, nil
}

// sameValue reports whether a and b are stored the same: the same BSON,
// types included.
func sameValue(a, b any) (bool, error) {
	ba, err := bson.Marshal(bson.D{e("v", a)})
	if err != nil {
		return false, err
	}
	bb, err := bson.Marshal(bson.D{e("v", b)})
	if err != nil {
		return false, err
	}
	return bytes.Equal(ba, bb), nil
}
