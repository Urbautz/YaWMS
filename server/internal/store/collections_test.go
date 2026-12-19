package store

import (
	"regexp"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/password"
)

// TestCollectionDefinitions catches mistakes in the definitions before they
// reach a database.
func TestCollectionDefinitions(t *testing.T) {
	defs := Collections()
	if defs[0].Name != CollSchema {
		t.Errorf("first collection must be %s, got %s", CollSchema, defs[0].Name)
	}
	seen := map[string]bool{}
	for _, d := range defs {
		t.Run(d.Name, func(t *testing.T) {
			if seen[strings.ToLower(d.Name)] {
				t.Errorf("duplicate (case-insensitive) collection name")
			}
			seen[strings.ToLower(d.Name)] = true
			if d.Name != strings.ToLower(d.Name) {
				t.Errorf("collection names must be lowercase")
			}
			if d.Version < 1 {
				t.Errorf("version must be >= 1, got %d", d.Version)
			}
			if _, err := bson.Marshal(d.validator()); err != nil {
				t.Fatalf("validator does not marshal: %v", err)
			}
			checkObject(t, d.Name, d.Schema)
		})
	}
}

// checkObject verifies, recursively, that every required field is declared in
// properties, and that every pattern compiles.
func checkObject(t *testing.T, path string, schema bson.D) {
	t.Helper()
	m := toMap(schema)
	if p, ok := m["pattern"].(string); ok {
		if _, err := regexp.Compile(p); err != nil {
			t.Errorf("%s: pattern does not compile: %v", path, err)
		}
	}
	if items, ok := m["items"].(bson.D); ok {
		checkObject(t, path+"[]", items)
	}
	props, ok := m["properties"]
	if !ok {
		return
	}
	declared := map[string]bool{}
	for _, p := range props.(bson.D) {
		declared[p.Key] = true
		checkObject(t, path+"."+p.Key, p.Value.(bson.D))
	}
	for _, r := range m["required"].([]string) {
		if !declared[r] {
			t.Errorf("%s: required field %q is not declared in properties", path, r)
		}
	}
}

func toMap(d bson.D) map[string]any {
	m := make(map[string]any, len(d))
	for _, el := range d {
		m[el.Key] = el.Value
	}
	return m
}

func TestPasswordHashPattern(t *testing.T) {
	re := regexp.MustCompile(passwordHashPattern)
	generated, err := password.Hash("wms")
	if err != nil {
		t.Fatal(err)
	}
	if !re.MatchString(generated) {
		t.Errorf("validator pattern rejects a hash from package password: %s", generated)
	}
	good := "$argon2id$v=19$m=65536,t=3,p=4$c29tZXNhbHQ$RdescudvJCsgt3ub+b+dWRWJTmaaJObG"
	for _, bad := range []string{"secret", "", "$2b$10$abcdefghijklmnopqrstuv", "$argon2i$v=19$m=65536,t=3,p=4$c2FsdA$aGFzaA"} {
		if re.MatchString(bad) {
			t.Errorf("pattern accepts %q", bad)
		}
	}
	if !re.MatchString(good) {
		t.Errorf("pattern rejects a valid argon2id hash")
	}
}
