package store

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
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
	History        bool       `bson:"history"`
	HistoryExclude []string   `bson:"historyExclude"`
	JSONSchema     bson.D     `bson:"jsonSchema"`
	Indexes        []indexDef `bson:"indexes"`
}

type indexDef struct {
	Name                    string `bson:"name"`
	Keys                    bson.D `bson:"keys"`
	Unique                  bool   `bson:"unique"`
	Sparse                  bool   `bson:"sparse"`
	PartialFilterExpression bson.D `bson:"partialFilterExpression"`
}

var (
	collectionFileKeys = []string{"name", "version", "changelog", "history", "historyExclude", "jsonSchema", "indexes"}
	templateFileKeys   = []string{"version", "changelog", "jsonSchema", "indexes"}
	indexKeys          = []string{"name", "keys", "unique", "sparse", "partialFilterExpression"}

	collectionNameRE = regexp.MustCompile(`^[a-z][a-z0-9]*(\.[a-z][a-z0-9]*)+$`)
)

const historyTemplateFile = "history.json"

// LoadDefinitions reads all collection definitions from fsys (see
// server/schema): collections/*.json, plus history.json as the template for
// the <name>.history collection of every collection with "history": true.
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
	if err := tmpl.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", historyTemplateFile, err)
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
		if err := f.validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}

		c := f.collection()
		c.Upgrade = upgrades[f.Name]
		defs = append(defs, c)

		if f.History {
			h := tmpl.collection()
			h.Name = f.Name + historySuffix
			h.HistoryOf = f.Name
			h.Upgrade = backfillHistory(f.Name, f.HistoryExclude)
			defs = append(defs, h)
		}
	}

	if !seen[CollSchema] {
		return nil, fmt.Errorf("the definition of %s is missing", CollSchema)
	}

	sort.SliceStable(defs, func(i, j int) bool {
		if defs[i].Name == CollSchema || defs[j].Name == CollSchema {
			return defs[i].Name == CollSchema
		}
		return defs[i].Name < defs[j].Name
	})
	return defs, nil
}

// parseFile decodes one schema file into out, rejecting unknown keys so that
// a typo (e.g. "histroy") fails loudly instead of being ignored.
func parseFile(fsys fs.FS, p string, allowed []string, out *fileDef) error {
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

func (f fileDef) validate() error {
	if f.Version < 1 {
		return fmt.Errorf("version must be >= 1")
	}
	if len(f.JSONSchema) == 0 {
		return fmt.Errorf("jsonSchema is missing")
	}
	if bt, _ := lookup(f.JSONSchema, "bsonType").(string); bt != "object" {
		return fmt.Errorf(`jsonSchema must have "bsonType": "object"`)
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
		c.Indexes = append(c.Indexes, mongo.IndexModel{Keys: ix.Keys, Options: o})
	}
	return c
}
