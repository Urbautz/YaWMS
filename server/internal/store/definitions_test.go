package store

import (
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/password"
	"github.com/Urbautz/YaWMS/server/schema"
)

func loadDefs(t *testing.T) []Collection {
	t.Helper()
	defs, err := LoadDefinitions(schema.FS)
	if err != nil {
		t.Fatalf("LoadDefinitions: %v", err)
	}
	return defs
}

// TestSchemaFiles checks the real schema files, so mistakes are caught by
// `go test` instead of at Dad's startup.
func TestSchemaFiles(t *testing.T) {
	defs := loadDefs(t)
	if defs[0].Name != CollSchema {
		t.Errorf("first collection must be %s, got %s", CollSchema, defs[0].Name)
	}
	byName := map[string]Collection{}
	for _, d := range defs {
		byName[d.Name] = d
	}
	for name := range upgrades {
		if _, ok := byName[name]; !ok {
			t.Errorf("upgrade registered for unknown collection %q", name)
		}
	}

	for _, d := range defs {
		t.Run(d.Name, func(t *testing.T) {
			if _, err := bson.Marshal(d.validator()); err != nil {
				t.Fatalf("validator does not marshal: %v", err)
			}
			checkSchemaNode(t, d.Name, d.Schema)

			switch {
			case d.HistoryOf != "":
				if !byName[d.HistoryOf].History {
					t.Errorf("history collection without versioned main collection")
				}
			case d.Name == CollSchema:
				// managed by Dad itself, not versioned
			case !d.History:
				t.Errorf(`master data must be versioned: set "history": true`)
			default:
				if _, ok := byName[d.Name+historySuffix]; !ok {
					t.Errorf("history collection %s%s missing", d.Name, historySuffix)
				}
				req := requiredOf(d.Schema)
				for _, f := range []string{"_id", "createdAt", "updatedAt", "version"} {
					if !req[f] {
						t.Errorf("versioned collection must require %q", f)
					}
				}
			}
		})
	}
}

// checkSchemaNode verifies, recursively, that every required field is declared
// in properties and that every pattern compiles.
func checkSchemaNode(t *testing.T, path string, node bson.D) {
	t.Helper()
	if p, ok := lookup(node, "pattern").(string); ok {
		if _, err := regexp.Compile(p); err != nil {
			t.Errorf("%s: pattern does not compile: %v", path, err)
		}
	}
	if items, ok := lookup(node, "items").(bson.D); ok {
		checkSchemaNode(t, path+"[]", items)
	}
	props, ok := lookup(node, "properties").(bson.D)
	if !ok {
		return
	}
	declared := map[string]bool{}
	for _, p := range props {
		declared[p.Key] = true
		sub, ok := p.Value.(bson.D)
		if !ok {
			t.Errorf("%s.%s: property schema must be an object", path, p.Key)
			continue
		}
		checkSchemaNode(t, path+"."+p.Key, sub)
	}
	for r := range requiredOf(node) {
		if !declared[r] {
			t.Errorf("%s: required field %q is not declared in properties", path, r)
		}
	}
}

func requiredOf(node bson.D) map[string]bool {
	out := map[string]bool{}
	arr, _ := lookup(node, "required").(bson.A)
	for _, v := range arr {
		if s, ok := v.(string); ok {
			out[s] = true
		}
	}
	return out
}

func TestPasswordHashPattern(t *testing.T) {
	var user Collection
	for _, d := range loadDefs(t) {
		if d.Name == CollUser {
			user = d
		}
	}
	props, _ := lookup(user.Schema, "properties").(bson.D)
	ph, _ := lookup(props, "passwordHash").(bson.D)
	re := regexp.MustCompile(lookup(ph, "pattern").(string))

	generated, err := password.Hash("wms")
	if err != nil {
		t.Fatal(err)
	}
	if !re.MatchString(generated) {
		t.Errorf("validator pattern rejects a hash from package password: %s", generated)
	}
	for _, bad := range []string{"secret", "", "$2b$10$abcdefghijklmnopqrstuv", "$argon2i$v=19$m=65536,t=3,p=4$c2FsdA$aGFzaA"} {
		if re.MatchString(bad) {
			t.Errorf("pattern accepts %q", bad)
		}
	}
}

// minimal valid schema files for loader error tests
const (
	testTemplate = `{"version": 1, "jsonSchema": {"bsonType": "object"}, "indexes": []}`
	testSchema   = `{"name": "base.schema", "version": 1, "jsonSchema": {"bsonType": "object"}}`
)

func TestLoadDefinitionsErrors(t *testing.T) {
	cases := map[string]fstest.MapFS{
		"unknown key": {
			"collections/base.x.json": {Data: []byte(`{"name": "base.x", "version": 1, "histroy": true, "jsonSchema": {"bsonType": "object"}}`)},
		},
		"name differs from file name": {
			"collections/base.x.json": {Data: []byte(`{"name": "base.y", "version": 1, "jsonSchema": {"bsonType": "object"}}`)},
		},
		"history collection defined directly": {
			"collections/base.x.history.json": {Data: []byte(`{"name": "base.x.history", "version": 1, "jsonSchema": {"bsonType": "object"}}`)},
		},
		"version 0": {
			"collections/base.x.json": {Data: []byte(`{"name": "base.x", "version": 0, "jsonSchema": {"bsonType": "object"}}`)},
		},
		"uppercase name": {
			"collections/Base.X.json": {Data: []byte(`{"name": "Base.X", "version": 1, "jsonSchema": {"bsonType": "object"}}`)},
		},
		"invalid JSON": {
			"collections/base.x.json": {Data: []byte(`{"name": "base.x", `)},
		},
		"historyExclude of undeclared field": {
			"collections/base.x.json": {Data: []byte(`{"name": "base.x", "version": 1, "history": true, "historyExclude": ["secret"],
				"jsonSchema": {"bsonType": "object", "properties": {"a": {"bsonType": "string"}}}}`)},
		},
		"duplicate index name": {
			"collections/base.x.json": {Data: []byte(`{"name": "base.x", "version": 1, "jsonSchema": {"bsonType": "object"},
				"indexes": [{"name": "a", "keys": {"a": 1}}, {"name": "a", "keys": {"b": 1}}]}`)},
		},
		"unknown index key": {
			"collections/base.x.json": {Data: []byte(`{"name": "base.x", "version": 1, "jsonSchema": {"bsonType": "object"},
				"indexes": [{"name": "a", "keys": {"a": 1}, "uniqe": true}]}`)},
		},
	}
	for name, fsys := range cases {
		t.Run(name, func(t *testing.T) {
			fsys["history.json"] = &fstest.MapFile{Data: []byte(testTemplate)}
			fsys["collections/base.schema.json"] = &fstest.MapFile{Data: []byte(testSchema)}
			if _, err := LoadDefinitions(fsys); err == nil {
				t.Error("expected an error")
			}
		})
	}

	t.Run("valid minimal set", func(t *testing.T) {
		fsys := fstest.MapFS{
			"history.json":                 {Data: []byte(testTemplate)},
			"collections/base.schema.json": {Data: []byte(testSchema)},
			"collections/base.x.json": {Data: []byte(`{"name": "base.x", "version": 1, "history": true,
				"jsonSchema": {"bsonType": "object"}, "indexes": [{"name": "ab", "keys": {"b": 1, "a": -1}}]}`)},
		}
		defs, err := LoadDefinitions(fsys)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, d := range defs {
			names = append(names, d.Name)
		}
		if got := strings.Join(names, ","); got != "base.schema,base.x,base.x.history" {
			t.Errorf("order = %s", got)
		}
		// compound index key order must be preserved exactly as written
		keys := defs[1].Indexes[0].Keys.(bson.D)
		if keys[0].Key != "b" || keys[1].Key != "a" {
			t.Errorf("index key order not preserved: %v", keys)
		}
	})
}

func TestHistoryEntryRedaction(t *testing.T) {
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	state := bson.D{e("_id", "x"), e("username", "admin"), e("passwordHash", "$argon2id$…"), e("roles", bson.A{"ADMIN"}), e("version", 2)}

	entry := historyEntry("x", 2, "update", at, "user:admin", state, []string{"passwordHash"}, []string{"passwordHash"})
	data := lookup(entry, "data").(bson.D)
	if lookup(data, "passwordHash") != nil || lookup(data, "_id") != nil {
		t.Errorf("data must not contain passwordHash or _id: %v", data)
	}
	if lookup(data, "username") != "admin" {
		t.Errorf("data is missing regular fields: %v", data)
	}
	if r, _ := lookup(entry, "redacted").(bson.A); len(r) != 1 || r[0] != "passwordHash" {
		t.Errorf("redacted = %v, want [passwordHash]", r)
	}

	entry = historyEntry("x", 3, "update", at, "user:admin", state, []string{"passwordHash"}, []string{"roles"})
	if lookup(entry, "redacted") != nil {
		t.Error("redacted must be absent when no excluded field changed")
	}
}
