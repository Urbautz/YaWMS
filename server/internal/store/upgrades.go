package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/auth"
)

// UpgradeFunc migrates existing data of one collection. It runs when Dad
// raises the collection's recorded version, after the new validator is in
// place (so it must leave every document valid), with from = the version
// recorded before (0 = none). It must be idempotent: if Dad stops halfway,
// the same upgrade runs again on the next start.
//
// Changes to documents of versioned collections must go through
// s.UpdateVersioned (actor ActorDad), so they get a new version and a
// history entry like any other change.
type UpgradeFunc func(ctx context.Context, s *Store, from int) error

// upgrades holds the data migrations that a schema file change needs.
// Schema files cannot contain code, so migrations live here, keyed by
// collection name. Only add one when existing documents must change (a new
// required field, a rename, a removed field, an index that must be dropped).
var upgrades = map[string]UpgradeFunc{
	CollConfig:    upgradeConfig,
	CollUser:      upgradeUser,
	CollRole:      upgradeRole,
	CollDevice:    upgradeDevice,
	CollCustom:    upgradeCustom, // custom.go
	CollCompany:   upgradeCompany,
	CollWarehouse: requireAddress(CollWarehouse, 2),
	CollSelector:  upgradeSelector,
	CollHUType:    upgradeHUType,
	CollItem:      upgradeItem,
	CollRule:      upgradeRule, // rules.go
	// numberranges.go, workflows.go
	CollNumberRange:     upgradeNumberRange,
	CollWorkflow:        upgradeWorkflow,
	CollWorkflowStep:    upgradeWorkflowStep,
	CollWorkflowTrigger: upgradeWorkflowTrigger,
	CollWorkflowRun:     upgradeWorkflowRun,
	// commandhistory.go
	CollCommandHistory:     upgradeCommandHistory,
	CollLocationDefinition: upgradeLocationDefinition,
	CollLocationRanking:    upgradeLocationRanking,
}

// listRenames: the version from which each collection has the list names of
// formerNames renamed (renames.go), and where it keeps them. Each runs after
// the upgrade above of its collection (init).
var listRenames = []struct {
	v int
	r listRename
}{
	{6, listRename{coll: CollRole, fields: []string{"permissions"}, set: renamedStrings("permissions", currentPermission)}},
	{18, listRename{coll: CollUser, fields: []string{"favorites", "scratchpad", "listDefaults"}, set: renamedAll(
		renamedStrings("favorites", CurrentList), renamedInItems("scratchpad", "list", CurrentList), renamedInItems("listDefaults", "list", CurrentList))}},
	{4, listRename{coll: CollView, fields: []string{"list"}, set: renamedValue("list", CurrentList), filter: namedFormerly("list")}},
	{4, listRename{coll: CollComment, fields: []string{"list"}, set: renamedValue("list", CurrentList), filter: namedFormerly("list")}},
	{4, listRename{coll: CollDocument, fields: []string{"list"}, set: renamedValue("list", CurrentList), filter: namedFormerly("list")}},
	{6, listRename{coll: CollCommandHistory, fields: []string{"entries"}, set: renamedInItems("entries", "fn", CurrentList), plain: true}},
	{3, listRename{coll: CollRule, fields: []string{"collection", "when", "require"}, set: renamedAll(
		renamedValue("collection", CurrentList), renamedValue("when", currentConditionRefs), renamedValue("require", currentConditionRefs))}},
	{5, listRename{coll: CollSelector, fields: []string{"usableOn"}, set: renamedStrings("usableOn", currentListField)}},
	{9, listRename{coll: CollCustom, fields: []string{"collection", "properties"}, set: renamedAll(
		renamedValue("collection", CurrentList), renamedInItems("properties", "refersTo", CurrentList), renamedInItems("properties", "filter", currentConditionRefs))}},
	{7, listRename{coll: CollWorkflowStep, fields: []string{"list", "condition"}, set: renamedAll(
		renamedValue("list", CurrentList), renamedValue("condition", currentConditionRefs))}},
	{4, listRename{coll: CollWorkflowTrigger, fields: []string{"list", "when"}, set: renamedAll(
		renamedValue("list", CurrentList), renamedValue("when", currentConditionRefs))}},
	{6, listRename{coll: CollWorkflowRun, fields: []string{"list"}, set: renamedValue("list", CurrentList), filter: namedFormerly("list")}},
	{6, listRename{coll: CollWorkflowRunStep, fields: []string{"list"}, set: renamedValue("list", CurrentList), filter: namedFormerly("list")}},
}

func init() {
	for _, x := range listRenames {
		upgrades[x.r.coll] = renamingLists(upgrades[x.r.coll], x.v, x.r)
	}
}

// upgradeLocationDefinition
//
//	v1: the collection is new: the selectors of the rack and the shelf of
//	    the initial data can also be used on its storeInSelector.
//	v2: derivedDimensions: a change of them starts MAINTAIN_LOCATIONS too
//	    (its trigger LOCDEF_CHANGED watches them).
func upgradeLocationDefinition(ctx context.Context, s *Store, from int) error {
	if from == 1 {
		return watchDerivedDimensions(ctx, s)
	}
	if from > 0 {
		return nil
	}
	use := SelectorUse(CollLocationDefinition, "storeInSelector")
	var docs []struct {
		ID       bson.ObjectID `bson:"_id"`
		Version  int64         `bson:"version"`
		UsableOn []string      `bson:"usableOn"`
	}
	if err := findAll(ctx, s.db, CollSelector, bson.D{e("code", bson.D{e("$in", bson.A{PalletRackSelector, PickShelfSelector})}),
		e("usableOn", bson.D{e("$ne", use)})}, options.Find().SetProjection(bson.D{e("version", 1), e("usableOn", 1)}), &docs); err != nil {
		return err
	}
	for _, d := range docs {
		if _, err := s.UpdateVersioned(ctx, CollSelector, d.ID, d.Version, bson.D{e("usableOn", toA(append(d.UsableOn, use)))}, ActorDad); err != nil {
			return fmt.Errorf("selector %v: %w", d.ID, err)
		}
	}
	return nil
}

// upgradeLocationRanking
//
//	v3: warehouse: each ranking gets the warehouse of its definition.
func upgradeLocationRanking(ctx context.Context, s *Store, from int) error {
	if from == 0 || from >= 3 {
		return nil
	}
	var docs []struct {
		ID         bson.ObjectID `bson:"_id"`
		Version    int64         `bson:"version"`
		Definition string        `bson:"definition"`
	}
	if err := findAll(ctx, s.db, CollLocationRanking, bson.D{e("warehouse", bson.D{e("$exists", false)})},
		options.Find().SetProjection(bson.D{e("version", 1), e("definition", 1)}), &docs); err != nil {
		return err
	}
	for _, d := range docs {
		var def struct {
			Warehouse string `bson:"warehouse"`
		}
		if err := s.db.Collection(CollLocationDefinition).FindOne(ctx, bson.D{e("code", d.Definition)}).Decode(&def); err != nil {
			return fmt.Errorf("location ranking %v: definition %s: %w", d.ID, d.Definition, err)
		}
		if _, err := s.UpdateVersioned(ctx, CollLocationRanking, d.ID, d.Version, bson.D{e("warehouse", def.Warehouse)}, ActorDad); err != nil {
			return fmt.Errorf("location ranking %v: %w", d.ID, err)
		}
	}
	return nil
}

// watchDerivedDimensions adds derivedDimensions to the fields of the trigger
// LOCDEF_CHANGED of MAINTAIN_LOCATIONS, if it is there and does not have it.
func watchDerivedDimensions(ctx context.Context, s *Store) error {
	var docs []struct {
		ID      bson.ObjectID `bson:"_id"`
		Version int64         `bson:"version"`
		Fields  []string      `bson:"fields"`
	}
	if err := findAll(ctx, s.db, CollWorkflowTrigger, bson.D{e("code", "LOCDEF_CHANGED"), e("list", CollLocationDefinition),
		e("fields", bson.D{e("$ne", "derivedDimensions")})}, options.Find().SetProjection(bson.D{e("version", 1), e("fields", 1)}), &docs); err != nil {
		return err
	}
	for _, d := range docs {
		if _, err := s.UpdateVersioned(ctx, CollWorkflowTrigger, d.ID, d.Version, bson.D{e("fields", toA(append(d.Fields, "derivedDimensions")))}, ActorDad); err != nil {
			return fmt.Errorf("workflow trigger %v: %w", d.ID, err)
		}
	}
	return nil
}

// FormerNames returns the collections that had another name before, with
// that name (a copy of formerNames), e.g. for a test of the renames.
func FormerNames() map[string]string { return maps.Clone(formerNames) }

// formerNames maps collections to the name they had before. Dad renames them
// (renameCollection), together with their history, before anything else: the
// documents, their history and the indexes stay as they are.
var formerNames = map[string]string{
	CollView:               "base.view",
	CollComment:            "base.comment",
	CollDocument:           "base.document",
	fileBucket + ".files":  "base.file.files",
	fileBucket + ".chunks": "base.file.chunks",
	// The locations, into the area top (menu Topology).
	CollLocationDefinition: "base.locationdefinition",
	CollLocationRanking:    "base.locationranking",
	CollLocationGroup:      "mas.locationgroup",
	CollLocation:           "mas.location",
}

// upgradeSelector
//
//	v2: sorting and strategy go.
//	v3: usableOn, the selector fields the selector can be used on, replaces
//	    collections: a collection becomes all its selector fields
//	    (SelectorFields and the own properties of the type selector), one
//	    without any is left out. The index of collections goes.
//
// From v1 both at once: the v3 validator is in place, it refuses collections.
func upgradeSelector(ctx context.Context, s *Store, from int) error {
	if from == 0 || from >= 3 {
		return nil
	}
	custom, err := LoadCustom(ctx, s.db)
	if err != nil {
		return err
	}
	fieldsOf := func(coll string) []string {
		out := slices.Clone(SelectorFields[coll])
		for _, c := range custom {
			if c.Collection != coll {
				continue
			}
			for _, p := range c.Properties {
				if p.Type == PropSelector {
					out = append(out, FieldName(coll, p.Name))
				}
			}
		}
		return out
	}
	var docs []bson.D
	if err := findAll(ctx, s.db, CollSelector, bson.D{e("$or", bson.A{
		bson.D{e("usableOn", bson.D{e("$exists", false)})},
		bson.D{e("collections", bson.D{e("$exists", true)})},
		bson.D{e("sorting", bson.D{e("$exists", true)})},
		bson.D{e("strategy", bson.D{e("$exists", true)})},
	})}, options.Find().SetProjection(bson.D{e("version", 1), e("collections", 1), e("usableOn", 1)}), &docs); err != nil {
		return err
	}
	for _, d := range docs {
		usable := bson.A{}
		if u, ok := lookup(d, "usableOn").(bson.A); ok {
			usable = u
		}
		colls, _ := lookup(d, "collections").(bson.A)
		for _, c := range colls {
			coll, _ := c.(string)
			for _, f := range fieldsOf(coll) {
				if use := SelectorUse(coll, f); !slices.Contains(usable, any(use)) {
					usable = append(usable, use)
				}
			}
		}
		if _, err := s.UpdateVersionedUnset(ctx, CollSelector, lookup(d, "_id"), versionOf(d), bson.D{e("usableOn", usable)},
			[]string{"collections", "sorting", "strategy"}, ActorDad); err != nil {
			return fmt.Errorf("selector %v: %w", lookup(d, "_id"), err)
		}
	}
	return dropIndexIfExists(ctx, s.db, CollSelector, "collections")
}

// upgradeHUType
//
//	v3: the selectors of a type are a list (a code in v2); EUR1 and PB6440
//	    without any get theirs (seedStoreInSelectors), which Bootstrap
//	    creates where they are missing.
//	v4: huTypeSelector is renamed storeInSelector; its index goes.
func upgradeHUType(ctx context.Context, s *Store, from int) error {
	if from == 0 || from >= 4 {
		return nil
	}
	const old = "huTypeSelector"
	match := bson.A{bson.D{e(old, bson.D{e("$exists", true)})}}
	if from < 3 {
		seeded := bson.A{}
		for code := range seedStoreInSelectors {
			seeded = append(seeded, code)
		}
		match = append(match, bson.D{e("code", bson.D{e("$in", seeded)}),
			e(old, bson.D{e("$exists", false)}), e("storeInSelector", bson.D{e("$exists", false)})})
	}
	var docs []bson.D
	if err := findAll(ctx, s.db, CollHUType, bson.D{e("$or", match)},
		options.Find().SetProjection(bson.D{e("code", 1), e("version", 1), e(old, 1)}), &docs); err != nil {
		return err
	}
	for _, d := range docs {
		var sel bson.A
		switch v := lookup(d, old).(type) {
		case string:
			sel = bson.A{v}
		case bson.A:
			sel = v
		default: // a seeded type without selectors (v3)
			code, _ := lookup(d, "code").(string)
			sel = bson.A{seedStoreInSelectors[code]}
		}
		if _, err := s.UpdateVersionedUnset(ctx, CollHUType, lookup(d, "_id"), versionOf(d),
			bson.D{e("storeInSelector", sel)}, []string{old}, ActorDad); err != nil {
			return fmt.Errorf("handling unit type %v: %w", lookup(d, "_id"), err)
		}
	}
	return dropIndexIfExists(ctx, s.db, CollHUType, old)
}

// dropIndexIfExists drops the index name of coll, if it has one.
func dropIndexIfExists(ctx context.Context, db *mongo.Database, coll, name string) error {
	specs, err := db.Collection(coll).Indexes().ListSpecifications(ctx)
	if err != nil {
		return fmt.Errorf("indexes of %s: %w", coll, err)
	}
	for _, ix := range specs {
		if ix.Name == name {
			if err := db.Collection(coll).Indexes().DropOne(ctx, name); err != nil {
				return fmt.Errorf("drop index %s of %s: %w", name, coll, err)
			}
		}
	}
	return nil
}

// requireAddress is the upgrade for the version in which address became
// required: documents without one get the placeholder address (Dad warns
// until a real one is entered).
func requireAddress(coll string, version int) UpgradeFunc {
	return func(ctx context.Context, s *Store, from int) error {
		if from >= version {
			return nil
		}
		cur, err := s.db.Collection(coll).Find(ctx, bson.D{e("address", bson.D{e("$exists", false)})},
			options.Find().SetProjection(bson.D{e("version", 1)}))
		if err != nil {
			return err
		}
		var docs []bson.D
		if err := cur.All(ctx, &docs); err != nil {
			return err
		}
		for _, d := range docs {
			if _, err := s.UpdateVersioned(ctx, coll, lookup(d, "_id"), versionOf(d),
				bson.D{e("address", PlaceholderAddress())}, ActorDad); err != nil {
				return err
			}
		}
		return nil
	}
}

// upgradeCompany
//
//	v2: address required: companies without one get the placeholder address.
//	v3: currency required: companies without one get DefaultCurrency.
//
// Both in one change per company: the v3 validator is in place, it refuses
// a company that lacks either.
func upgradeCompany(ctx context.Context, s *Store, from int) error {
	if from >= 3 {
		return nil
	}
	var docs []bson.D
	if err := findAll(ctx, s.db, CollCompany, bson.D{e("$or", bson.A{
		bson.D{e("address", bson.D{e("$exists", false)})},
		bson.D{e("currency", bson.D{e("$exists", false)})},
	})}, options.Find().SetProjection(bson.D{e("version", 1), e("address", 1), e("currency", 1)}), &docs); err != nil {
		return err
	}
	for _, d := range docs {
		var set bson.D
		if lookup(d, "address") == nil {
			set = append(set, e("address", PlaceholderAddress()))
		}
		if lookup(d, "currency") == nil {
			set = append(set, e("currency", DefaultCurrency))
		}
		if _, err := s.UpdateVersioned(ctx, CollCompany, lookup(d, "_id"), versionOf(d), set, ActorDad); err != nil {
			return fmt.Errorf("company %v: %w", lookup(d, "_id"), err)
		}
	}
	return nil
}

// upgradeItem
//
//	v2: gtin is one text, no longer a list: an item keeps its first GTIN,
//	    the others become other IDs of type GTIN (up to the 50 other IDs
//	    an item can have); an empty list goes.
//	v3: thisSideUp, false.
//
// Both in one change of each item, as Dad: the validator of v3 refuses an
// item of v1 that only one of them changed.
func upgradeItem(ctx context.Context, s *Store, from int) error {
	if from >= 3 {
		return nil
	}
	var docs []struct {
		ID         bson.ObjectID `bson:"_id"`
		Version    int64         `bson:"version"`
		GTIN       any           `bson:"gtin"`
		OtherIDs   []bson.D      `bson:"otherIds"`
		ThisSideUp *bool         `bson:"thisSideUp"`
	}
	if err := findAll(ctx, s.db, CollItem, bson.D{e("$or", bson.A{
		bson.D{e("gtin", bson.D{e("$type", "array")})},
		bson.D{e("thisSideUp", bson.D{e("$exists", false)})},
	})}, options.Find().SetProjection(bson.D{e("version", 1), e("gtin", 1), e("otherIds", 1), e("thisSideUp", 1)}), &docs); err != nil {
		return err
	}
	for _, d := range docs {
		var set bson.D
		var unset []string
		if d.ThisSideUp == nil {
			set = append(set, e("thisSideUp", false))
		}
		if gtins, ok := d.GTIN.(bson.A); ok {
			if len(gtins) == 0 {
				unset = append(unset, "gtin")
			} else {
				set = append(set, e("gtin", gtins[0]))
			}
			if len(gtins) > 1 {
				ids := bson.A{}
				for _, x := range d.OtherIDs {
					ids = append(ids, x)
				}
				for _, g := range gtins[1:] {
					if len(ids) < 50 {
						ids = append(ids, bson.D{e("type", "GTIN"), e("value", g)})
					}
				}
				set = append(set, e("otherIds", ids))
			}
		}
		if _, err := s.UpdateVersionedUnset(ctx, CollItem, d.ID, d.Version, set, unset, ActorDad); err != nil {
			return fmt.Errorf("item %v: %w", d.ID, err)
		}
	}
	return nil
}

// upgradeConfig
//
//	v2: add createdAt (taken from updatedAt), remove updatedBy. (Written
//	    before history existed for base.config, hence not versioned.)
//	v3: add passwordMinLength (DefaultPasswordMinLength).
//	v5: add logKeepGoodMinutes and logKeepErrorMinutes (their defaults).
//	v6: add logKeepChangeMinutes (its default).
func upgradeConfig(ctx context.Context, s *Store, from int) error {
	if from < 2 {
		_, err := s.db.Collection(CollConfig).UpdateMany(ctx, bson.D{}, mongo.Pipeline{
			{e("$set", bson.D{e("createdAt", bson.D{e("$ifNull", bson.A{"$createdAt", "$updatedAt"})})})},
			{e("$unset", "updatedBy")},
		})
		if err != nil {
			return err
		}
	}
	if from >= 6 {
		return nil
	}
	// In one update: the validator requires all of them.
	var c bson.D
	err := s.db.Collection(CollConfig).FindOne(ctx, bson.D{e("_id", SystemConfigID)}).Decode(&c)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil // no base.config yet (Bootstrap creates it)
	}
	if err != nil {
		return err
	}
	var set bson.D
	for _, f := range []bson.E{
		e("passwordMinLength", DefaultPasswordMinLength),
		e("logKeepGoodMinutes", DefaultLogKeepGoodMinutes),
		e("logKeepErrorMinutes", DefaultLogKeepErrorMinutes),
		e("logKeepChangeMinutes", DefaultLogKeepChangeMinutes),
	} {
		if lookup(c, f.Key) == nil {
			set = append(set, f)
		}
	}
	if len(set) == 0 {
		return nil
	}
	_, err = s.UpdateVersioned(ctx, CollConfig, SystemConfigID, versionOf(c), set, ActorDad)
	return err
}

// upgradeUser v4: add the required warehouses and companies lists. Users with
// the ADMIN role get ["*"] (all), everybody else [] (none), so the upgrade
// never grants access that an administrator did not give.
func upgradeUser(ctx context.Context, s *Store, from int) error {
	if from >= 4 {
		return nil
	}
	cur, err := s.db.Collection(CollUser).Find(ctx, bson.D{e("$or", bson.A{
		bson.D{e("warehouses", bson.D{e("$exists", false)})},
		bson.D{e("companies", bson.D{e("$exists", false)})},
	})}, options.Find().SetProjection(bson.D{e("roles", 1), e("warehouses", 1), e("companies", 1), e("version", 1)}))
	if err != nil {
		return err
	}
	var users []bson.D
	if err := cur.All(ctx, &users); err != nil {
		return err
	}
	for _, u := range users {
		access := bson.A{}
		if roles, _ := lookup(u, "roles").(bson.A); slices.Contains(roles, any(AdminRole)) {
			access = bson.A{AccessAll}
		}
		var set bson.D
		for _, field := range []string{"warehouses", "companies"} {
			if lookup(u, field) == nil {
				set = append(set, e(field, access))
			}
		}
		if _, err := s.UpdateVersioned(ctx, CollUser, lookup(u, "_id"), versionOf(u), set, ActorDad); err != nil {
			return err
		}
	}
	return nil
}

// upgradeRole v3: permissions get a format (auth.PermissionPattern). Entries
// in another format never meant anything (there was no permission model),
// so they are removed, versioned, with a note in the log of the change.
func upgradeRole(ctx context.Context, s *Store, from int) error {
	if from >= 3 {
		return nil
	}
	cur, err := s.db.Collection(CollRole).Find(ctx, bson.D{},
		options.Find().SetProjection(bson.D{e("permissions", 1), e("version", 1)}))
	if err != nil {
		return err
	}
	var roles []bson.D
	if err := cur.All(ctx, &roles); err != nil {
		return err
	}
	for _, r := range roles {
		perms, _ := lookup(r, "permissions").(bson.A)
		keep := bson.A{}
		for _, p := range perms {
			if str, ok := p.(string); ok && auth.ValidPermission(str) {
				keep = append(keep, str)
			}
		}
		if len(keep) == len(perms) {
			continue
		}
		if _, err := s.UpdateVersioned(ctx, CollRole, lookup(r, "_id"), versionOf(r),
			bson.D{e("permissions", keep)}, ActorDad); err != nil {
			return fmt.Errorf("role %v: %w", lookup(r, "_id"), err)
		}
	}
	return nil
}

// upgradeDevice v3: status replaces active. A device that was active becomes
// parked; one that was not goes to maintenance, from where it can become
// parked or defective.
func upgradeDevice(ctx context.Context, s *Store, from int) error {
	if from >= 3 {
		return nil
	}
	var devices []bson.D
	if err := findAll(ctx, s.db, CollDevice, bson.D{e("status", bson.D{e("$exists", false)})},
		options.Find().SetProjection(bson.D{e("active", 1), e("version", 1)}), &devices); err != nil {
		return err
	}
	for _, d := range devices {
		status := DeviceMaintenance
		if active, _ := lookup(d, "active").(bool); active {
			status = DeviceParked
		}
		if _, err := s.UpdateVersionedUnset(ctx, CollDevice, lookup(d, "_id"), versionOf(d),
			bson.D{e("status", status)}, []string{"active"}, ActorDad); err != nil {
			return fmt.Errorf("device %v: %w", lookup(d, "_id"), err)
		}
	}
	return nil
}

// backfillHistory returns the upgrade for a <main>.history collection. When
// history recording starts (from = 0), it records the current state of every
// existing document as a "baseline" entry. Upserts on (docId, version) make
// it safe to run again.
func backfillHistory(main string, exclude []string) UpgradeFunc {
	return func(ctx context.Context, s *Store, from int) error {
		if from > 0 {
			return nil
		}
		db := s.db
		cur, err := db.Collection(main).Find(ctx, bson.D{})
		if err != nil {
			return err
		}
		defer cur.Close(ctx)

		hist := db.Collection(main + historySuffix)
		for cur.Next(ctx) {
			var doc bson.D
			if err := cur.Decode(&doc); err != nil {
				return err
			}
			id := lookup(doc, "_id")
			version := versionOf(doc)
			if version < 1 {
				version = 1
			}
			at := timeOf(lookup(doc, "updatedAt"))
			if at.IsZero() {
				at = nowMillis()
			}
			entry := historyEntry(id, version, "baseline", at, ActorDad, doc, exclude, nil)

			var onInsert bson.D // docId and version come from the filter
			for _, el := range entry {
				if el.Key != "docId" && el.Key != "version" {
					onInsert = append(onInsert, el)
				}
			}
			_, err := hist.UpdateOne(ctx,
				bson.D{e("docId", id), e("version", version)},
				bson.D{e("$setOnInsert", onInsert)},
				options.UpdateOne().SetUpsert(true))
			if err != nil {
				return fmt.Errorf("baseline for %v: %w", id, err)
			}
		}
		return cur.Err()
	}
}

func timeOf(v any) time.Time {
	switch t := v.(type) {
	case bson.DateTime:
		return t.Time().UTC()
	case time.Time:
		return t.UTC()
	}
	return time.Time{}
}
