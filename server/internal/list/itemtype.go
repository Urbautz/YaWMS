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

// The list of the item types (docs/DATA_MODEL.md, mas.itemtype): a tree,
// each type naming its parent. A type that is not assignable only groups
// the types below it. The SKU rules are free text until the inventory
// comes; the selectors decide Store-In, Replenishment and Outbound of the
// items of the type, their logic comes later.

// ReasonCycle: the parent is the type itself or a type below it.
const ReasonCycle = "cycle"

// maxItemTypeDepth bounds the walk up the tree; deeper trees are refused as
// if they had a cycle.
const maxItemTypeDepth = 64

func itemTypeList() *List {
	return &List{
		ID:         store.CollItemType,
		Collection: store.CollItemType,
		Title:      "Item types",
		Key:        "code",
		Label:      "description",
		Fields: fields(
			[]Field{codeField,
				{Name: "description", Title: "Description", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100},
				{Name: "parent", Title: "Parent", Type: TypeCode, Pattern: codePattern, MaxLength: 32, RefersTo: store.CollItemType},
				{Name: "assignable", Title: "Can be assigned", Type: TypeBool, Required: true, Default: true},
				{Name: "skuRules", Title: "SKU rules", Type: TypeText, MaxLength: 10000, Hidden: true},
				selectorField("storeInSelector", "Store-In selector", store.CollItemType),
				selectorField("replenishmentSelector", "Replenishment selector", store.CollItemType),
				selectorField("outboundSelector", "Outbound selector", store.CollItemType),
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "parent"}, {Field: "code"}},
		Search:      []string{"code", "description", "parent"},
		Unique:      []string{"code"},
		References: []Reference{
			{Collection: store.CollItemType, Field: "parent", Title: "Subtypes", List: store.CollItemType},
			{Collection: store.CollItem, Field: "itemType", Title: "Items", List: store.CollItem},
		},
		verify: verifyItemType,
	}
}

// verifyItemType refuses a parent that is the type itself or below it: the
// walk up from the parent must not come back to the type.
func verifyItemType(ctx context.Context, db *mongo.Database, _ bson.ObjectID, r Row) (map[string]string, error) {
	errs := map[string]string{}
	code, _ := r["code"].(string)
	parent, _ := r["parent"].(string)
	coll := db.Collection(store.CollItemType)
	for depth := 0; parent != ""; depth++ {
		if parent == code || depth >= maxItemTypeDepth {
			errs["parent"] = ReasonCycle
			break
		}
		var up struct {
			Parent string `bson:"parent"`
		}
		err := coll.FindOne(ctx, bson.D{{Key: "code", Value: parent}}, options.FindOne().SetProjection(bson.D{{Key: "parent", Value: 1}})).Decode(&up)
		if errors.Is(err, mongo.ErrNoDocuments) {
			break // the reference check reports a missing parent
		}
		if err != nil {
			return nil, fmt.Errorf("parent %s: %w", parent, err)
		}
		parent = up.Parent
	}
	return errs, nil
}
