package list

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The list of the items (docs/DATA_MODEL.md, mas.item): the master data of
// the goods of a company, by SKU, with their IDs, texts in several
// languages, weights and measures in mg and mm, customs data and values in
// the currency of the company. The data check status is a plain status for
// now: workflows will decide what it needs.

// Reasons of the checks of items.
const (
	// ReasonIncomplete: a measure is missing where the others are given.
	ReasonIncomplete = "incomplete"
	// ReasonBelowNet: the gross weight is less than the net weight.
	ReasonBelowNet = "belowNet"
)

// skuPattern is the pattern of the SKU, as in the schema file.
const skuPattern = `^\S(.*\S)?$`

// supplementaryUnits are the supplementary units of the EU Combined
// Nomenclature, in the order of its list of abbreviations.
var supplementaryUnits = []store.StatusValue{
	{Value: "p/st", Title: "p/st (number of items)"},
	{Value: "pa", Title: "pa (pairs)"},
	{Value: "100 p/st", Title: "100 p/st (hundred items)"},
	{Value: "1000 p/st", Title: "1000 p/st (thousand items)"},
	{Value: "kg", Title: "kg (kilogram)"},
	{Value: "g", Title: "g (gram)"},
	{Value: "l", Title: "l (litre)"},
	{Value: "l alc. 100 %", Title: "l alc. 100 % (litre pure alcohol)"},
	{Value: "m", Title: "m (metre)"},
	{Value: "m²", Title: "m² (square metre)"},
	{Value: "m³", Title: "m³ (cubic metre)"},
	{Value: "1000 m³", Title: "1000 m³ (thousand cubic metres)"},
	{Value: "ct/l", Title: "ct/l (carrying capacity in tonnes)"},
	{Value: "c/k", Title: "c/k (carats)"},
	{Value: "1000 kWh", Title: "1000 kWh (thousand kilowatt hours)"},
	{Value: "TJ", Title: "TJ (terajoule)"},
	{Value: "GT", Title: "GT (gross tonnage)"},
	{Value: "ce/el", Title: "ce/el (number of cells)"},
	{Value: "kg N", Title: "kg N (kilogram of nitrogen)"},
	{Value: "kg P2O5", Title: "kg P2O5 (kilogram of diphosphorus pentaoxide)"},
	{Value: "kg K2O", Title: "kg K2O (kilogram of potassium oxide)"},
	{Value: "kg H2O2", Title: "kg H2O2 (kilogram of hydrogen peroxide)"},
	{Value: "kg NaOH", Title: "kg NaOH (kilogram of sodium hydroxide)"},
	{Value: "kg KOH", Title: "kg KOH (kilogram of potassium hydroxide)"},
	{Value: "kg U", Title: "kg U (kilogram of uranium)"},
	{Value: "kg met.am.", Title: "kg met.am. (kilogram of methylamines)"},
	{Value: "kg 90 % sdt", Title: "kg 90 % sdt (kilogram 90 % dry substance)"},
	{Value: "GI F/S", Title: "GI F/S (gross grammes of fissile isotopes)"},
}

// customsFlags are the customs control flags: field name and title.
var customsFlags = [][2]string{
	{"dualUse", "Dual-use"},
	{"dangerousGoods", "Dangerous goods"},
	{"excise", "Excise"},
	{"cbam", "CBAM"},
	{"eudr", "EUDR"},
}

// itemValues are the values of an item: field name and title.
var itemValues = [][2]string{
	{"purchase", "Purchase value"},
	{"standard", "Standard value"},
	{"customs", "Customs value"},
	{"sales", "Sales value"},
	{"insurance", "Insurance value"},
}

func itemList() *List {
	weight := func(name, title string) Field {
		return Field{Name: name, Title: title, Type: TypeInt, Unit: "mg", Min: "0", Decimals: &zeroDecimals, Group: "Weights", Hidden: true}
	}
	measure := func(name, title string) Field {
		return Field{Name: name, Title: title, Type: TypeInt, Unit: "mm", Required: true, Positive: true, Decimals: &zeroDecimals}
	}
	var flags, values []Field
	for _, f := range customsFlags {
		flags = append(flags, Field{Name: "customs." + f[0], Title: f[1], Type: TypeBool, Required: true, Default: false,
			Group: "Customs control", Hidden: true})
	}
	for _, v := range itemValues {
		values = append(values, Field{Name: "values." + v[0], Title: v[1], Type: TypeNumber, Min: "0", CurrencyOf: "company",
			Group: "Values", Hidden: true})
	}
	return &List{
		ID:         store.CollItem,
		Collection: store.CollItem,
		Title:      "Items",
		Key:        "sku",
		Label:      "description",
		Fields: fields(
			[]Field{
				{Name: "company", Title: "Company", Type: TypeCode, Required: true, Immutable: true, Pattern: codePattern, MaxLength: 32,
					RefersTo: store.CollCompany},
				{Name: "sku", Title: "SKU", Type: TypeString, Required: true, Immutable: true, Pattern: skuPattern, MinLength: 1, MaxLength: 40},
				mltextField("description", "Description", 200, TypeString),
				withHidden(mltextField("description2", "Description 2", 1000, TypeString)),
				{Name: "gtin", Title: "EAN/GTIN", Type: TypeString, MinLength: 1, MaxLength: 20},
				{Name: "otherIds", Title: "Other IDs", Type: TypeRows, MaxRows: 50, Join: ":", Hidden: true, Fields: []Field{
					{Name: "type", Title: "Type", Type: TypeString, Required: true, MinLength: 1, MaxLength: 40},
					{Name: "value", Title: "Value", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100},
				}},
				// The values and rules come from the schema file (catalog.go).
				{Name: "dataStatus", Title: "Data check status", Type: TypeChoice, Required: true},
				{Name: "itemType", Title: "Item type", Type: TypeCode, Required: true, Default: "UNKNOWN", Pattern: codePattern, MaxLength: 32,
					RefersTo: store.CollItemType, targetFilter: bson.D{{Key: "assignable", Value: true}}},
				{Name: "abcClass", Title: "ABC class", Type: TypeChoice, Options: []store.StatusValue{
					{Value: "A", Title: "A"}, {Value: "B", Title: "B"}, {Value: "C", Title: "C"}, {Value: "obsolete", Title: "Obsolete"}}},
				weight("netWeightMg", "Net weight"),
				weight("grossWeightMg", "Gross weight"),
			},
			optionalMeasureFields("net", "Net", "Net measures", ""),
			optionalMeasureFields("gross", "Gross", "Gross measures", ""),
			[]Field{
				{Name: "thisSideUp", Title: "This side up", Type: TypeBool, Required: true, Default: false, Group: "Handling", Hidden: true},
				// Folded or nested, not both.
				{Name: "foldable", Title: "Foldable", Type: TypeBool, Required: true, Default: false, Group: "Folding", Hidden: true,
					Excludes: []string{"nestable", "container"}},
				{Name: "folded", Title: "Folded measures", Type: TypeRows, MaxRows: 10, Join: " × ", Group: "Folding", Hidden: true, ShownIf: "foldable",
					Fields: []Field{measure("lengthMm", "Length"), measure("widthMm", "Width"), measure("heightMm", "Height")}},
				{Name: "nestable", Title: "Can be stacked in itself", Type: TypeBool, Required: true, Default: false, Group: "Nesting", Hidden: true},
				{Name: "nestOverheadMm", Title: "Height overhead", Type: TypeInt, Unit: "mm", Min: "0", Decimals: &zeroDecimals,
					Group: "Nesting", Hidden: true, ShownIf: "nestable"},
				{Name: "container", Title: "Smaller items can be put in it", Type: TypeBool, Required: true, Default: false, Group: "Nesting", Hidden: true},
			},
			optionalMeasureFields("inner", "Inner", "Nesting", "container"),
			[]Field{
				{Name: "customs.commodityCode", Title: "Commodity code", Type: TypeString, Pattern: "^[0-9]{6,14}$", Group: "Customs", Hidden: true},
				{Name: "customs.supplementaryUnit", Title: "Supplementary unit", Type: TypeChoice, Options: supplementaryUnits, Group: "Customs", Hidden: true},
				{Name: "customs.supplementaryFactor", Title: "Supplementary unit factor", Type: TypeNumber, Positive: true, Group: "Customs", Hidden: true},
				{Name: "customs.description", Title: "Customs description", Type: TypeString, MinLength: 1, MaxLength: 512, Group: "Customs", Hidden: true},
				{Name: "customs.originCountry", Title: "Country of origin", Type: TypeCode, Pattern: countryPattern, MaxLength: 2, Group: "Customs", Hidden: true,
					RefersTo: store.CollCountry},
			},
			flags,
			values,
			standardFields,
		),
		DefaultSort: []Sort{{Field: "company"}, {Field: "sku"}},
		Search:      []string{"sku", "description", "gtin", "otherIds"},
		// With company: index company_sku_unique.
		Unique: []string{"sku"},
		References: []Reference{
			{Collection: store.CollItemHUT, Field: "sku", Title: "HU types", List: store.CollItemHUT, With: map[string]string{"company": "company"}},
		},
		Actions: []Action{assignHUTypesAction},
		verify:  verifyItem,
	}
}

// withHidden returns f hidden until the user adds it as a column.
func withHidden(f Field) Field {
	f.Hidden = true
	return f
}

// verifyItem checks an item as it would be saved: each set of measures all
// three or none, the gross weight not below the net weight, and the inner
// measures of a container within its own: the net ones, else the gross ones.
func verifyItem(_ context.Context, _ *mongo.Database, _ bson.ObjectID, r Row) (map[string]string, error) {
	errs := map[string]string{}
	for _, g := range []string{"net", "gross", "inner"} {
		checkMeasures(r, g, errs)
	}
	net, okNet := r["netWeightMg"].(int64)
	gross, okGross := r["grossWeightMg"].(int64)
	if okNet && okGross && gross < net {
		errs["grossWeightMg"] = ReasonBelowNet
	}
	outer := "net"
	if _, ok := r["net.lengthMm"].(int64); !ok {
		outer = "gross"
	}
	for _, d := range measureDims {
		in, okIn := r["inner."+d.name].(int64)
		out, okOut := r[outer+"."+d.name].(int64)
		if okIn && okOut && in > out && errs["inner."+d.name] == "" {
			errs["inner."+d.name] = ReasonExceedsOutside
		}
	}
	return errs, nil
}

// ReasonInUse: the value cannot change while other records depend on it,
// e.g. the currency of a company whose items have values.
const ReasonInUse = "inUse"

// verifyCompany refuses a change of the currency of a company while one of
// its items has a value: the values would silently be in another currency.
func verifyCompany(ctx context.Context, db *mongo.Database, id bson.ObjectID, r Row) (map[string]string, error) {
	errs := map[string]string{}
	if id.IsZero() {
		return errs, nil
	}
	var cur struct {
		Code     string `bson:"code"`
		Currency string `bson:"currency"`
	}
	err := db.Collection(store.CollCompany).FindOne(ctx, bson.D{{Key: "_id", Value: id}},
		options.FindOne().SetProjection(bson.D{{Key: "code", Value: 1}, {Key: "currency", Value: 1}})).Decode(&cur)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return errs, nil
	}
	if err != nil {
		return nil, fmt.Errorf("company %s: %w", id.Hex(), err)
	}
	if next, _ := r["currency"].(string); cur.Currency == "" || next == cur.Currency {
		return errs, nil
	}
	n, err := db.Collection(store.CollItem).CountDocuments(ctx, bson.D{
		{Key: "company", Value: cur.Code},
		{Key: "values", Value: bson.D{{Key: "$exists", Value: true}, {Key: "$ne", Value: bson.D{}}}},
	}, options.Count().SetLimit(1))
	if err != nil {
		return nil, fmt.Errorf("items of %s with values: %w", cur.Code, err)
	}
	if n > 0 {
		errs["currency"] = ReasonInUse
	}
	return errs, nil
}
