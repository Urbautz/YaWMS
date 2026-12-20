package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestRoleUpgradeV3 (MongoDB): permissions in another format than
// <menu point>:<right> are removed, through a versioned update; valid ones
// and roles without invalid ones stay untouched.
func TestRoleUpgradeV3(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)

	now := time.Now().UTC().Truncate(time.Millisecond)
	role := func(code string, perms ...any) bson.D {
		return bson.D{e("_id", bson.NewObjectID()), e("code", code), e("name", code), e("permissions", bson.A(perms)),
			e("allowedDeviceTypes", bson.A{}), e("createdAt", now), e("updatedAt", now), e("version", int64(1))}
	}
	legacy := role("LEGACY", "inventory.read", "base.user:read", "inventory.*", "*:history")
	clean := role("CLEAN", "*")
	if _, err := db.Collection(CollRole).InsertMany(ctx, []any{legacy, clean}); err != nil {
		t.Fatal(err)
	}
	if err := recordVersion(ctx, db, CollRole, 2, "test"); err != nil {
		t.Fatal(err)
	}

	ensure(t, ctx, db, defs)
	ensure(t, ctx, db, defs) // idempotent

	for _, c := range []struct {
		doc     bson.D
		perms   string
		version int64
	}{{legacy, "[base.user:read *:history]", 2}, {clean, "[*]", 1}} {
		code := lookup(c.doc, "code").(string)
		perms, err := RolePermissions(ctx, db, code)
		if err != nil {
			t.Fatal(err)
		}
		var got bson.M
		if err := db.Collection(CollRole).FindOne(ctx, bson.D{e("code", code)}).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(perms) != c.perms || got["version"] != c.version {
			t.Errorf("%s: permissions %v version %v, want %s version %d", code, perms, got["version"], c.perms, c.version)
		}
	}
	var ops []string
	for _, h := range historyOf(t, ctx, db, CollRole, lookup(legacy, "_id")) {
		ops = append(ops, fmt.Sprintf("%v:%v:%v", h["version"], h["op"], h["changedBy"]))
	}
	if got := strings.Join(ops, " "); got != "1:baseline:system:dad 2:update:system:dad" {
		t.Errorf("history: %s", got)
	}

	// The validator now refuses the old format.
	if _, err := New(db, defs).InsertVersioned(ctx, CollRole, bson.D{e("code", "NEW"), e("name", "New"),
		e("permissions", bson.A{"inventory.read"}), e("allowedDeviceTypes", bson.A{})}, "test"); err == nil {
		t.Error("old-format permission accepted")
	}
	if _, err := RolePermissions(ctx, db, "NOPE"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown role: %v", err)
	}
}
