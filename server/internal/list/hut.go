package list

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The lists of the master data of handling units (docs/DATA_MODEL.md,
// mas.hut and mas.hutstack): the handling unit types with their measures in
// mm and weights in mg, and which types go on or into which.

// Reasons of the checks of handling unit types.
const (
	// ReasonExceedsOutside: a measure of the load space is larger than the
	// outside measure.
	ReasonExceedsOutside = "exceedsOutside"
	// ReasonSameType: a stacking entry names the same type twice.
	ReasonSameType = "sameType"
	// ReasonNotOnLower: a type that shares the layer has no entry of its own
	// for the lower type.
	ReasonNotOnLower = "notOnLower"
)

// Load types of a handling unit type: where the goods go.
const (
	loadOnTop  = "onTop"
	loadInside = "inside"
)

// zeroDecimals: whole numbers in the stored unit (mm, mg), also when typed in
// another one.
var zeroDecimals = 0

// measureDims are the names and titles of length, width and height in mm.
var measureDims = []struct{ name, title string }{{"lengthMm", "length"}, {"widthMm", "width"}, {"heightMm", "height"}}

// measureFields are length, width and height in mm of the embedded object
// prefix, under the heading group; hidden unless shown.
func measureFields(prefix, group string, shown bool) []Field {
	var out []Field
	for _, d := range measureDims {
		out = append(out, Field{Name: prefix + "." + d.name, Title: group + " " + d.title, Type: TypeInt, Unit: "mm",
			Required: true, Positive: true, Decimals: &zeroDecimals, Group: group, Hidden: !shown})
	}
	return out
}

// optionalMeasureFields are measureFields that may be left out, all three
// together (checkMeasures): titled "<title> length" …, hidden, used only
// while the bool field shownIf is true (none: always).
func optionalMeasureFields(prefix, title, group, shownIf string) []Field {
	var out []Field
	for _, d := range measureDims {
		out = append(out, Field{Name: prefix + "." + d.name, Title: title + " " + d.title, Type: TypeInt, Unit: "mm",
			Positive: true, Decimals: &zeroDecimals, Group: group, Hidden: true, ShownIf: shownIf})
	}
	return out
}

// checkMeasures reports the missing measures of the embedded object prefix
// where it has some but not all three (ReasonIncomplete), in errs.
func checkMeasures(r Row, prefix string, errs map[string]string) {
	var missing []string
	for _, d := range measureDims {
		if _, ok := r[prefix+"."+d.name].(int64); !ok {
			missing = append(missing, prefix+"."+d.name)
		}
	}
	if len(missing) == len(measureDims) {
		return
	}
	for _, m := range missing {
		errs[m] = ReasonIncomplete
	}
}

// flexibleFields say which dimensions can be smaller than the stored measures.
func flexibleFields() []Field {
	var out []Field
	for _, d := range []string{"length", "width", "height"} {
		out = append(out, Field{Name: "flexible." + d, Title: "Flexible " + d, Type: TypeBool, Required: true, Default: false,
			Group: "Flexible", Hidden: true})
	}
	return out
}

func huTypeList() *List {
	return &List{
		ID:         store.CollHUType,
		Collection: store.CollHUType,
		Title:      "Handling unit types",
		Key:        "code",
		Label:      "name",
		Fields: fields(
			[]Field{codeField, nameField, descriptionField,
				{Name: "owner", Title: "Owner", Type: TypeString, MinLength: 1, MaxLength: 100, Hidden: true},
				{Name: "loadType", Title: "Load", Type: TypeChoice, Required: true, Default: loadInside, Options: []store.StatusValue{
					{Value: loadOnTop, Title: "On top"}, {Value: loadInside, Title: "Inside"}}},
			},
			measureFields("outside", "Outside", true),
			measureFields("loadSpace", "Load space", false),
			flexibleFields(),
			[]Field{
				{Name: "taraMg", Title: "Tara", Type: TypeInt, Unit: "mg", Required: true, Min: "0", Decimals: &zeroDecimals},
				{Name: "maxLoadMg", Title: "Max. load", Type: TypeInt, Unit: "mg", Required: true, Positive: true, Decimals: &zeroDecimals},
				{Name: "maxStack", Title: "Max. stack", Type: TypeInt, Required: true, Min: "1", Default: int64(1), Hidden: true},
				{Name: "deleteWhenEmpty", Title: "Delete when empty", Type: TypeBool, Required: true, Default: false, Hidden: true},
				{Name: "reusable", Title: "Reusable", Type: TypeBool, Required: true, Default: true, Hidden: true},
				selectorField("storeInSelector", "Store-In selector", store.CollHUType),
				activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "code"}},
		Search:      []string{"code", "name", "owner", "description"},
		Unique:      []string{"code"},
		References: []Reference{
			{Collection: store.CollHUStack, Field: "lower", Title: "Carries", List: store.CollHUStack},
			{Collection: store.CollHUStack, Field: "upper", Title: "Placed on", List: store.CollHUStack},
			{Collection: store.CollHUStack, Field: "sameLayer", Title: "Same layer", List: store.CollHUStack},
			{Collection: store.CollItemHUT, Field: "hut", Title: "Items", List: store.CollItemHUT},
		},
		verify: verifyHUType,
	}
}

func huStackList() *List {
	ref := func(name, title string) Field {
		return Field{Name: name, Title: title, Type: TypeCode, Required: true, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollHUType}
	}
	return &List{
		ID:         store.CollHUStack,
		Collection: store.CollHUStack,
		Title:      "HU type stacking",
		// No code of its own: an entry is the pair of upper and lower type.
		Key:   "upper",
		Label: "lower",
		Fields: fields(
			[]Field{
				ref("upper", "Upper type"),
				ref("lower", "Carrier"),
				{Name: "perLayer", Title: "Per layer", Type: TypeInt, Required: true, Min: "1"},
				{Name: "maxLayers", Title: "Max. layers", Type: TypeInt, Required: true, Min: "1"},
				{Name: "sameLayer", Title: "Same layer", Type: TypeCodes, RefersTo: store.CollHUType, Pattern: codePattern, MaxLength: 32,
					Default: []string{}},
				activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "lower"}, {Field: "upper"}},
		Search:      []string{"upper", "lower", "sameLayer"},
		// The pair is unique (index upper_lower_unique); a record made from
		// another starts without the lower type, for the same upper type on
		// another carrier.
		Unique: []string{"lower"},
		verify: verifyHUStack,
	}
}

// verifyHUType checks the load space against the outside measures: its
// length and width never exceed them, and inside also its height. On top the
// height is the load height above the unit.
func verifyHUType(_ context.Context, _ *mongo.Database, _ bson.ObjectID, r Row) (map[string]string, error) {
	errs := map[string]string{}
	dims := []string{"lengthMm", "widthMm"}
	if r["loadType"] == loadInside {
		dims = append(dims, "heightMm")
	}
	for _, d := range dims {
		load, okLoad := r["loadSpace."+d].(int64)
		out, okOut := r["outside."+d].(int64)
		if okLoad && okOut && load > out {
			errs["loadSpace."+d] = ReasonExceedsOutside
		}
	}
	return errs, nil
}

// verifyHUStack checks an entry of the stacking: two different types, each
// pair once, and the types that share the layer neither of them and each
// with an entry of its own for the lower type.
func verifyHUStack(ctx context.Context, db *mongo.Database, id bson.ObjectID, r Row) (map[string]string, error) {
	errs := map[string]string{}
	upper, _ := r["upper"].(string)
	lower, _ := r["lower"].(string)
	if upper == "" || lower == "" {
		return errs, nil // required: Validate reports it
	}
	if upper == lower {
		errs["lower"] = ReasonSameType
		return errs, nil
	}
	coll := db.Collection(store.CollHUStack)
	n, err := coll.CountDocuments(ctx, bson.D{{Key: "upper", Value: upper}, {Key: "lower", Value: lower}, {Key: "_id", Value: bson.D{{Key: "$ne", Value: id}}}})
	if err != nil {
		return nil, fmt.Errorf("count %s on %s: %w", upper, lower, err)
	}
	if n > 0 {
		errs["lower"] = ReasonDuplicate
		return errs, nil
	}
	same := rowCodes(r["sameLayer"])
	if slices.Contains(same, upper) || slices.Contains(same, lower) {
		errs["sameLayer"] = ReasonSameType
		return errs, nil
	}
	if len(same) == 0 {
		return errs, nil
	}
	n, err = coll.CountDocuments(ctx, bson.D{{Key: "lower", Value: lower}, {Key: "upper", Value: bson.D{{Key: "$in", Value: same}}}})
	if err != nil {
		return nil, fmt.Errorf("count same layer on %s: %w", lower, err)
	}
	if n < int64(len(same)) { // one entry per pair
		errs["sameLayer"] = ReasonNotOnLower
	}
	return errs, nil
}

// rowCodes returns the values of a codes field of a row.
func rowCodes(v any) []string {
	var out []string
	switch x := v.(type) {
	case []string:
		out = append(out, x...)
	case []any:
		for _, c := range x {
			if s, ok := c.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}
