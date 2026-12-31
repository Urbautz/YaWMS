package list

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	locations "github.com/Urbautz/YaWMS/server/internal/location"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The lists of the locations (docs/DATA_MODEL.md, base.locationdefinition,
// base.locationranking, mas.locationgroup, mas.location; menu Topology): the
// definitions and rankings are typed in, the groups and locations created
// from them by the function "Create and update locations"
// (internal/location), which the workflow MAINTAIN_LOCATIONS also runs
// after every change.

var locationTypes = []store.StatusValue{
	{Value: "device", Title: "Device"},
	{Value: "buffer", Title: "Buffer"},
	{Value: "yard", Title: "Yard"},
	{Value: "dock", Title: "Dock"},
	{Value: "inbound", Title: "Inbound"},
	{Value: "transferManual", Title: "Transfer manual"},
	{Value: "transferAutomation", Title: "Transfer automation"},
	{Value: "palletRack", Title: "Pallet rack"},
	{Value: "pickingRack", Title: "Picking rack"},
	{Value: "automaticStorage", Title: "Automatic storage"},
	{Value: "packing", Title: "Packing"},
	{Value: "loading", Title: "Loading"},
}

var groupTypes = []store.StatusValue{
	{Value: locations.GroupMeasurements, Title: "Measurements"},
	{Value: locations.GroupDynamicWidth, Title: "Dynamic width group"},
	{Value: locations.GroupWeightLimit, Title: "Weight limit"},
	{Value: locations.GroupDeviceExclusive, Title: "Device exclusive"},
	{Value: locations.GroupOrganisational, Title: "Organisational"},
	{Value: locations.GroupCosting, Title: "Costing"},
}

var rankingTypes = []store.StatusValue{
	{Value: locations.RankABCA, Title: "ABC class A"},
	{Value: locations.RankABCB, Title: "ABC class B"},
	{Value: locations.RankABCC, Title: "ABC class C"},
	{Value: locations.RankInventory, Title: "Physical inventory count"},
	{Value: locations.RankPick, Title: "Pick order"},
}

const (
	dimensionNamePattern  = "^[A-Z]$"
	dimensionValuePattern = "^[A-Z0-9]{1,32}$"
	usernamePattern       = "^[a-z0-9][a-z0-9._@-]{0,63}$"
)

func warehouseRef(immutable bool) Field {
	return Field{Name: "warehouse", Title: "Warehouse", Type: TypeCode, Required: true, Immutable: immutable, Pattern: codePattern, MaxLength: 32,
		RefersTo: store.CollWarehouse}
}

func definitionRef(title string) Field {
	return Field{Name: "definition", Title: title, Type: TypeCode, Required: true, Immutable: true, Pattern: codePattern, MaxLength: 32,
		RefersTo: store.CollLocationDefinition}
}

func locationTypeField() Field {
	return Field{Name: "type", Title: "Type", Type: TypeChoice, Required: true, Default: "palletRack", Options: locationTypes}
}

// groupPropertyFields are the properties of the groups, each shown for its
// group type (shownIf: the field of the type, "" always).
func groupPropertyFields(shownIf string) []Field {
	for_ := func(t string) []string {
		if shownIf == "" {
			return nil
		}
		return []string{t}
	}
	mm := func(name, title, t string) Field {
		return Field{Name: name, Title: title, Type: TypeInt, Unit: "mm", Positive: true, Decimals: &zeroDecimals,
			ShownIf: shownIf, ShownFor: for_(t), Hidden: true}
	}
	return []Field{
		mm("lengthMm", "Length", locations.GroupMeasurements),
		mm("widthMm", "Width", locations.GroupMeasurements),
		mm("heightMm", "Height", locations.GroupMeasurements),
		mm("groupWidthMm", "Group width", locations.GroupDynamicWidth),
		{Name: "maxWeightMg", Title: "Weight limit", Type: TypeInt, Unit: "mg", Positive: true, Decimals: &zeroDecimals,
			ShownIf: shownIf, ShownFor: for_(locations.GroupWeightLimit), Hidden: true},
		{Name: "maxDevices", Title: "Devices allowed", Type: TypeInt, Min: "1", ShownIf: shownIf, ShownFor: for_(locations.GroupDeviceExclusive), Hidden: true},
		{Name: "responsibleUser", Title: "Responsible user", Type: TypeString, Pattern: usernamePattern, MaxLength: 64, Lowercase: true,
			ShownIf: shownIf, ShownFor: for_(locations.GroupOrganisational), Hidden: true, RefersTo: refersToUser(shownIf)},
		{Name: "costCenter", Title: "Cost center", Type: TypeString, MinLength: 1, MaxLength: 40,
			ShownIf: shownIf, ShownFor: for_(locations.GroupCosting), Hidden: true},
		{Name: "costValue", Title: "Cost value", Type: TypeNumber, Min: "0", ShownIf: shownIf, ShownFor: for_(locations.GroupCosting), Hidden: true},
	}
}

// refersToUser: the responsible user of a group names a user; that of a
// location is a copy of it.
func refersToUser(shownIf string) string {
	if shownIf == "" {
		return ""
	}
	return store.CollUser
}

// upsertLocationsAction is the function "Create and update locations" of
// the definitions.
var upsertLocationsAction = Action{Name: "upsertLocations", Title: "Create and update locations", Icon: "refresh", Multi: true, Reports: true,
	Right: auth.Write, run: upsertLocations}

func locationDefinitionList() *List {
	return &List{
		ID:         store.CollLocationDefinition,
		Collection: store.CollLocationDefinition,
		Title:      "Location definitions",
		Key:        "code",
		Label:      "description",
		Fields: fields(
			[]Field{codeField,
				{Name: "description", Title: "Description", Type: TypeText, MaxLength: 1000},
				warehouseRef(true),
				locationTypeField(),
				{Name: "dimensions", Title: "Dimensions", Type: TypeRows, Required: true, MaxRows: locations.MaxDimensions, Join: " ", Fields: []Field{
					{Name: "name", Title: "Name", Type: TypeCode, Required: true, Pattern: dimensionNamePattern, MaxLength: 1},
					{Name: "charset", Title: "Format", Type: TypeChoice, Required: true, Default: locations.CharsetNumeric, Options: []store.StatusValue{
						{Value: locations.CharsetNumeric, Title: "0-9"}, {Value: locations.CharsetAlpha, Title: "A-Z"}}},
					{Name: "from", Title: "From", Type: TypeCode, Required: true, Pattern: dimensionValuePattern, MaxLength: 32},
					{Name: "to", Title: "To", Type: TypeCode, Required: true, Pattern: dimensionValuePattern, MaxLength: 32},
				}},
				{Name: "format", Title: "Format", Type: TypeCode, Required: true, Pattern: "^[A-Z]{1,8}$", MaxLength: 8},
				{Name: "displayFormat", Title: "Display format", Type: TypeString, Required: true, MinLength: 1, MaxLength: 64},
				selectorField("storeInSelector", "Store-In selection", store.CollLocationDefinition),
				{Name: "checkCode", Title: "Check code", Type: TypeChoice, Required: true, Default: locations.CheckNum3, Options: []store.StatusValue{
					{Value: locations.CheckNum3, Title: "3-digit numeric"}, {Value: locations.CheckAlnum6, Title: "6-digit alphanumeric"}}},
				{Name: "exceptions", Title: "Exceptions", Type: TypeRows, MaxRows: 100, Join: " ", Hidden: true, Fields: []Field{
					{Name: "pattern", Title: "Pattern", Type: TypeCode, Required: true, Pattern: "^[A-Z0-9*]{1,32}$", MaxLength: 32},
				}},
				{Name: "derivedDimensions", Title: "Derived dimensions", Type: TypeRows, MaxRows: 100, Join: " ", Hidden: true, Fields: []Field{
					{Name: "name", Title: "Name", Type: TypeCode, Required: true, Pattern: dimensionNamePattern, MaxLength: 1},
					{Name: "of", Title: "Of", Type: TypeCode, Required: true, Pattern: dimensionNamePattern, MaxLength: 1},
					{Name: "from", Title: "From", Type: TypeCode, Required: true, Pattern: dimensionValuePattern, MaxLength: 32},
					{Name: "to", Title: "To", Type: TypeCode, Required: true, Pattern: dimensionValuePattern, MaxLength: 32},
					{Name: "value", Title: "Value", Type: TypeCode, Required: true, Pattern: dimensionValuePattern, MaxLength: 32},
				}},
				{Name: "groupPatterns", Title: "Group patterns", Type: TypeRows, MaxRows: 20, Join: " ", Hidden: true, Fields: []Field{
					{Name: "groupType", Title: "Group type", Type: TypeChoice, Required: true, Options: groupTypes},
					{Name: "groupBy", Title: "Group by", Type: TypeCode, Pattern: "^[A-Z]{1,8}$", MaxLength: 8},
				}},
				activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "warehouse"}, {Field: "code"}},
		Search:      []string{"code", "description", "warehouse"},
		Unique:      []string{"code"},
		References: []Reference{
			{Collection: store.CollLocationRanking, Field: "definition", Title: "Rankings", List: store.CollLocationRanking},
			{Collection: store.CollLocationGroup, Field: "definition", Title: "Location groups", List: store.CollLocationGroup},
			{Collection: store.CollLocation, Field: "definition", Title: "Locations", List: store.CollLocation},
		},
		Actions: []Action{upsertLocationsAction},
		verify:  verifyLocationDefinition,
	}
}

func locationRankingList() *List {
	return &List{
		ID:         store.CollLocationRanking,
		Collection: store.CollLocationRanking,
		Title:      "Location rankings",
		// No code of its own: a ranking is the definition and its type.
		Key:   "definition",
		Label: "rankingType",
		Fields: fields(
			[]Field{
				definitionRef("Definition"),
				// Of the definition (inherit), so that it is filtered by the warehouse.
				{Name: "warehouse", Title: "Warehouse", Type: TypeCode, Required: true, ReadOnly: true, Pattern: codePattern, MaxLength: 32,
					RefersTo: store.CollWarehouse},
				{Name: "rankingType", Title: "Ranking type", Type: TypeChoice, Required: true, Immutable: true, Options: rankingTypes},
				{Name: "description", Title: "Description", Type: TypeText, MaxLength: 1000, Hidden: true},
				{Name: "method", Title: "Method", Type: TypeChoice, Required: true, Default: locations.MethodSorting, Options: []store.StatusValue{
					{Value: locations.MethodSorting, Title: "Sorting"}, {Value: locations.MethodWeighted, Title: "Weighted"}}},
				{Name: "sorting", Title: "Sorting", Type: TypeRows, MaxRows: 8, Join: " ", ShownIf: "method", ShownFor: []string{locations.MethodSorting}, Fields: []Field{
					{Name: "dimension", Title: "Dimension", Type: TypeCode, Required: true, Pattern: dimensionNamePattern, MaxLength: 1},
					{Name: "min", Title: "Min", Type: TypeCode, Pattern: dimensionValuePattern, MaxLength: 32},
					{Name: "max", Title: "Max", Type: TypeCode, Pattern: dimensionValuePattern, MaxLength: 32},
					{Name: "desc", Title: "Descending", Type: TypeBool, Required: true, Default: false},
					{Name: "alternate", Title: "Alternate the next", Type: TypeBool, Default: false},
				}},
				{Name: "weighted", Title: "Weights", Type: TypeRows, MaxRows: 20, Join: " × ", ShownIf: "method", ShownFor: []string{locations.MethodWeighted}, Fields: []Field{
					{Name: "property", Title: "Property", Type: TypeString, Required: true, Pattern: "^[A-Za-z][A-Za-z0-9]{0,39}$", MaxLength: 40},
					{Name: "weight", Title: "Weight", Type: TypeInt, Required: true, Min: "-1000000", Max: "1000000"},
				}},
				activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "definition"}, {Field: "rankingType"}},
		Search:      []string{"definition", "description"},
		// With the definition: index definition_rankingType_unique.
		Unique:  []string{"rankingType"},
		verify:  verifyLocationRanking,
		inherit: rankingWarehouse,
	}
}

// rankingWarehouse gives a new ranking (set) the warehouse of its
// definition; the reference check has found the definition.
func rankingWarehouse(ctx context.Context, db *mongo.Database, set bson.D) (bson.D, error) {
	code, _ := lookup(set, "definition").(string)
	var def struct {
		Warehouse string `bson:"warehouse"`
	}
	err := db.Collection(store.CollLocationDefinition).FindOne(ctx, bson.D{{Key: "code", Value: code}},
		options.FindOne().SetProjection(bson.D{{Key: "warehouse", Value: 1}})).Decode(&def)
	if err != nil {
		return nil, fmt.Errorf("definition %s: %w", code, err)
	}
	set = slices.DeleteFunc(slices.Clone(set), func(e bson.E) bool { return e.Key == "warehouse" })
	return append(set, bson.E{Key: "warehouse", Value: def.Warehouse}), nil
}

func locationGroupList() *List {
	return &List{
		ID:         store.CollLocationGroup,
		Collection: store.CollLocationGroup,
		Title:      "Location groups",
		Key:        "code",
		Label:      "groupType",
		Fields: fields(
			[]Field{
				{Name: "code", Title: "Code", Type: TypeCode, Required: true, ReadOnly: true, Pattern: codePattern, MaxLength: 32},
				{Name: "warehouse", Title: "Warehouse", Type: TypeCode, Required: true, ReadOnly: true, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollWarehouse},
				{Name: "definition", Title: "Definition", Type: TypeCode, Required: true, ReadOnly: true, Pattern: codePattern, MaxLength: 32,
					RefersTo: store.CollLocationDefinition},
				{Name: "groupType", Title: "Group type", Type: TypeChoice, Required: true, ReadOnly: true, Options: groupTypes},
			},
			groupPropertyFields("groupType"),
			[]Field{{Name: "active", Title: "Active", Type: TypeBool, Required: true, ReadOnly: true}},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "code"}},
		Search:      []string{"code", "definition", "costCenter", "responsibleUser"},
		Unique:      []string{"code"},
		// Created by the function of the definitions; the properties are typed in.
		NoCreate: true,
		References: []Reference{
			// A sub-field: deletes check it; the detail panel cannot list it.
			{Collection: store.CollLocation, Field: "groups.group", Title: "Locations"},
		},
	}
}

func locationList() *List {
	props := groupPropertyFields("")
	for i := range props {
		props[i].Group = "From the groups"
	}
	rank := func(name, title string) Field {
		return Field{Name: "ranks." + name, Title: title, Type: TypeInt, Min: "1", Group: "Ranks", Hidden: true}
	}
	return &List{
		ID:         store.CollLocation,
		Collection: store.CollLocation,
		Title:      "Locations",
		Key:        "code",
		Label:      "displayCode",
		Fields: fields(
			[]Field{
				warehouseRef(true),
				{Name: "code", Title: "Location", Type: TypeCode, Required: true, Pattern: codePattern, MaxLength: 32},
				{Name: "displayCode", Title: "Display", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100},
				{Name: "checksum", Title: "Check code", Type: TypeString, Required: true, Pattern: "^[A-Z0-9]{3,6}$"},
				definitionRef("Definition"),
				locationTypeField(),
				{Name: "storeInSelector", Title: "Store-In selection", Type: TypeCodes, Pattern: codePattern, MaxLength: 32, Hidden: true},
				{Name: "dimensions", Title: "Dimensions", Type: TypeRows, Required: true, MaxRows: locations.MaxDimensions + locations.MaxDerived, Join: "=", Hidden: true, Fields: []Field{
					{Name: "name", Title: "Name", Type: TypeCode, Required: true, Pattern: dimensionNamePattern, MaxLength: 1},
					{Name: "value", Title: "Value", Type: TypeCode, Required: true, Pattern: dimensionValuePattern, MaxLength: 32},
				}},
				{Name: "groups", Title: "Groups", Type: TypeRows, Required: true, MaxRows: 20, Join: ": ", Hidden: true, Fields: []Field{
					{Name: "groupType", Title: "Group type", Type: TypeChoice, Required: true, Options: groupTypes},
					{Name: "group", Title: "Group", Type: TypeCode, Required: true, Pattern: codePattern, MaxLength: 32},
				}},
			},
			props,
			[]Field{
				rank(locations.RankABCA, "Rank ABC A"), rank(locations.RankABCB, "Rank ABC B"), rank(locations.RankABCC, "Rank ABC C"),
				rank(locations.RankInventory, "Rank inventory"), rank(locations.RankPick, "Rank pick"),
				activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "warehouse"}, {Field: "code"}},
		Search:      []string{"code", "displayCode", "definition"},
		// With the warehouse: index warehouse_code_unique.
		Unique: []string{"code"},
		// Written only by the function of the definitions.
		ReadOnly: true,
	}
}

// rowDefinition reads a definition from a row of its list (encoded).
func rowAs(r Row, out any) error {
	raw, err := bson.Marshal(map[string]any(r))
	if err != nil {
		return err
	}
	return bson.Unmarshal(raw, out)
}

// verifyLocationDefinition checks the dimensions, the formats, the
// exceptions and the group patterns of a definition (locations.Check).
func verifyLocationDefinition(_ context.Context, _ *mongo.Database, _ bson.ObjectID, r Row) (map[string]string, error) {
	var def locations.Definition
	if err := rowAs(r, &def); err != nil {
		return nil, fmt.Errorf("location definition: %w", err)
	}
	if len(def.Dimensions) == 0 {
		return nil, nil // required: Validate reports it
	}
	return def.Check(), nil
}

// verifyLocationRanking checks a ranking against its definition
// (locations.CheckRanking).
func verifyLocationRanking(ctx context.Context, db *mongo.Database, _ bson.ObjectID, r Row) (map[string]string, error) {
	var rk locations.Ranking
	if err := rowAs(r, &rk); err != nil {
		return nil, fmt.Errorf("location ranking: %w", err)
	}
	if rk.Definition == "" {
		return nil, nil
	}
	def, err := locations.LoadDefinition(ctx, db, rk.Definition)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil // the reference check reports it
	}
	if err != nil {
		return nil, err
	}
	return def.CheckRanking(rk), nil
}

// upsertLocations is the function "Create and update locations" of the
// definition id: its report says what it did.
func upsertLocations(ctx context.Context, en *Engine, id bson.ObjectID, _ int64, _ json.RawMessage, actor string) (string, error) {
	var d struct {
		Code string `bson:"code"`
	}
	err := en.s.DB().Collection(store.CollLocationDefinition).FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", store.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	res, err := locations.Upsert(ctx, en.s, d.Code, actor)
	if err != nil {
		return "", err
	}
	return res.String(), nil
}
