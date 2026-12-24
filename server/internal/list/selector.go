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
// A selector names the collections it can be used on. Records of those name
// it in their selector fields, which take any number of selectors: of YaWMS
// (selectorField, e.g. storeInSelector of mas.hut) or own properties of the
// type selector (store.PropSelector).

// collectionPattern is the name of a collection of YaWMS or an individual one.
const collectionPattern = `^(ind\.[a-zA-Z][a-zA-Z0-9_-]{0,39}|(base|mas)\.[a-z][a-z0-9]*)$`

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
				// The values offered are set by the catalog (collectionOptions).
				{Name: "collections", Title: "Can be used on", Type: TypeCodes, Pattern: collectionPattern, MaxLength: 64,
					Default: []string{}},
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "type"}, {Field: "code"}},
		Search:      []string{"code", "name", "description", "collections"},
		Unique:      []string{"code"},
		// The selector fields of YaWMS; the catalog adds those of the own
		// properties (addReferences).
		References: []Reference{
			{Collection: store.CollHUType, Field: "storeInSelector", Title: "Handling unit types", List: store.CollHUType},
		},
	}
}

// selectorField is a field of the list of coll that names selectors which
// can be used on coll.
func selectorField(name, title, coll string) Field {
	return Field{Name: name, Title: title, Type: TypeCodes, Pattern: codePattern, MaxLength: 32,
		RefersTo: store.CollSelector, targetFilter: selectorFilter(coll)}
}

// selectorFilter limits the selectors to those that can be used on coll.
func selectorFilter(coll string) bson.D {
	return bson.D{{Key: "collections", Value: coll}}
}

// collectionOptions are the values offered for the collections of a
// selector: every collection with a list, by title.
func (c *Catalog) collectionOptions() []store.StatusValue {
	out := make([]store.StatusValue, 0, len(c.lists))
	for id, l := range c.lists {
		out = append(out, store.StatusValue{Value: id, Title: l.Title})
	}
	slices.SortFunc(out, func(a, b store.StatusValue) int {
		return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	})
	return out
}
