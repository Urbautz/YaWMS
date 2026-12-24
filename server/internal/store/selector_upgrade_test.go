package store

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// TestUpgradeSelector: a selector as v1 wrote it gets collections and loses
// sorting and strategy, with a history entry; running it again changes
// nothing.
func TestUpgradeSelector(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := New(db, defs)
	at := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	// As v1 wrote it; bypassing the v2 validator, which refuses it.
	if err := db.RunCommand(ctx, bson.D{e("collMod", CollSelector), e("validationLevel", "off")}).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Collection(CollSelector).InsertOne(ctx, bson.D{e("code", "DEFAULT"), e("name", "Default"), e("type", "storeIn"),
		e("sorting", int64(0)), e("strategy", "FIFO"), e("createdAt", at), e("updatedAt", at), e("version", int64(1))}); err != nil {
		t.Fatal(err)
	}
	if err := db.RunCommand(ctx, bson.D{e("collMod", CollSelector), e("validationLevel", "strict")}).Err(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := upgradeSelector(ctx, s, 1); err != nil {
			t.Fatal(err)
		}
	}
	var got bson.D
	if err := db.Collection(CollSelector).FindOne(ctx, bson.D{e("code", "DEFAULT")}).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if c, ok := lookup(got, "collections").(bson.A); !ok || len(c) != 0 || lookup(got, "sorting") != nil || lookup(got, "strategy") != nil || versionOf(got) != 2 {
		t.Errorf("upgraded: %v", got)
	}
	// Valid now: a change is accepted.
	if _, err := s.UpdateVersioned(ctx, CollSelector, lookup(got, "_id"), 2, bson.D{e("collections", bson.A{CollHUType})}, ActorDad); err != nil {
		t.Fatal(err)
	}
}

// TestUpgradeHUType: from v2, a selector code becomes a list and the seeded
// types without one get theirs; from v3 only the name changes. Both store
// storeInSelector instead of huTypeSelector, drop its index, and change
// nothing when run again.
func TestUpgradeHUType(t *testing.T) {
	for _, tc := range []struct {
		from int
		docs map[string]any      // huTypeSelector by type code; nil: none
		want map[string][]string // storeInSelector afterwards; nil: none, unchanged
	}{
		{2, map[string]any{EURPalletCode: nil, PlasticBoxCode: nil, "BOX": "MINE", "OTHER": nil},
			map[string][]string{EURPalletCode: {PalletRackSelector}, PlasticBoxCode: {PickShelfSelector}, "BOX": {"MINE"}, "OTHER": nil}},
		{3, map[string]any{EURPalletCode: bson.A{"MINE", PalletRackSelector}, PlasticBoxCode: nil, "BOX": bson.A{}},
			map[string][]string{EURPalletCode: {"MINE", PalletRackSelector}, PlasticBoxCode: nil, "BOX": {}}},
	} {
		t.Run(fmt.Sprintf("from v%d", tc.from), func(t *testing.T) {
			ctx, db := testDB(t)
			defs := loadDefs(t)
			ensure(t, ctx, db, defs)
			s := New(db, defs)
			// As the version before wrote them; bypassing the validator, which refuses them.
			coll := db.Collection(CollHUType)
			if err := db.RunCommand(ctx, bson.D{e("collMod", CollHUType), e("validationLevel", "off")}).Err(); err != nil {
				t.Fatal(err)
			}
			at := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
			for code, sel := range tc.docs {
				d := slicesDeleteKey(eurPallet(), "storeInSelector")
				for i := range d {
					if d[i].Key == "code" {
						d[i].Value = code
					}
				}
				d = append(d, e("createdAt", at), e("updatedAt", at), e("version", int64(1)))
				if sel != nil {
					d = append(d, e("huTypeSelector", sel))
				}
				if _, err := coll.InsertOne(ctx, d); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := coll.Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{e("huTypeSelector", 1)},
				Options: options.Index().SetName("huTypeSelector")}); err != nil {
				t.Fatal(err)
			}
			if err := db.RunCommand(ctx, bson.D{e("collMod", CollHUType), e("validationLevel", "strict")}).Err(); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := upgradeHUType(ctx, s, tc.from); err != nil {
					t.Fatal(err)
				}
			}
			for code, want := range tc.want {
				var got bson.D
				if err := coll.FindOne(ctx, bson.D{e("code", code)}).Decode(&got); err != nil {
					t.Fatal(err)
				}
				sel, has := lookup(got, "storeInSelector").(bson.A)
				var codes []string
				for _, c := range sel {
					codes = append(codes, c.(string))
				}
				changed := tc.docs[code] != nil || want != nil
				if lookup(got, "huTypeSelector") != nil || has != (want != nil) || !slices.Equal(codes, want) || (versionOf(got) == 2) != changed {
					t.Errorf("%s: %v, want %v", code, got, want)
				}
			}
			specs, err := coll.Indexes().ListSpecifications(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, ix := range specs {
				if ix.Name == "huTypeSelector" {
					t.Error("index huTypeSelector is still there")
				}
			}
		})
	}
}

// slicesDeleteKey returns d without the element key.
func slicesDeleteKey(d bson.D, key string) bson.D {
	out := bson.D{}
	for _, x := range d {
		if x.Key != key {
			out = append(out, x)
		}
	}
	return out
}
