package store

import (
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestUpgradeItem: items of v1 keep their first GTIN as the text of v2, the
// others become other IDs of type GTIN, an empty list goes; every item gets
// thisSideUp false (v3); each change has a history entry, and running it
// again changes nothing.
func TestUpgradeItem(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := New(db, defs)
	at := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	// As v1 wrote them, bypassing the validator, which refuses them.
	if err := db.RunCommand(ctx, bson.D{e("collMod", CollItem), e("validationLevel", "off")}).Err(); err != nil {
		t.Fatal(err)
	}
	item := func(sku string, more ...bson.E) bson.D {
		d := bson.D{e("company", "OWN"), e("sku", sku), e("dataStatus", "new"), e("itemType", "UNKNOWN"),
			e("foldable", false), e("nestable", false), e("container", false),
			e("customs", bson.D{e("dualUse", false), e("dangerousGoods", false), e("excise", false), e("cbam", false), e("eudr", false)}),
			e("createdAt", at), e("updatedAt", at), e("version", int64(1))}
		return append(d, more...)
	}
	if _, err := db.Collection(CollItem).InsertMany(ctx, []any{
		item("ONE", e("gtin", bson.A{"4006381333931"})),
		item("TWO", e("gtin", bson.A{"4006381333931", "96385074"}), e("otherIds", bson.A{bson.D{e("type", "MPN"), e("value", "A-1")}})),
		item("NONE", e("gtin", bson.A{})),
		item("NEW", e("gtin", "12345")),
		item("UP", e("thisSideUp", true)),
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.RunCommand(ctx, bson.D{e("collMod", CollItem), e("validationLevel", "strict")}).Err(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := upgradeItem(ctx, s, 1); err != nil {
			t.Fatal(err)
		}
	}
	for sku, want := range map[string]struct {
		gtin    any
		ids     int
		version int64
	}{
		"ONE": {"4006381333931", 0, 2}, "TWO": {"4006381333931", 2, 2}, "NONE": {nil, 0, 2}, "NEW": {"12345", 0, 2}, "UP": {nil, 0, 1},
	} {
		var d struct {
			GTIN       any      `bson:"gtin"`
			OtherIDs   []bson.M `bson:"otherIds"`
			Version    int64    `bson:"version"`
			ThisSideUp *bool    `bson:"thisSideUp"`
		}
		if err := db.Collection(CollItem).FindOne(ctx, bson.D{e("sku", sku)}).Decode(&d); err != nil {
			t.Fatal(err)
		}
		if d.GTIN != want.gtin || len(d.OtherIDs) != want.ids || d.Version != want.version {
			t.Errorf("%s: %+v, want %+v", sku, d, want)
		}
		if d.ThisSideUp == nil || *d.ThisSideUp != (sku == "UP") {
			t.Errorf("%s: thisSideUp %v", sku, d.ThisSideUp)
		}
		if sku == "TWO" && (d.OtherIDs[1]["type"] != "GTIN" || d.OtherIDs[1]["value"] != "96385074") {
			t.Errorf("TWO: other IDs %v", d.OtherIDs)
		}
	}
	if n, err := db.Collection(CollItem+".history").CountDocuments(ctx, bson.D{e("changedBy", ActorDad)}); err != nil || n != 4 {
		t.Errorf("history entries: %d, %v", n, err)
	}
}
