package list

import (
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The lists of the strategies and selectors (docs/DATA_MODEL.md,
// base.strategy and base.selector). For now they are placeholders: their
// logic (where to store stock, how picking works …) comes later.
//
// A selector names the selector fields it can be used on (usableOn, as
// store.SelectorUse). Those fields take any number of selectors: of YaWMS
// (selectorField, e.g. storeInSelector of mas.hut) or own properties of the
// type selector (store.PropSelector).

// usePattern is a selector field: a collection of YaWMS or an individual
// one, and the field.
const usePattern = `^(ind\.[a-zA-Z][a-zA-Z0-9_-]{0,39}|(base|mas|top)\.[a-z][a-z0-9]*)\.[a-zA-Z][a-zA-Z0-9_]{0,43}$`

// strategyTypes are the processes a strategy or selector is for.
var strategyTypes = []store.StatusValue{
	{Value: "storeIn", Title: "Store-In"},
	{Value: "replenishment", Title: "Replenishment"},
	{Value: "supply", Title: "Supply"},
	{Value: "huType", Title: "HU-Type"},
	{Value: "report", Title: "Report"},
}

func strategyList() *List {
	return &List{
		ID:         store.CollStrategy,
		Collection: store.CollStrategy,
		Title:      "Strategies",
		Key:        "code",
		Label:      "name",
		Fields: fields(
			[]Field{codeField, nameField, descriptionField,
				{Name: "type", Title: "Type", Type: TypeChoice, Required: true, Options: strategyTypes},
				{Name: "condition", Title: "Condition", Type: TypeText, MaxLength: 10000, Hidden: true},
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "type"}, {Field: "code"}},
		Search:      []string{"code", "name", "description"},
		Unique:      []string{"code"},
	}
}

func selectorList() *List {
	return &List{
		ID:         store.CollSelector,
		Collection: store.CollSelector,
		Title:      "Selectors",
		Key:        "code",
		Label:      "name",
		Fields: fields(
			[]Field{codeField, nameField, descriptionField,
				{Name: "type", Title: "Type", Type: TypeChoice, Required: true, Options: strategyTypes},
				// The values offered are set by the catalog (useOptions).
				{Name: "usableOn", Title: "Can be used on", Type: TypeCodes, Pattern: usePattern, MaxLength: 100,
					Default: []string{}},
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "type"}, {Field: "code"}},
		Search:      []string{"code", "name", "description", "usableOn"},
		Unique:      []string{"code"},
		// The selector fields of YaWMS; the catalog adds those of the own
		// properties (addReferences).
		References: []Reference{
			{Collection: store.CollHUType, Field: "storeInSelector", Title: "Handling unit types", List: store.CollHUType},
			{Collection: store.CollItemType, Field: "storeInSelector", Title: "Item types (Store-In)", List: store.CollItemType},
			{Collection: store.CollItemType, Field: "replenishmentSelector", Title: "Item types (Replenishment)", List: store.CollItemType},
			{Collection: store.CollItemType, Field: "outboundSelector", Title: "Item types (Outbound)", List: store.CollItemType},
			{Collection: store.CollLocationDefinition, Field: "storeInSelector", Title: "Location definitions", List: store.CollLocationDefinition},
		},
	}
}

// selectorField is the field name of the list of coll that names selectors
// which can be used on it. store.SelectorFields lists them.
func selectorField(name, title, coll string) Field {
	return Field{Name: name, Title: title, Type: TypeCodes, Pattern: codePattern, MaxLength: 32,
		RefersTo: store.CollSelector, targetFilter: selectorFilter(coll, name)}
}

// selectorFilter limits the selectors to those that can be used on the
// field of coll.
func selectorFilter(coll, field string) bson.D {
	return bson.D{{Key: "usableOn", Value: store.SelectorUse(coll, field)}}
}

// useOptions are the values offered for usableOn of a selector: every
// selector field of a list, titled "list › field", by title.
func (c *Catalog) useOptions() []store.StatusValue {
	var out []store.StatusValue
	for _, l := range c.lists {
		for _, f := range l.Fields {
			if f.RefersTo == store.CollSelector && !f.ReadOnly {
				out = append(out, store.StatusValue{Value: store.SelectorUse(l.Collection, f.Name), Title: l.Title + " › " + f.Title})
			}
		}
	}
	slices.SortFunc(out, func(a, b store.StatusValue) int {
		return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	})
	return out
}
