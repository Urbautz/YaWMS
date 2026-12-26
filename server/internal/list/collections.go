package list

import (
	"crypto/sha256"
	"maps"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The list of the menu point "Collections" (base.collection): the individual
// collections, and the collections of YaWMS that admins can add to. The
// latter have a document only once somebody has added something, so the
// list's stages add what is missing. It is read-only: definitions are saved
// by store.Live.SaveCustom.

// Kinds of a collection in the list.
const (
	kindIndividual = "individual"
	kindSystem     = "yawms"
)

func collectionsList() *List {
	return &List{
		ID: store.CollCustom, Collection: store.CollCustom, Title: "Collections", Key: "collection", Label: "title",
		Fields: []Field{
			{Name: "title", Title: "Title", Type: TypeString, ReadOnly: true},
			{Name: "collection", Title: "Name", Type: TypeString, ReadOnly: true},
			{Name: "kind", Title: "Kind", Type: TypeChoice, ReadOnly: true, Options: []store.StatusValue{
				{Value: kindIndividual, Title: "Individual"}, {Value: kindSystem, Title: "YaWMS"}}},
			{Name: "active", Title: "Enabled", Type: TypeBool, ReadOnly: true},
			{Name: "history", Title: "History", Type: TypeBool, ReadOnly: true},
			{Name: "propertyCount", Title: "Own properties", Type: TypeInt, ReadOnly: true},
			{Name: "description", Title: "Description", Type: TypeText, ReadOnly: true, Hidden: true},
			createdAtField, updatedAtField, versionField,
		},
		DefaultSort: []Sort{{Field: "kind"}, {Field: "title"}},
		Search:      []string{"title", "collection", "description"},
		Derived:     true,
		stages:      collectionStages(),
	}
}

// collectionStages add the collections of YaWMS to the documents of
// base.collection, and what the list shows but the documents do not have.
// Not those YaWMS writes itself (List.ReadOnly): nothing can be added to them.
func collectionStages() bson.A {
	system := bson.A{}
	for _, id := range slices.Sorted(maps.Keys(systemLists)) {
		if systemLists[id].ReadOnly {
			continue
		}
		system = append(system, bson.D{{Key: "collection", Value: id}, {Key: "system", Value: bson.D{
			{Key: "_id", Value: collectionID(id)},
			{Key: "title", Value: systemLists[id].Title},
			{Key: "kind", Value: kindSystem},
			{Key: "active", Value: true},
			{Key: "history", Value: true},
		}}})
	}
	return bson.A{
		bson.D{{Key: "$unionWith", Value: bson.D{{Key: "pipeline", Value: bson.A{bson.D{{Key: "$documents", Value: system}}}}}}},
		bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: "$collection"}, {Key: "d", Value: bson.D{{Key: "$mergeObjects", Value: "$$ROOT"}}}}}},
		bson.D{{Key: "$replaceRoot", Value: bson.D{{Key: "newRoot", Value: bson.D{{Key: "$mergeObjects", Value: bson.A{
			bson.D{{Key: "kind", Value: kindIndividual}}, "$d", "$d.system",
		}}}}}}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "propertyCount", Value: bson.D{{Key: "$size", Value: bson.D{{Key: "$ifNull", Value: bson.A{"$properties", bson.A{}}}}}}}}}},
	}
}

// collectionID is the id of a collection of YaWMS in the list: the same
// before and after it gets a document.
func collectionID(name string) bson.ObjectID {
	sum := sha256.Sum256([]byte(name))
	return bson.ObjectID(sum[:12])
}
