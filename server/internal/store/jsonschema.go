package store

import (
	"math"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Helpers for writing compact $jsonSchema validators. MongoDB implements JSON
// Schema draft 4, plus "bsonType". Every helper sets a description, which
// documents the field and shows up in MongoDB's validation error details.

func e(key string, value any) bson.E { return bson.E{Key: key, Value: value} }

// object describes a document that may contain only the listed properties.
func object(desc string, required []string, properties ...bson.E) bson.D {
	return bson.D{
		e("bsonType", "object"),
		e("description", desc),
		e("required", required),
		e("additionalProperties", false),
		e("properties", bson.D(properties)),
	}
}

func objectID(desc string) bson.D {
	return bson.D{e("bsonType", "objectId"), e("description", desc)}
}

func str(desc string, minLen, maxLen int) bson.D {
	return bson.D{e("bsonType", "string"), e("description", desc), e("minLength", minLen), e("maxLength", maxLen)}
}

func pattern(desc, re string) bson.D {
	return bson.D{e("bsonType", "string"), e("description", desc), e("pattern", re)}
}

func boolean(desc string) bson.D {
	return bson.D{e("bsonType", "bool"), e("description", desc)}
}

func date(desc string) bson.D {
	return bson.D{e("bsonType", "date"), e("description", desc)}
}

func integer(desc string, minimum, maximum int64) bson.D {
	return bson.D{e("bsonType", bson.A{"int", "long"}), e("description", desc), e("minimum", minimum), e("maximum", maximum)}
}

// positiveNumber allows exact numeric types only (no double), following the
// rule in TECH_STACK.md §8 that quantities must not be floating point.
func positiveNumber(desc string) bson.D {
	return bson.D{
		e("bsonType", bson.A{"int", "long", "decimal"}),
		e("description", desc),
		e("minimum", 0),
		e("exclusiveMinimum", true),
	}
}

func enum(desc string, values ...any) bson.D {
	return bson.D{e("enum", bson.A(values)), e("description", desc)}
}

// set is an array without duplicates.
func set(desc string, items bson.D) bson.D {
	return bson.D{e("bsonType", "array"), e("description", desc), e("uniqueItems", true), e("items", items)}
}

// standardFields are carried by every mutable master-data document.
func standardFields() []bson.E {
	return []bson.E{
		e("_id", objectID("Primary key")),
		e("createdAt", date("When the document was created")),
		e("updatedAt", date("When the document was last changed")),
		e("version", integer("Optimistic-locking counter, incremented by every update", 1, math.MaxInt64)),
	}
}

var standardRequired = []string{"_id", "createdAt", "updatedAt", "version"}

func required(fields ...string) []string {
	return append(append([]string{}, standardRequired...), fields...)
}

func props(fields ...bson.E) []bson.E {
	return append(standardFields(), fields...)
}
