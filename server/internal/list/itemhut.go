package list

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The handling unit types of the items (docs/DATA_MODEL.md, mas.itemhut):
// which types an item goes on or into, with how many pieces at most and how
// they are placed. The item's function "Assign handling unit types" sets
// them all at once, calculating the max. quantity where asked (fit.go).

// maxAssignRows bounds the rows of one assignment.
const maxAssignRows = 500

var codeRegexp = regexp.MustCompile(codePattern)

func itemHUTList() *List {
	return &List{
		ID:         store.CollItemHUT,
		Collection: store.CollItemHUT,
		Title:      "Item HU types",
		// No code of its own: an entry is the item (company and SKU) and the type.
		Key:       "sku",
		Label:     "hut",
		KeyFields: []string{"sku", "hut"},
		Fields: fields(
			[]Field{
				{Name: "company", Title: "Company", Type: TypeCode, Required: true, Immutable: true, Pattern: codePattern, MaxLength: 32,
					RefersTo: store.CollCompany},
				{Name: "sku", Title: "SKU", Type: TypeString, Required: true, Immutable: true, Pattern: skuPattern, MinLength: 1, MaxLength: 40},
				{Name: "hut", Title: "HU type", Type: TypeCode, Required: true, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollHUType},
				{Name: "maxQty", Title: "Max. quantity", Type: TypeInt, Required: true, Min: "1"},
				// Set by the item's function; a quantity typed in is not calculated.
				{Name: "calculated", Title: "Calculated", Type: TypeBool, ReadOnly: true},
				{Name: "pattern", Title: "Pattern", Type: TypeText, MinLength: 1, MaxLength: maxPatternLen},
				activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "company"}, {Field: "sku"}, {Field: "hut"}},
		Search:      []string{"sku", "hut", "pattern"},
		// With company and SKU: index company_sku_hut_unique.
		Unique:  []string{"hut"},
		verify:  verifyItemHUT,
		onSave:  notCalculated,
		Actions: []Action{recalculateAction},
	}
}

// recalculateAction is the function "Recalculate max. quantity" of the
// entries, run on each one selected: a calculated entry gets the quantity
// and the pattern the calculation gives now; one typed in stays as it is.
var recalculateAction = Action{Name: "recalculate", Title: "Recalculate max. quantity", Icon: "calculate", Multi: true,
	Right: auth.Write, run: recalculateItemHUT}

// recalculateItemHUT recalculates the entry id, at version, if it is
// calculated; it is written only if the quantity or the pattern changes.
// Errors: store.ErrNotFound, store.ErrVersionConflict, *ValidationError
// (sku or hut: noReference; maxQty: ReasonNoMeasures, ReasonDoesNotFit).
func recalculateItemHUT(ctx context.Context, en *Engine, id bson.ObjectID, version int64, _ json.RawMessage, actor string) (string, error) {
	db := en.s.DB()
	var e itemHUTDoc
	err := db.Collection(store.CollItemHUT).FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&e)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", store.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("item HU type %s: %w", id.Hex(), err)
	}
	if e.Version != version {
		return "", store.ErrVersionConflict
	}
	if !e.Calculated {
		return "", nil
	}
	var item itemFitDoc
	err = db.Collection(store.CollItem).FindOne(ctx, bson.D{{Key: "company", Value: e.Company}, {Key: "sku", Value: e.SKU}}).Decode(&item)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", &ValidationError{Fields: map[string]string{"sku": ReasonNoReference}}
	}
	if err != nil {
		return "", fmt.Errorf("item %s %s: %w", e.Company, e.SKU, err)
	}
	var hut hutFitDoc
	err = db.Collection(store.CollHUType).FindOne(ctx, bson.D{{Key: "code", Value: e.HUT}}).Decode(&hut)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", &ValidationError{Fields: map[string]string{"hut": ReasonNoReference}}
	}
	if err != nil {
		return "", fmt.Errorf("handling unit type %s: %w", e.HUT, err)
	}
	res := calcMaxQty(item.fit(), fitSpace{Space: hut.LoadSpace.box(), MaxLoadMg: hut.MaxLoadMg})
	if res.Reason != "" {
		return "", &ValidationError{Fields: map[string]string{"maxQty": res.Reason}}
	}
	var set bson.D
	if e.MaxQty != res.Qty {
		set = append(set, bson.E{Key: "maxQty", Value: res.Qty})
	}
	if e.Pattern != res.Pattern {
		set = append(set, bson.E{Key: "pattern", Value: res.Pattern})
	}
	if len(set) == 0 {
		return "", nil
	}
	_, err = en.s.UpdateVersioned(ctx, store.CollItemHUT, id, version, set, actor)
	return "", err
}

// notCalculated is the onSave of mas.itemhut: a new entry, or a changed
// quantity or type, is not calculated.
func notCalculated(ch Changes, create bool) Changes {
	if create || hasKey(ch.Set, "maxQty") || hasKey(ch.Set, "hut") {
		ch.Set = append(slices.DeleteFunc(ch.Set, func(e bson.E) bool { return e.Key == "calculated" }), bson.E{Key: "calculated", Value: false})
	}
	return ch
}

// verifyItemHUT checks an entry: its item exists (company and SKU, which no
// reference field can check together), and the item has the type once.
func verifyItemHUT(ctx context.Context, db *mongo.Database, id bson.ObjectID, r Row) (map[string]string, error) {
	errs := map[string]string{}
	company, _ := r["company"].(string)
	sku, _ := r["sku"].(string)
	hut, _ := r["hut"].(string)
	if company == "" || sku == "" {
		return errs, nil // required: Validate reports it
	}
	n, err := db.Collection(store.CollItem).CountDocuments(ctx, bson.D{{Key: "company", Value: company}, {Key: "sku", Value: sku}},
		options.Count().SetLimit(1))
	if err != nil {
		return nil, fmt.Errorf("item %s %s: %w", company, sku, err)
	}
	if n == 0 {
		errs["sku"] = ReasonNoReference
		return errs, nil
	}
	if hut == "" {
		return errs, nil
	}
	n, err = db.Collection(store.CollItemHUT).CountDocuments(ctx, bson.D{{Key: "company", Value: company}, {Key: "sku", Value: sku},
		{Key: "hut", Value: hut}, {Key: "_id", Value: bson.D{{Key: "$ne", Value: id}}}}, options.Count().SetLimit(1))
	if err != nil {
		return nil, fmt.Errorf("item HU types of %s %s: %w", company, sku, err)
	}
	if n > 0 {
		errs["hut"] = ReasonDuplicate
	}
	return errs, nil
}

// assignHUTypesAction is the item's function "Assign handling unit types":
// it needs write on mas.itemhut, where it writes.
var assignHUTypesAction = Action{Name: "assignHUTypes", Title: "Assign handling unit types", Icon: "pallet", Dialog: "assignHUTypes",
	Right: auth.Write, RightOn: store.CollItemHUT, prepare: prepareAssignHUTypes, run: assignHUTypes}

// AssignHUType is a handling unit type the dialog offers.
type AssignHUType struct {
	Code   string `json:"code" bson:"code"`
	Name   string `json:"name" bson:"name"`
	Active bool   `json:"active" bson:"active"`
}

// AssignEntry is a handling unit type the item has (mas.itemhut).
type AssignEntry struct {
	ID         string `json:"id"`
	Version    int64  `json:"version"`
	HUT        string `json:"hut"`
	MaxQty     int64  `json:"maxQty"`
	Calculated bool   `json:"calculated"`
	Pattern    string `json:"pattern,omitempty"`
}

// AssignData is what the dialog shows: the active handling unit types (and
// inactive ones the item has), by code, and the item's entries.
type AssignData struct {
	HUTypes []AssignHUType `json:"huTypes"`
	Entries []AssignEntry  `json:"entries"`
}

// itemHUTDoc is an entry of mas.itemhut as stored.
type itemHUTDoc struct {
	ID         bson.ObjectID `bson:"_id"`
	Version    int64         `bson:"version"`
	Company    string        `bson:"company"`
	SKU        string        `bson:"sku"`
	HUT        string        `bson:"hut"`
	MaxQty     int64         `bson:"maxQty"`
	Calculated bool          `bson:"calculated"`
	Pattern    string        `bson:"pattern"`
}

// itemEntries returns the entries of the item company/sku.
func itemEntries(ctx context.Context, db *mongo.Database, company, sku string) ([]itemHUTDoc, error) {
	cur, err := db.Collection(store.CollItemHUT).Find(ctx, bson.D{{Key: "company", Value: company}, {Key: "sku", Value: sku}},
		options.Find().SetSort(bson.D{{Key: "hut", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("item HU types of %s %s: %w", company, sku, err)
	}
	var out []itemHUTDoc
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("item HU types of %s %s: %w", company, sku, err)
	}
	return out, nil
}

// prepareAssignHUTypes gives the dialog of the item row its data.
func prepareAssignHUTypes(ctx context.Context, en *Engine, row Row) (any, error) {
	company, _ := row["company"].(string)
	sku, _ := row["sku"].(string)
	db := en.s.DB()
	entries, err := itemEntries(ctx, db, company, sku)
	if err != nil {
		return nil, err
	}
	data := AssignData{HUTypes: []AssignHUType{}, Entries: []AssignEntry{}}
	assigned := bson.A{}
	for _, e := range entries {
		data.Entries = append(data.Entries, AssignEntry{ID: e.ID.Hex(), Version: e.Version, HUT: e.HUT, MaxQty: e.MaxQty,
			Calculated: e.Calculated, Pattern: e.Pattern})
		assigned = append(assigned, e.HUT)
	}
	cur, err := db.Collection(store.CollHUType).Find(ctx, bson.D{{Key: "$or", Value: bson.A{
		bson.D{{Key: "active", Value: bson.D{{Key: "$ne", Value: false}}}},
		bson.D{{Key: "code", Value: bson.D{{Key: "$in", Value: assigned}}}},
	}}}, options.Find().SetSort(bson.D{{Key: "code", Value: 1}}).
		SetProjection(bson.D{{Key: "code", Value: 1}, {Key: "name", Value: 1}, {Key: "active", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("handling unit types: %w", err)
	}
	if err := cur.All(ctx, &data.HUTypes); err != nil {
		return nil, fmt.Errorf("handling unit types: %w", err)
	}
	return data, nil
}

// AssignRow is a handling unit type the user ticked: an entry the item has
// (ID, at Version), or a new one. Either Calculate, or MaxQty.
type AssignRow struct {
	ID        string `json:"id,omitempty"`
	Version   int64  `json:"version,omitempty"`
	HUT       string `json:"hut"`
	Calculate bool   `json:"calculate"`
	MaxQty    *int64 `json:"maxQty,omitempty"`
	Pattern   string `json:"pattern,omitempty"`
}

// AssignRemoved is an entry the user unticked: deleted if still at Version.
type AssignRemoved struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

// AssignParams are the parameters of "Assign handling unit types": the
// entries the item has afterwards (Rows), and those it no longer has.
type AssignParams struct {
	Rows    []AssignRow     `json:"rows"`
	Removed []AssignRemoved `json:"removed"`
}

// itemFitDoc is what the calculation uses of an item.
type itemFitDoc struct {
	Company        string        `bson:"company"`
	SKU            string        `bson:"sku"`
	ThisSideUp     bool          `bson:"thisSideUp"`
	Gross          *measuresDoc  `bson:"gross"`
	Net            *measuresDoc  `bson:"net"`
	Foldable       bool          `bson:"foldable"`
	Folded         []measuresDoc `bson:"folded"`
	Nestable       bool          `bson:"nestable"`
	NestOverheadMm *int64        `bson:"nestOverheadMm"`
	GrossWeightMg  *int64        `bson:"grossWeightMg"`
	NetWeightMg    *int64        `bson:"netWeightMg"`
}

type measuresDoc struct {
	LengthMm int64 `bson:"lengthMm"`
	WidthMm  int64 `bson:"widthMm"`
	HeightMm int64 `bson:"heightMm"`
}

func (m *measuresDoc) box() box {
	if m == nil {
		return box{}
	}
	return box{m.LengthMm, m.WidthMm, m.HeightMm}
}

// fit is what of the item the calculation uses: the gross measures, else
// the net ones; the gross weight, else the net one.
func (d itemFitDoc) fit() fitItem {
	it := fitItem{Measures: d.Gross.box(), Gross: true, ThisSideUp: d.ThisSideUp}
	if !it.Measures.valid() {
		it.Measures, it.Gross = d.Net.box(), false
	}
	if d.Foldable {
		for i := range d.Folded {
			it.Folded = append(it.Folded, d.Folded[i].box())
		}
	}
	if d.Nestable && d.NestOverheadMm != nil {
		it.Nest, it.NestOverheadMm = true, *d.NestOverheadMm
	}
	switch {
	case d.GrossWeightMg != nil && *d.GrossWeightMg > 0:
		it.WeightMg = *d.GrossWeightMg
	case d.NetWeightMg != nil:
		it.WeightMg = *d.NetWeightMg
	}
	return it
}

// hutFitDoc is what the calculation uses of a handling unit type.
type hutFitDoc struct {
	Code      string      `bson:"code"`
	Active    bool        `bson:"active"`
	LoadSpace measuresDoc `bson:"loadSpace"`
	MaxLoadMg int64       `bson:"maxLoadMg"`
}

// assignHUTypes runs "Assign handling unit types" on the item id: it
// checks the rows, calculates where asked, and writes the new, changed and
// removed entries in one transaction. Errors: *ValidationError at
// rows.<i>.<field> (reasons: required, tooSmall, tooLong, duplicate,
// noReference, filtered for an inactive type, ReasonNoMeasures,
// ReasonDoesNotFit), store.ErrVersionConflict if the entries changed since
// the dialog read them.
func assignHUTypes(ctx context.Context, en *Engine, id bson.ObjectID, _ int64, raw json.RawMessage, actor string) (string, error) {
	var p AssignParams
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil || len(p.Rows)+len(p.Removed) > maxAssignRows {
		return "", &ValidationError{Fields: map[string]string{"rows": ReasonInvalid}}
	}
	db := en.s.DB()
	var item itemFitDoc
	err := db.Collection(store.CollItem).FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&item)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", store.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("item %s: %w", id.Hex(), err)
	}

	// The rows as they are, then the types they name.
	errs := map[string]string{}
	at := func(i int, field string) string { return fmt.Sprintf("rows.%d.%s", i, field) }
	codes := bson.A{}
	for i := range p.Rows {
		r := &p.Rows[i]
		r.Pattern = strings.TrimSpace(r.Pattern)
		switch {
		case !codeRegexp.MatchString(r.HUT):
			errs[at(i, "hut")] = ReasonPattern
			continue
		case slices.ContainsFunc(p.Rows[:i], func(o AssignRow) bool { return o.HUT == r.HUT }):
			errs[at(i, "hut")] = ReasonDuplicate
			continue
		}
		codes = append(codes, r.HUT)
		if r.Calculate {
			continue
		}
		switch {
		case r.MaxQty == nil:
			errs[at(i, "maxQty")] = ReasonRequired
		case *r.MaxQty < 1:
			errs[at(i, "maxQty")] = ReasonTooSmall
		}
		if len([]rune(r.Pattern)) > maxPatternLen {
			errs[at(i, "pattern")] = ReasonTooLongText
		}
	}
	var huts []hutFitDoc
	cur, err := db.Collection(store.CollHUType).Find(ctx, bson.D{{Key: "code", Value: bson.D{{Key: "$in", Value: codes}}}})
	if err != nil {
		return "", fmt.Errorf("handling unit types: %w", err)
	}
	if err := cur.All(ctx, &huts); err != nil {
		return "", fmt.Errorf("handling unit types: %w", err)
	}
	entries, err := itemEntries(ctx, db, item.Company, item.SKU)
	if err != nil {
		return "", err
	}
	byID := map[string]itemHUTDoc{}
	for _, e := range entries {
		byID[e.ID.Hex()] = e
	}

	// What each row makes of its entry.
	type want struct {
		qty        int64
		calculated bool
		pattern    string
	}
	wants := make([]want, len(p.Rows))
	for i, r := range p.Rows {
		if errs[at(i, "hut")] != "" {
			continue
		}
		k := slices.IndexFunc(huts, func(h hutFitDoc) bool { return h.Code == r.HUT })
		if k < 0 {
			errs[at(i, "hut")] = ReasonNoReference
			continue
		}
		if !huts[k].Active && r.ID == "" {
			errs[at(i, "hut")] = ReasonFiltered // only an entry it already has
			continue
		}
		if !r.Calculate {
			if r.MaxQty != nil {
				wants[i] = want{qty: *r.MaxQty, pattern: r.Pattern}
			}
			continue
		}
		res := calcMaxQty(item.fit(), fitSpace{Space: huts[k].LoadSpace.box(), MaxLoadMg: huts[k].MaxLoadMg})
		if res.Reason != "" {
			errs[at(i, "calculate")] = res.Reason
			continue
		}
		wants[i] = want{qty: res.Qty, calculated: true, pattern: res.Pattern}
	}
	if len(errs) > 0 {
		return "", &ValidationError{Fields: errs}
	}

	// Every entry the item has is named once: kept (a row) or removed.
	var ops []store.VersionedOp
	named := map[string]bool{}
	for i, r := range p.Rows {
		w := wants[i]
		if r.ID == "" {
			doc := bson.D{{Key: "company", Value: item.Company}, {Key: "sku", Value: item.SKU}, {Key: "hut", Value: r.HUT},
				{Key: "maxQty", Value: w.qty}, {Key: "calculated", Value: w.calculated}}
			if w.pattern != "" {
				doc = append(doc, bson.E{Key: "pattern", Value: w.pattern})
			}
			ops = append(ops, store.VersionedOp{Coll: store.CollItemHUT, Insert: append(doc, bson.E{Key: "active", Value: true})})
			continue
		}
		e, ok := byID[r.ID]
		if !ok || named[r.ID] || e.HUT != r.HUT || e.Version != r.Version {
			return "", store.ErrVersionConflict
		}
		named[r.ID] = true
		var set bson.D
		var unset []string
		if e.MaxQty != w.qty {
			set = append(set, bson.E{Key: "maxQty", Value: w.qty})
		}
		if e.Calculated != w.calculated {
			set = append(set, bson.E{Key: "calculated", Value: w.calculated})
		}
		switch {
		case w.pattern != "" && w.pattern != e.Pattern:
			set = append(set, bson.E{Key: "pattern", Value: w.pattern})
		case w.pattern == "" && e.Pattern != "":
			unset = append(unset, "pattern")
		}
		if len(set) > 0 || len(unset) > 0 {
			ops = append(ops, store.VersionedOp{Coll: store.CollItemHUT, ID: e.ID, Version: e.Version, Set: set, Unset: unset})
		}
	}
	for _, r := range p.Removed {
		e, ok := byID[r.ID]
		if !ok || named[r.ID] || e.Version != r.Version {
			return "", store.ErrVersionConflict
		}
		named[r.ID] = true
		ops = append(ops, store.VersionedOp{Coll: store.CollItemHUT, ID: e.ID, Version: e.Version, Delete: true})
	}
	if len(named) != len(entries) {
		return "", store.ErrVersionConflict // one was added meanwhile
	}
	if err := en.s.WriteVersioned(ctx, ops, actor); err != nil {
		if mongo.IsDuplicateKeyError(err) || errors.Is(err, store.ErrNotFound) {
			return "", store.ErrVersionConflict
		}
		return "", err
	}
	return "", nil
}
