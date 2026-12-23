package store

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The schema files (server/schema) are parsed as relaxed MongoDB Extended
// JSON into ordered bson.D values. Key order is therefore exactly as written
// in the file, which matters for compound index keys and for comparing
// validators with the database.

// fileDef mirrors one file in server/schema/collections.
type fileDef struct {
	Name           string     `bson:"name"`
	Version        int        `bson:"version"`
	Changelog      []string   `bson:"changelog"`
	Description    string     `bson:"description"` // template only
	History        bool       `bson:"history"`
	HistoryExclude []string   `bson:"historyExclude"`
	JSONSchema     bson.D     `bson:"jsonSchema"`
	Indexes        []indexDef `bson:"indexes"`
	// Statuses are the rules of the collection's status fields, by field.
	Statuses map[string]StatusRules `bson:"statuses"`
}

// typeDef mirrors one file in server/schema/types: a reusable piece of
// jsonSchema, referenced from collection files as {"yawmsType": "<name>"}.
type typeDef struct {
	Name        string   `bson:"name"`
	Version     int      `bson:"version"`
	Changelog   []string `bson:"changelog"`
	Description string   `bson:"description"`
	JSONSchema  bson.D   `bson:"jsonSchema"`
}

// typeRefKey marks a reference to a type file inside a jsonSchema. It is not
// a $jsonSchema keyword, so a reference that was not expanded can never reach
// MongoDB unnoticed (MongoDB rejects unknown keywords).
const typeRefKey = "yawmsType"

type indexDef struct {
	Name                    string `bson:"name"`
	Keys                    bson.D `bson:"keys"`
	Unique                  bool   `bson:"unique"`
	Sparse                  bool   `bson:"sparse"`
	PartialFilterExpression bson.D `bson:"partialFilterExpression"`
	// ExpireAfterSeconds makes a TTL index: MongoDB deletes a document this
	// many seconds after the date in the (single) indexed field.
	ExpireAfterSeconds *int32 `bson:"expireAfterSeconds"`
}

var (
	collectionFileKeys = []string{"name", "version", "changelog", "history", "historyExclude", "jsonSchema", "indexes", "statuses"}
	// The history template has no jsonSchema on purpose: history collections
	// get no validator, so a later schema change never applies to old entries.
	templateFileKeys = []string{"version", "changelog", "description", "indexes"}
	typeFileKeys     = []string{"name", "version", "changelog", "description", "jsonSchema"}
	indexKeys        = []string{"name", "keys", "unique", "sparse", "partialFilterExpression", "expireAfterSeconds"}

	collectionNameRE = regexp.MustCompile(`^[a-z][a-z0-9]*(\.[a-z][a-z0-9]*)+$`)
	typeNameRE       = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*$`)
)

const historyTemplateFile = "history.json"

// LoadDefinitions reads all collection definitions from fsys (see
// server/schema): collections/*.json, plus history.json as the template for
// the <name>.history collection of every collection with "history": true.
// References to types/*.json ({"yawmsType": "address"}) are replaced by the
// type's jsonSchema, so MongoDB receives the full validator.
//
// The result is ordered for EnsureSchema: base.schema first, then by name,
// so each history collection directly follows its main collection.
func LoadDefinitions(fsys fs.FS) ([]Collection, error) {
	paths, err := fs.Glob(fsys, "collections/*.json")
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no collection definitions found (collections/*.json)")
	}

	var tmpl fileDef
	if err := parseFile(fsys, historyTemplateFile, templateFileKeys, &tmpl); err != nil {
		return nil, err
	}
	tmpl.Name = "history template"
	if err := tmpl.validate(false); err != nil {
		return nil, fmt.Errorf("%s: %w", historyTemplateFile, err)
	}

	types, err := loadTypes(fsys)
	if err != nil {
		return nil, err
	}

	var defs []Collection
	seen := map[string]bool{}
	for _, p := range paths {
		var f fileDef
		if err := parseFile(fsys, p, collectionFileKeys, &f); err != nil {
			return nil, err
		}
		if want := strings.TrimSuffix(path.Base(p), ".json"); f.Name != want {
			return nil, fmt.Errorf("%s: name %q must match the file name %q", p, f.Name, want)
		}
		if strings.HasSuffix(f.Name, historySuffix) {
			return nil, fmt.Errorf("%s: history collections are generated from %s and cannot be defined directly", p, historyTemplateFile)
		}
		if !collectionNameRE.MatchString(f.Name) {
			return nil, fmt.Errorf("%s: collection name must be lowercase <area>.<entity>", p)
		}
		if seen[strings.ToLower(f.Name)] {
			return nil, fmt.Errorf("%s: duplicate collection name", p)
		}
		seen[strings.ToLower(f.Name)] = true

		used := map[string]bool{}
		expanded, err := expandTypes(f.JSONSchema, types, used)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		f.JSONSchema, _ = expanded.(bson.D)
		if err := f.validate(true); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}

		c := f.collection()
		for name := range used {
			c.Types = append(c.Types, name)
		}
		slices.Sort(c.Types)
		c.Upgrade = upgrades[f.Name]
		c.FormerName = formerNames[f.Name]
		defs = append(defs, c)

		if f.History {
			h := tmpl.collection()
			h.Name = f.Name + historySuffix
			h.HistoryOf = f.Name
			if c.FormerName != "" {
				h.FormerName = c.FormerName + historySuffix
			}
			h.Upgrade = backfillHistory(f.Name, f.HistoryExclude)
			defs = append(defs, h)
		}
	}

	if !seen[CollSchema] {
		return nil, fmt.Errorf("the definition of %s is missing", CollSchema)
	}

	sortDefinitions(defs)
	return defs, nil
}

// loadTypes reads types/*.json. Types cannot reference other types.
func loadTypes(fsys fs.FS) (map[string]bson.D, error) {
	paths, err := fs.Glob(fsys, "types/*.json")
	if err != nil {
		return nil, err
	}
	types := make(map[string]bson.D, len(paths))
	for _, p := range paths {
		var t typeDef
		if err := parseFile(fsys, p, typeFileKeys, &t); err != nil {
			return nil, err
		}
		switch {
		case t.Name != strings.TrimSuffix(path.Base(p), ".json"):
			return nil, fmt.Errorf("%s: name %q must match the file name", p, t.Name)
		case !typeNameRE.MatchString(t.Name):
			return nil, fmt.Errorf("%s: type name must be lowerCamelCase", p)
		case t.Version < 1:
			return nil, fmt.Errorf("%s: version must be >= 1", p)
		case len(t.JSONSchema) == 0:
			return nil, fmt.Errorf("%s: jsonSchema is missing", p)
		case hasTypeRef(t.JSONSchema):
			return nil, fmt.Errorf("%s: a type cannot reference another type", p)
		}
		types[t.Name] = t.JSONSchema
	}
	return types, nil
}

// expandTypes returns a deep copy of v in which every {"yawmsType": name}
// is replaced by a copy of that type's jsonSchema. used collects the names.
func expandTypes(v any, types map[string]bson.D, used map[string]bool) (any, error) {
	switch x := v.(type) {
	case bson.D:
		if ref := lookup(x, typeRefKey); ref != nil {
			name, _ := ref.(string)
			if len(x) != 1 {
				return nil, fmt.Errorf("%q must be the only key of its object (type %q)", typeRefKey, name)
			}
			t, ok := types[name]
			if !ok {
				return nil, fmt.Errorf("unknown type %q (no types/%s.json)", name, name)
			}
			used[name] = true
			return expandTypes(t, nil, nil) // types contain no references: this copies
		}
		out := make(bson.D, len(x))
		for i, el := range x {
			val, err := expandTypes(el.Value, types, used)
			if err != nil {
				return nil, err
			}
			out[i] = e(el.Key, val)
		}
		return out, nil
	case bson.A:
		out := make(bson.A, len(x))
		for i, item := range x {
			val, err := expandTypes(item, types, used)
			if err != nil {
				return nil, err
			}
			out[i] = val
		}
		return out, nil
	default:
		return v, nil
	}
}

func hasTypeRef(v any) bool {
	switch x := v.(type) {
	case bson.D:
		for _, el := range x {
			if el.Key == typeRefKey || hasTypeRef(el.Value) {
				return true
			}
		}
	case bson.A:
		for _, item := range x {
			if hasTypeRef(item) {
				return true
			}
		}
	}
	return false
}

// parseFile decodes one schema file into out, rejecting unknown keys so that
// a typo (e.g. "histroy") fails loudly instead of being ignored.
func parseFile(fsys fs.FS, p string, allowed []string, out any) error {
	data, err := fs.ReadFile(fsys, p)
	if err != nil {
		return err
	}
	var top bson.D
	if err := bson.UnmarshalExtJSON(data, false, &top); err != nil {
		return fmt.Errorf("%s: invalid JSON: %w", p, err)
	}
	for _, el := range top {
		if !slices.Contains(allowed, el.Key) {
			return fmt.Errorf("%s: unknown key %q", p, el.Key)
		}
		if el.Key == "indexes" {
			arr, _ := el.Value.(bson.A)
			for _, ix := range arr {
				ixd, _ := ix.(bson.D)
				for _, k := range ixd {
					if !slices.Contains(indexKeys, k.Key) {
						return fmt.Errorf("%s: unknown index key %q", p, k.Key)
					}
				}
			}
		}
	}
	if err := bson.UnmarshalExtJSON(data, false, out); err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	return nil
}

// validate checks a parsed file. withSchema: a jsonSchema is required
// (collection files); otherwise none is allowed (the history template).
func (f fileDef) validate(withSchema bool) error {
	if f.Version < 1 {
		return fmt.Errorf("version must be >= 1")
	}
	if withSchema {
		if len(f.JSONSchema) == 0 {
			return fmt.Errorf("jsonSchema is missing")
		}
		if bt, _ := lookup(f.JSONSchema, "bsonType").(string); bt != "object" {
			return fmt.Errorf(`jsonSchema must have "bsonType": "object"`)
		}
	}
	names := map[string]bool{}
	for i, ix := range f.Indexes {
		switch {
		case ix.Name == "":
			return fmt.Errorf("index %d has no name", i)
		case names[ix.Name]:
			return fmt.Errorf("duplicate index name %q", ix.Name)
		case len(ix.Keys) == 0:
			return fmt.Errorf("index %q has no keys", ix.Name)
		case ix.ExpireAfterSeconds != nil && (len(ix.Keys) != 1 || *ix.ExpireAfterSeconds < 0):
			return fmt.Errorf("index %q: a TTL index needs exactly one key and expireAfterSeconds >= 0", ix.Name)
		}
		names[ix.Name] = true
	}
	if len(f.HistoryExclude) > 0 && !f.History {
		return fmt.Errorf("historyExclude requires \"history\": true")
	}
	props, _ := lookup(f.JSONSchema, "properties").(bson.D)
	for _, x := range f.HistoryExclude {
		if lookup(props, x) == nil {
			return fmt.Errorf("historyExclude: field %q is not declared in jsonSchema.properties", x)
		}
	}
	for field, rules := range f.Statuses {
		if err := rules.validate(); err != nil {
			return fmt.Errorf("statuses.%s: %w", field, err)
		}
		prop, _ := lookup(props, field).(bson.D)
		enum, _ := lookup(prop, "enum").(bson.A)
		want := bson.A{}
		for _, v := range rules.Keys() {
			want = append(want, v)
		}
		if !slices.Equal(enum, want) {
			return fmt.Errorf("statuses.%s: the values must be the enum of the field in jsonSchema, in the same order", field)
		}
	}
	return nil
}

func (f fileDef) collection() Collection {
	c := Collection{
		Name:           f.Name,
		Version:        f.Version,
		Schema:         f.JSONSchema,
		History:        f.History,
		HistoryExclude: f.HistoryExclude,
	}
	if len(f.Statuses) > 0 {
		c.Statuses = make(map[string]StatusRules, len(f.Statuses))
		for field, rules := range f.Statuses {
			for i := range rules.Values {
				rules.Values[i].System = true
			}
			c.Statuses[field] = rules
		}
	}
	for _, ix := range f.Indexes {
		o := options.Index().SetName(ix.Name)
		if ix.Unique {
			o.SetUnique(true)
		}
		if ix.Sparse {
			o.SetSparse(true)
		}
		if len(ix.PartialFilterExpression) > 0 {
			o.SetPartialFilterExpression(ix.PartialFilterExpression)
		}
		if ix.ExpireAfterSeconds != nil {
			o.SetExpireAfterSeconds(*ix.ExpireAfterSeconds)
		}
		c.Indexes = append(c.Indexes, mongo.IndexModel{Keys: ix.Keys, Options: o})
	}
	return c
}
