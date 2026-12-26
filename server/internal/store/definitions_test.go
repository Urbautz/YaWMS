package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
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

	for name, former := range formerNames {
		if _, ok := byName[name]; !ok {
			t.Errorf("former name registered for unknown collection %q", name)
		}
		if _, ok := byName[former]; ok {
			t.Errorf("%q is the former name of %q, but still defined", former, name)
		}
	}

	for _, d := range defs {
		t.Run(d.Name, func(t *testing.T) {
			if d.HistoryOf == "" {
				if d.validator() == nil {
					t.Fatal("collection has no validator")
				}
				if _, err := bson.Marshal(d.validator()); err != nil {
					t.Fatalf("validator does not marshal: %v", err)
				}
				checkSchemaNode(t, d.Name, d.Schema)
			}

			switch {
			case d.HistoryOf != "":
				if d.validator() != nil {
					t.Errorf("history collections must have no validator, so later changes never apply to old entries")
				}
				if !byName[d.HistoryOf].History {
					t.Errorf("history collection without versioned main collection")
				}
			case d.Name == CollSchema:
				// managed by Dad itself, not versioned
			case d.Name == fileBucket+".files" || d.Name == fileBucket+".chunks":
				// GridFS: written once by the driver, never changed (notes.go)
				if d.History {
					t.Errorf("GridFS collections must not be versioned")
				}
			case strings.HasPrefix(d.Name, "sys.") && !d.History:
				// runtime state (heartbeats, leases): changes every few seconds. What
				// users write (comments, documents, views) is versioned like master data.
				if slices.Contains([]string{CollComment, CollDocument, CollView}, d.Name) {
					t.Errorf("must be versioned: users write it")
				}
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

// TestWorkflowRuns: every versioned collection, of the schema files and
// individual ones, has workflowRuns (the type workflowRuns), so a workflow
// run can be named in any document its change started; the schema of the
// individual collections is the type's.
func TestWorkflowRuns(t *testing.T) {
	types, err := loadTypes(schema.FS)
	if err != nil {
		t.Fatal(err)
	}
	want, err := bson.MarshalExtJSON(types["workflowRuns"], true, false)
	if err != nil {
		t.Fatal(err)
	}
	check := func(name string, s bson.D) {
		props, _ := lookup(s, "properties").(bson.D)
		got, err := bson.MarshalExtJSON(lookup(props, WorkflowRunsField), true, false)
		if err != nil || string(got) != string(want) {
			t.Errorf("%s: %s = %s, want the type workflowRuns %s", name, WorkflowRunsField, got, want)
		}
	}
	for _, d := range loadDefs(t) {
		if d.History && d.HistoryOf == "" {
			check(d.Name, d.Schema)
		}
	}
	check("individual collections", individualSchema())
}

// checkSchemaNode verifies, recursively, that every required field is declared
// in properties and that every pattern compiles. Subschemas of anyOf, oneOf
// and allOf may require fields declared by the enclosing node (inherited).
func checkSchemaNode(t *testing.T, path string, node bson.D, inherited ...map[string]bool) {
	t.Helper()
	if p, ok := lookup(node, "pattern").(string); ok {
		if _, err := regexp.Compile(p); err != nil {
			t.Errorf("%s: pattern does not compile: %v", path, err)
		}
	}
	switch items := lookup(node, "items").(type) {
	case bson.D:
		checkSchemaNode(t, path+"[]", items)
	case bson.A:
		for i, it := range items {
			if sub, ok := it.(bson.D); ok {
				checkSchemaNode(t, fmt.Sprintf("%s[%d]", path, i), sub)
			}
		}
	}

	declared := map[string]bool{}
	for _, m := range inherited {
		for k := range m {
			declared[k] = true
		}
	}
	props, _ := lookup(node, "properties").(bson.D)
	for _, p := range props {
		declared[p.Key] = true
		sub, ok := p.Value.(bson.D)
		if !ok {
			t.Errorf("%s.%s: property schema must be an object", path, p.Key)
			continue
		}
		checkSchemaNode(t, path+"."+p.Key, sub)
	}
	for _, kw := range []string{"anyOf", "oneOf", "allOf"} {
		arr, _ := lookup(node, kw).(bson.A)
		for i, it := range arr {
			sub, ok := it.(bson.D)
			if !ok {
				t.Errorf("%s.%s[%d]: must be an object", path, kw, i)
				continue
			}
			checkSchemaNode(t, fmt.Sprintf("%s.%s[%d]", path, kw, i), sub, declared)
		}
	}
	for r := range requiredOf(node) {
		if !declared[r] {
			t.Errorf("%s: required field %q is not declared in properties", path, r)
		}
	}
}

// TestTypesUsed: every type file is used by at least one collection, and no
// reference survives expansion.
func TestTypesUsed(t *testing.T) {
	types, err := loadTypes(schema.FS)
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, d := range loadDefs(t) {
		for _, name := range d.Types {
			used[name] = true
		}
		if hasTypeRef(d.Schema) {
			t.Errorf("%s: unexpanded %q", d.Name, typeRefKey)
		}
	}
	for name := range types {
		if !used[name] {
			t.Errorf("type %q is not used by any collection", name)
		}
	}
}

// The lock file records the version and a hash of the full (expanded)
// validator of each collection. It catches a validator change without a
// version bump, which Dad would otherwise only report as drift at runtime;
// that includes a change to a shared type, which alters every collection
// using it.
const lockFile = "../../schema/schema.lock.json"

var updateLock = flag.Bool("update-lock", false, "record the current validators in server/schema/schema.lock.json")

type lockEntry struct {
	Version         int    `json:"version"`
	ValidatorSHA256 string `json:"validatorSha256"`
}

func TestSchemaLock(t *testing.T) {
	current := map[string]lockEntry{}
	for _, d := range loadDefs(t) {
		if d.HistoryOf != "" {
			continue // no validator
		}
		raw, err := bson.Marshal(d.validator())
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		current[d.Name] = lockEntry{Version: d.Version, ValidatorSHA256: hex.EncodeToString(sum[:])}
	}

	locked := map[string]lockEntry{}
	if data, err := os.ReadFile(lockFile); err == nil {
		if err := json.Unmarshal(data, &locked); err != nil {
			t.Fatalf("%s: %v", lockFile, err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}

	const how = "go test ./internal/store -run TestSchemaLock -update-lock"
	for name, cur := range current {
		old, ok := locked[name]
		if ok && old.Version == cur.Version && old.ValidatorSHA256 != cur.ValidatorSHA256 {
			// Never recorded, not even with -update-lock: the version must go up.
			t.Errorf("%s: validator changed but version is still %d; raise the version in its schema file "+
				"(for a change to a shared type: in every collection that uses it)", name, cur.Version)
			continue
		}
		if !*updateLock && (!ok || old != cur) {
			t.Errorf("%s: v%d is not recorded in schema.lock.json; run: %s", name, cur.Version, how)
		}
	}
	for name := range locked {
		if _, ok := current[name]; !ok && !*updateLock {
			t.Errorf("%s: in schema.lock.json but no longer defined; run: %s", name, how)
		}
	}

	if *updateLock && !t.Failed() {
		data, err := json.MarshalIndent(current, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(lockFile, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", lockFile)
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
	testTemplate = `{"version": 1, "description": "test", "indexes": []}`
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
		"history template with a validator": {
			"history.json": {Data: []byte(`{"version": 1, "jsonSchema": {"bsonType": "object"}, "indexes": []}`)},
		},
		"description in a collection file": {
			"collections/base.x.json": {Data: []byte(`{"name": "base.x", "version": 1, "description": "x", "jsonSchema": {"bsonType": "object"}}`)},
		},
		"unknown type": {
			"collections/base.x.json": {Data: []byte(`{"name": "base.x", "version": 1,
				"jsonSchema": {"bsonType": "object", "properties": {"a": {"yawmsType": "nope"}}}}`)},
		},
		"type reference with other keys": {
			"types/t.json": {Data: []byte(`{"name": "t", "version": 1, "jsonSchema": {"bsonType": "string"}}`)},
			"collections/base.x.json": {Data: []byte(`{"name": "base.x", "version": 1,
				"jsonSchema": {"bsonType": "object", "properties": {"a": {"yawmsType": "t", "description": "x"}}}}`)},
		},
		"type referencing a type": {
			"types/t.json": {Data: []byte(`{"name": "t", "version": 1, "jsonSchema": {"bsonType": "object", "properties": {"u": {"yawmsType": "t"}}}}`)},
		},
		"type name differs from file name": {
			"types/t.json": {Data: []byte(`{"name": "u", "version": 1, "jsonSchema": {"bsonType": "string"}}`)},
		},
		"unknown key in type": {
			"types/t.json": {Data: []byte(`{"name": "t", "version": 1, "history": true, "jsonSchema": {"bsonType": "string"}}`)},
		},
	}
	for name, fsys := range cases {
		t.Run(name, func(t *testing.T) {
			if _, ok := fsys["history.json"]; !ok {
				fsys["history.json"] = &fstest.MapFile{Data: []byte(testTemplate)}
			}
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

	t.Run("type expansion", func(t *testing.T) {
		fsys := fstest.MapFS{
			"history.json":                 {Data: []byte(testTemplate)},
			"collections/base.schema.json": {Data: []byte(testSchema)},
			"types/pair.json":              {Data: []byte(`{"name": "pair", "version": 1, "jsonSchema": {"bsonType": "array", "items": [{"bsonType": "int"}]}}`)},
			"collections/base.x.json": {Data: []byte(`{"name": "base.x", "version": 1, "jsonSchema": {"bsonType": "object",
				"properties": {"a": {"yawmsType": "pair"}, "b": {"yawmsType": "pair"}}}}`)},
		}
		defs, err := LoadDefinitions(fsys)
		if err != nil {
			t.Fatal(err)
		}
		x := defs[1]
		if len(x.Types) != 1 || x.Types[0] != "pair" {
			t.Errorf("Types = %v", x.Types)
		}
		props := lookup(x.Schema, "properties").(bson.D)
		a, b := lookup(props, "a").(bson.D), lookup(props, "b").(bson.D)
		if lookup(a, "bsonType") != "array" || lookup(b, "bsonType") != "array" {
			t.Fatalf("not expanded: %v", props)
		}
		// each use is an independent copy
		a[0] = e("bsonType", "changed")
		if lookup(b, "bsonType") != "array" {
			t.Error("expanded types share memory")
		}
	})
}

func TestValidatorMatchesNone(t *testing.T) {
	raw := func(d bson.D) bson.Raw {
		b, err := bson.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	cases := []struct {
		name string
		opts bson.D
		want bool
	}{
		{"no options", bson.D{}, true},
		{"empty validator", bson.D{e("validator", bson.D{}), e("validationLevel", "strict")}, true},
		{"has validator", bson.D{e("validator", bson.D{e("$jsonSchema", bson.D{e("bsonType", "object")})})}, false},
	}
	for _, c := range cases {
		got, err := validatorMatches(raw(c.opts), nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %v, %v; want %v", c.name, got, err, c.want)
		}
	}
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
