package yawmstest

import (
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func init() {
	register("store.renamedLists", tbAction(storeRenamedLists))
}

// The collections whose documents name lists (store/upgrades.go
// listRenames), with the version before the renames of the lists of the
// locations into top.*.
var namingColls = map[string]int{
	store.CollRole: 5, store.CollUser: 17, store.CollView: 3, store.CollComment: 3, store.CollDocument: 3,
	store.CollCommandHistory: 5, store.CollRule: 2, store.CollSelector: 4, store.CollCustom: 8,
	store.CollWorkflowStep: 6, store.CollWorkflowTrigger: 3, store.CollWorkflowRun: 5, store.CollWorkflowRunStep: 5,
}

// oldName matches the current names of the lists of the locations, in
// any text (a permission, a selector use, a condition).
var oldName = regexp.MustCompile(`top\.(locationdefinition|locationranking|locationgroup|location)(?:[^a-z]|$)`)

// asBefore is s as a database before the rename stored it: the lists of
// the locations by their former names, the area Topology as topology.
func asBefore(s string) string {
	former := store.FormerNames()
	s = oldName.ReplaceAllStringFunc(s, func(m string) string {
		name, rest := m, ""
		if last := m[len(m)-1]; last < 'a' || last > 'z' {
			name, rest = m[:len(m)-1], m[len(m)-1:]
		}
		return former[name] + rest
	})
	return strings.ReplaceAll(s, "top.*:", "topology.*:")
}

// beforeValue is v (a document or part of it) with asBefore on its texts.
func beforeValue(v any) any {
	switch x := v.(type) {
	case string:
		return asBefore(x)
	case bson.D:
		out := make(bson.D, len(x))
		for i, el := range x {
			out[i] = bson.E{Key: el.Key, Value: beforeValue(el.Value)}
		}
		return out
	case bson.A:
		out := make(bson.A, len(x))
		for i, el := range x {
			out[i] = beforeValue(el)
		}
		return out
	}
	return v
}

// TestRenamedLists: a database from before the lists of the locations were
// top.* (base.locationdefinition, base.locationranking, mas.locationgroup,
// mas.location, the area topology) gets the collections renamed, and every
// name of them in permissions, favorites, the scratchpad, personal
// defaults, saved views, comments, the command history, rules (also their
// counts), selectors, own properties and workflows, each versioned change
// with its history entry; the own properties of a renamed collection stay
// its own. Running it again changes nothing.
func storeRenamedLists(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	if _, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"}); err != nil {
		t.Fatal(err)
	}
	var admin struct {
		ID bson.ObjectID `bson:"_id"`
	}
	if err := db.Collection(store.CollUser).FindOne(ctx, bson.D{e("username", store.AdminUsername)}).Decode(&admin); err != nil {
		t.Fatal(err)
	}

	// What names the lists of the locations, by their current names.
	if _, err := s.SetFavorite(ctx, admin.ID, store.CollLocation, true, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddToScratchpad(ctx, admin.ID, store.ScratchpadEntry{List: store.CollLocation, ID: bson.NewObjectID().Hex(), Code: "A-01",
		At: time.Now().UTC().Truncate(time.Millisecond)}, "test"); err != nil {
		t.Fatal(err)
	}
	view, err := s.SaveView(ctx, store.SavedView{List: store.CollLocationGroup, Kind: "view", Name: "Compact", State: "{}"}, false, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetPersonalDefault(ctx, admin.ID, store.CollLocationGroup, "view", &view.ID, false, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddCommand(ctx, admin.ID, store.Command{Fn: store.CollLocation, Exec: store.SetFunction,
		Set: []store.CommandSet{{Field: "active", Value: "no"}}, Objects: [][]string{{"A-01"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertVersioned(ctx, store.CollRole, bson.D{e("code", "TOPOLOGY"), e("name", "Topology"),
		e("permissions", bson.A{"top.*:write", store.CollLocation + ":history", "base.user:read"}), e("allowedDeviceTypes", bson.A{})}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertVersioned(ctx, store.CollComment, bson.D{e("list", store.CollLocation), e("record", bson.NewObjectID()),
		e("text", "Shelf is bent"), e("author", "admin")}, "test"); err != nil {
		t.Fatal(err)
	}
	count := `{"op":"and","items":[{"op":"count","ref":"` + store.CollLocation + `:definition","cmp":"eq","value":0}]}`
	if _, err := s.InsertVersioned(ctx, store.CollRule, bson.D{e("code", "LOCDEF_USED"), e("title", "Used"), e("collection", store.CollLocationDefinition),
		e("severity", "warning"), e("when", count), e("require", count), e("message", bson.A{bson.D{e("lang", "en"), e("text", "In use")}}),
		e("fields", bson.A{}), e("active", true)}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertVersioned(ctx, store.CollCustom, bson.D{e("collection", store.CollLocation), e("title", ""), e("description", ""), e("icon", ""),
		e("active", true), e("history", true), e("statuses", bson.A{}), e("properties", bson.A{
			bson.D{e("name", "note"), e("title", "Note"), e("type", "text"), e("active", true), e("required", false), e("hidden", false)},
			bson.D{e("name", "twin"), e("title", "Twin group"), e("type", "reference"), e("refersTo", store.CollLocationGroup),
				e("active", true), e("required", false), e("hidden", false)},
		})}, "test"); err != nil {
		t.Fatal(err)
	}

	// The database as it was before: the documents with the former names
	// (bypassing the validators, which now refuse some), the collections
	// and their records in base.schema by their former names and versions.
	for coll := range namingColls {
		var docs []bson.D
		cur, err := db.Collection(coll).Find(ctx, bson.D{})
		if err != nil {
			t.Fatal(err)
		}
		if err := cur.All(ctx, &docs); err != nil {
			t.Fatal(err)
		}
		for _, d := range docs {
			if _, err := db.Collection(coll).ReplaceOne(ctx, bson.D{e("_id", lookup(d, "_id"))}, beforeValue(d),
				options.Replace().SetBypassDocumentValidation(true)); err != nil {
				t.Fatalf("%s: %v", coll, err)
			}
		}
		if _, err := db.Collection(store.CollSchema).UpdateOne(ctx, bson.D{e("_id", coll)},
			bson.D{e("$set", bson.D{e("version", namingColls[coll])})}); err != nil {
			t.Fatal(err)
		}
	}
	for name, former := range store.FormerNames() {
		if !strings.HasPrefix(name, "top.") {
			continue
		}
		for _, suffix := range []string{"", historySuffix} {
			if err := db.Client().Database("admin").RunCommand(ctx, bson.D{
				e("renameCollection", db.Name()+"."+name+suffix), e("to", db.Name()+"."+former+suffix)}).Err(); err != nil {
				t.Fatal(err)
			}
			var rec bson.D
			if err := db.Collection(store.CollSchema).FindOneAndDelete(ctx, bson.D{e("_id", name+suffix)}).Decode(&rec); err != nil {
				t.Fatalf("record of %s: %v", name+suffix, err)
			}
			rec[0].Value = former + suffix
			if _, err := db.Collection(store.CollSchema).InsertOne(ctx, rec); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Dad, twice: the second run finds nothing to do.
	for run := range 2 {
		effective, err := store.EnsureEffectiveSchema(ctx, db, defs, "test", slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("run %d: %v", run+1, err)
		}
		i := slices.IndexFunc(effective, func(d store.Collection) bool { return d.Name == store.CollLocation })
		if i < 0 || !strings.Contains(bsonText(effective[i].Schema), `"ind_note"`) {
			t.Errorf("run %d: the own properties of %s are not in its definition", run+1, store.CollLocation)
		}
	}
	names, err := db.ListCollectionNames(ctx, bson.D{})
	if err != nil {
		t.Fatal(err)
	}
	versions, err := schemaVersions(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for name, former := range store.FormerNames() {
		if strings.HasPrefix(name, "top.") && (slices.Contains(names, former) || !slices.Contains(names, name) || versions[former] != 0) {
			t.Errorf("%s → %s: collections %v, versions %v", former, name, names, versions)
		}
	}
	for coll, before := range namingColls {
		if versions[coll] <= before {
			t.Errorf("%s: still at v%d", coll, versions[coll])
		}
		var docs []bson.D
		cur, err := db.Collection(coll).Find(ctx, bson.D{})
		if err != nil {
			t.Fatal(err)
		}
		if err := cur.All(ctx, &docs); err != nil {
			t.Fatal(err)
		}
		for _, d := range docs {
			if text := bsonText(d); formerListName.MatchString(text) || strings.Contains(text, "topology.*") {
				t.Errorf("%s: a former name is left in %s", coll, text)
			}
		}
	}

	// What they name now, each versioned change with its history entry.
	var role bson.D
	if err := db.Collection(store.CollRole).FindOne(ctx, bson.D{e("code", "TOPOLOGY")}).Decode(&role); err != nil {
		t.Fatal(err)
	}
	if got := lookup(role, "permissions"); !slices.Equal(toStrings(got), []string{"top.*:write", "top.location:history", "base.user:read"}) || versionOf(role) != 2 {
		t.Errorf("role: %v, v%d", got, versionOf(role))
	}
	if h := historyOf(t, ctx, db, store.CollRole, lookup(role, "_id")); len(h) != 2 || h[1]["op"] != "update" || h[1]["changedBy"] != store.ActorDad {
		t.Errorf("role history: %v", h)
	}
	var u store.User
	if err := db.Collection(store.CollUser).FindOne(ctx, bson.D{e("_id", admin.ID)}).Decode(&u); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(u.Favorites, store.CollLocation) || len(u.Scratchpad) != 1 || u.Scratchpad[0].List != store.CollLocation ||
		len(u.ListDefaults) != 1 || u.ListDefaults[0].List != store.CollLocationGroup {
		t.Errorf("user: favorites %v, scratchpad %+v, defaults %+v", u.Favorites, u.Scratchpad, u.ListDefaults)
	}
	if v, err := s.FindView(ctx, view.ID); err != nil || v.List != store.CollLocationGroup {
		t.Errorf("view: %+v, %v", v, err)
	}
	if h, err := s.CommandHistory(ctx, admin.ID); err != nil || len(h) != 1 || h[0].Fn != store.CollLocation || h[0].Exec != store.SetFunction {
		t.Errorf("command history: %+v, %v", h, err)
	}
	var rule bson.D
	if err := db.Collection(store.CollRule).FindOne(ctx, bson.D{e("code", "LOCDEF_USED")}).Decode(&rule); err != nil {
		t.Fatal(err)
	}
	if lookup(rule, "collection") != store.CollLocationDefinition || lookup(rule, "when") != count || lookup(rule, "require") != count {
		t.Errorf("rule: %v", rule)
	}
	var custom bson.D
	if err := db.Collection(store.CollCustom).FindOne(ctx, bson.D{e("collection", store.CollLocation)}).Decode(&custom); err != nil {
		t.Fatalf("own properties of %s: %v", store.CollLocation, err)
	}
	if !strings.Contains(bsonText(custom), `"refersTo":"`+store.CollLocationGroup+`"`) {
		t.Errorf("own properties: %v", custom)
	}
}

// formerListName matches a former name of the lists of the locations.
var formerListName = regexp.MustCompile(`(base\.locationdefinition|base\.locationranking|mas\.locationgroup|mas\.location)(?:[^a-z]|$)`)

// bsonText is v as relaxed extended JSON, to look for names in it.
func bsonText(v any) string {
	b, err := bson.MarshalExtJSON(v, false, false)
	if err != nil {
		return ""
	}
	return string(b)
}

func toStrings(v any) []string {
	a, _ := v.(bson.A)
	out := make([]string, 0, len(a))
	for _, x := range a {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}
