package store

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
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

func wantIssue(t *testing.T, err error, path, reason string, count int64) {
	t.Helper()
	var de *DefinitionError
	if !errors.As(err, &de) || !slices.Contains(de.Issues, Issue{Path: path, Reason: reason, Count: count}) {
		t.Errorf("err = %v, want %s: %s (%d)", err, path, reason, count)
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
