package store

import (
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestUpgradeCompany: a company of v1 (no address, no currency) and one of
// v2 (no currency) get what they lack, each with a history entry; a company
// that has a currency keeps it, and running it again changes nothing.
func TestUpgradeCompany(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := New(db, defs)
	at := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	// As v1 and v2 wrote them, bypassing the validator, which refuses them.
	if err := db.RunCommand(ctx, bson.D{e("collMod", CollCompany), e("validationLevel", "off")}).Err(); err != nil {
		t.Fatal(err)
	}
	addr := bson.D{e("countryCode", "DE"), e("street", "Hauptstr."), e("locality", "Berlin")}
	if _, err := db.Collection(CollCompany).InsertMany(ctx, []any{
		bson.D{e("code", "V1"), e("name", "V1"), e("own", false), e("active", true), e("createdAt", at), e("updatedAt", at), e("version", int64(1))},
		bson.D{e("code", "V2"), e("name", "V2"), e("own", false), e("address", addr), e("active", true), e("createdAt", at), e("updatedAt", at), e("version", int64(1))},
		bson.D{e("code", "CH"), e("name", "CH"), e("own", false), e("address", addr), e("currency", "CHF"), e("active", true),
			e("createdAt", at), e("updatedAt", at), e("version", int64(1))},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.RunCommand(ctx, bson.D{e("collMod", CollCompany), e("validationLevel", "strict")}).Err(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := upgradeCompany(ctx, s, 1); err != nil {
			t.Fatal(err)
		}
	}
	for code, want := range map[string]struct {
		currency, country string
		version           int64
	}{"V1": {"EUR", PlaceholderCountry, 2}, "V2": {"EUR", "DE", 2}, "CH": {"CHF", "DE", 1}} {
		var d bson.D
		if err := db.Collection(CollCompany).FindOne(ctx, bson.D{e("code", code)}).Decode(&d); err != nil {
			t.Fatal(err)
		}
		a, _ := lookup(d, "address").(bson.D)
		if lookup(d, "currency") != want.currency || lookup(a, "countryCode") != want.country || versionOf(d) != want.version {
			t.Errorf("%s upgraded: %v", code, d)
		}
	}
	if n, err := db.Collection(HistoryOf(CollCompany)).CountDocuments(ctx, bson.D{e("op", "update")}); err != nil || n != 2 {
		t.Errorf("history entries: %d, %v", n, err)
	}
}
