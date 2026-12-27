package yawmstest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Helpers of the list steps, moved with them from internal/list.

// engines remembers the catalog and store each engine was made with.
var engines sync.Map // *list.Engine → engineOf

type engineOf struct {
	cat *list.Catalog
	s   *store.Store
}

// newEngine is list.NewEngine, remembering its catalog and store.
func newEngine(s *store.Store, cat *list.Catalog) *list.Engine {
	en := list.NewEngine(s, cat)
	engines.Store(en, engineOf{cat: cat, s: s})
	return en
}

func catalogOf(en *list.Engine) *list.Catalog {
	v, _ := engines.Load(en)
	return v.(engineOf).cat
}

func storeOf(en *list.Engine) *store.Store {
	v, _ := engines.Load(en)
	return v.(engineOf).s
}

// testEngine is the step's database with the schema and the initial data
// (WEB, FORKLIFT 2500 kg, PALLET_JACK 2000 kg, MANUAL 25 kg), and an engine
// with the system lists on it.
func testEngine(t *TB) (context.Context, *list.Engine, *store.Store) {
	t.Helper()
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	if _, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "wms"}); err != nil {
		t.Fatal(err)
	}
	return ctx, newEngine(s, list.NewCatalog(defs, nil)), s
}

func loadFiles(t *TB) []store.Collection { return loadDefs(t) }

func rowCodesOf(rows []list.Row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r["code"].(string))
	}
	return out
}

// rowCodes returns the values of a codes field of a row.
func rowCodes(v any) []string {
	var out []string
	switch x := v.(type) {
	case []string:
		out = append(out, x...)
	case []any:
		for _, c := range x {
			if s, ok := c.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

// collectionID is the id of a collection of YaWMS in base.collection.
func collectionID(name string) bson.ObjectID {
	sum := sha256.Sum256([]byte(name))
	return bson.ObjectID(sum[:12])
}

func mustLoc(t *TB, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// saveRow is Engine.Save without the secret.
func saveRow(ctx context.Context, en *list.Engine, l *list.List, req list.SaveRequest, actor string) (list.Row, error) {
	row, _, err := en.Save(ctx, l, req, actor)
	return row, err
}

func errString(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

func isInUse(err error, title string) bool {
	var ue *list.InUseError
	return errors.As(err, &ue) && slices.ContainsFunc(ue.Uses, func(u list.Use) bool { return u.Title == title })
}

func isReason(err error, reason string) bool {
	var fe *list.FilterError
	return errors.As(err, &fe) && fe.Reason == reason
}

// findRow returns the row of l whose key is key.
func findRow(t *TB, en *list.Engine, l *list.List, key string) list.Row {
	t.Helper()
	res, err := en.Query(t.Context(), l, list.Query{Filter: node(t, `{"field":"`+l.Key+`","op":"eq","value":"`+key+`"}`)})
	if err != nil || len(res.Rows) != 1 {
		t.Fatalf("%s %s: %+v, %v", l.ID, key, res, err)
	}
	return res.Rows[0]
}

func node(t *TB, js string) *list.Node {
	t.Helper()
	var n list.Node
	if err := json.Unmarshal([]byte(js), &n); err != nil {
		t.Fatalf("bad test JSON %s: %v", js, err)
	}
	return &n
}

func values(t *TB, js string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(js), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// testCatalog holds the system lists.
func testCatalog(t *TB) *list.Catalog { return list.NewCatalog(loadDefs(t), nil) }

func deviceTypes(t *TB) *list.List {
	t.Helper()
	l, ok := testCatalog(t).Get("base.devicetype")
	if !ok {
		t.Fatal("list base.devicetype missing")
	}
	return l
}

// fieldOptions are the options of the field name of l.
func fieldOptions(t *TB, l *list.List, name string) []store.StatusValue {
	t.Helper()
	for _, f := range l.Fields {
		if f.Name == name {
			return f.Options
		}
	}
	t.Fatalf("%s: no field %s", l.ID, name)
	return nil
}
