package location

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Result is what Upsert did.
type Result struct {
	GroupsCreated     int `json:"groupsCreated"`
	GroupsActivated   int `json:"groupsActivated"`
	GroupsDeactivated int `json:"groupsDeactivated"`
	Created           int `json:"created"`
	Updated           int `json:"updated"`
	Unchanged         int `json:"unchanged"`
	Deactivated       int `json:"deactivated"`
}

func (r Result) String() string {
	s := fmt.Sprintf("locations: %d created, %d updated, %d unchanged, %d deactivated; groups: %d created",
		r.Created, r.Updated, r.Unchanged, r.Deactivated, r.GroupsCreated)
	if r.GroupsActivated > 0 {
		s += fmt.Sprintf(", %d activated", r.GroupsActivated)
	}
	if r.GroupsDeactivated > 0 {
		s += fmt.Sprintf(", %d deactivated", r.GroupsDeactivated)
	}
	return s
}

// Add adds the counts of o to r.
func (r *Result) Add(o Result) {
	r.GroupsCreated += o.GroupsCreated
	r.GroupsActivated += o.GroupsActivated
	r.GroupsDeactivated += o.GroupsDeactivated
	r.Created += o.Created
	r.Updated += o.Updated
	r.Unchanged += o.Unchanged
	r.Deactivated += o.Deactivated
}

// ErrInvalid: the definition, or one of its rankings, does not pass its checks.
var ErrInvalid = errors.New("invalid location definition")

// ErrConflict: an active location of another definition has a code that the
// definition creates.
var ErrConflict = errors.New("locations of another definition have the same codes")

// optional are the properties of a location that are left out when they
// have no value, so an update removes them.
var optional = []string{"storeInSelector", "lengthMm", "widthMm", "heightMm", "groupWidthMm", "maxWeightMg",
	"maxDevices", "responsibleUser", "costCenter", "costValue", "ranks"}

// LoadDefinition reads the definition code.
func LoadDefinition(ctx context.Context, db *mongo.Database, code string) (Definition, error) {
	var def Definition
	err := db.Collection(store.CollLocationDefinition).FindOne(ctx, bson.D{{Key: "code", Value: code}}).Decode(&def)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return def, fmt.Errorf("location definition %s: %w", code, store.ErrNotFound)
	}
	return def, err
}

// Upsert creates and updates the groups and the locations of the definition
// code, as actor, and ranks the locations by the active rankings of the
// definition. Locations and groups it no longer creates (all of them, if it
// is inactive) become inactive; nothing is deleted. It changes only what
// differs, so running it again changes nothing, and after a failure it
// takes up where it stopped.
func Upsert(ctx context.Context, s *store.Store, code, actor string) (Result, error) {
	var res Result
	db := s.DB()
	def, err := LoadDefinition(ctx, db, code)
	if err != nil {
		return res, err
	}
	if errs := def.Check(); errs != nil {
		return res, fmt.Errorf("%w %s: %s", ErrInvalid, code, reasons(errs))
	}
	var rankings []Ranking
	if err := find(ctx, db, store.CollLocationRanking, bson.D{{Key: "definition", Value: code}, {Key: "active", Value: true}}, &rankings); err != nil {
		return res, err
	}
	for _, r := range rankings {
		if errs := def.CheckRanking(r); errs != nil {
			return res, fmt.Errorf("%w %s, ranking %s: %s", ErrInvalid, code, r.RankingType, reasons(errs))
		}
	}
	var locs []Location
	if def.Active {
		locs = def.Generate()
	}

	// The groups first: their properties go to the locations.
	groups, gres, err := upsertGroups(ctx, s, def, locs, actor)
	res.Add(gres)
	if err != nil {
		return res, err
	}

	// The locations as they should be.
	ranked := make([]Ranked, len(locs))
	for i := range locs {
		ranked[i] = Ranked{Location: &locs[i], Props: map[string]int64{}}
		for _, g := range locs[i].Groups {
			for k, v := range groups[g] {
				if n, ok := v.(int64); ok {
					ranked[i].Props[k] = n
				}
			}
		}
	}
	ranks := map[string]map[string]int64{} // by ranking type
	for _, r := range rankings {
		ranks[r.RankingType] = def.Ranks(r, ranked)
	}
	want := make(map[string]bson.D, len(locs))
	for _, l := range locs {
		want[l.Code] = locationDoc(def, l, groups, ranks)
	}

	// The locations as they are: those of the definition, and the others of
	// the warehouse with the same codes.
	var have []bson.D
	if err := find(ctx, db, store.CollLocation, bson.D{{Key: "definition", Value: code}}, &have); err != nil {
		return res, err
	}
	byCode := make(map[string]bson.D, len(have))
	for _, d := range have {
		byCode[str(d, "code")] = d
	}
	var others []bson.D
	err = find(ctx, db, store.CollLocation, bson.D{{Key: "warehouse", Value: def.Warehouse}, {Key: "definition", Value: bson.D{{Key: "$ne", Value: code}}}}, &others,
		options.Find().SetProjection(bson.D{{Key: "code", Value: 1}, {Key: "active", Value: 1}, {Key: "definition", Value: 1}}))
	if err != nil {
		return res, err
	}
	var taken, conflicts []string
	for _, o := range others {
		c := str(o, "code")
		if _, ok := want[c]; !ok {
			continue
		}
		if active, _ := lookup(o, "active").(bool); active {
			conflicts = append(conflicts, c+" ("+str(o, "definition")+")")
		} else {
			taken = append(taken, c) // inactive: this definition takes it over
		}
	}
	if len(conflicts) > 0 {
		slices.Sort(conflicts)
		return res, fmt.Errorf("%w: %s", ErrConflict, firstOf(conflicts, 10))
	}
	if len(taken) > 0 {
		var full []bson.D
		if err := find(ctx, db, store.CollLocation, bson.D{{Key: "warehouse", Value: def.Warehouse}, {Key: "code", Value: bson.D{{Key: "$in", Value: taken}}}}, &full); err != nil {
			return res, err
		}
		for _, d := range full {
			byCode[str(d, "code")] = d
		}
	}

	var inserts []bson.D
	var updates []store.BulkUpdate
	for _, l := range locs {
		w := want[l.Code]
		h, ok := byCode[l.Code]
		if !ok {
			inserts = append(inserts, w)
			continue
		}
		u, changed := diff(h, w)
		if !changed {
			res.Unchanged++
			continue
		}
		updates = append(updates, u)
	}
	nUpdates := len(updates)
	for _, h := range have {
		if _, ok := want[str(h, "code")]; ok {
			continue
		}
		if active, _ := lookup(h, "active").(bool); active {
			u := store.BulkUpdate{ID: lookup(h, "_id"), Version: version(h), Set: bson.D{{Key: "active", Value: false}}}
			if lookup(h, "ranks") != nil {
				u.Unset = []string{"ranks"}
			}
			updates = append(updates, u)
		}
	}
	n, err := s.InsertVersionedMany(ctx, store.CollLocation, inserts, actor)
	res.Created += n
	if err != nil {
		return res, err
	}
	n, err = s.UpdateVersionedMany(ctx, store.CollLocation, updates, actor)
	res.Updated += min(n, nUpdates)
	res.Deactivated += max(n-nUpdates, 0)
	return res, err
}

// upsertGroups creates the groups that the locations locs of def name,
// activates them, and deactivates the other groups of def. It returns the
// properties of each group (by code) that its locations get.
func upsertGroups(ctx context.Context, s *store.Store, def Definition, locs []Location, actor string) (map[string]map[string]any, Result, error) {
	var res Result
	want := map[string]string{} // group code: type
	for _, l := range locs {
		for t, g := range l.Groups {
			want[g] = t
		}
	}
	var have []bson.D
	if err := find(ctx, s.DB(), store.CollLocationGroup, bson.D{{Key: "definition", Value: def.Code}}, &have); err != nil {
		return nil, res, err
	}
	props := make(map[string]map[string]any, len(want))
	var updates []store.BulkUpdate
	for _, h := range have {
		c := str(h, "code")
		active, _ := lookup(h, "active").(bool)
		_, wanted := want[c]
		switch {
		case wanted && !active:
			updates = append(updates, store.BulkUpdate{ID: lookup(h, "_id"), Version: version(h), Set: bson.D{{Key: "active", Value: true}}})
			res.GroupsActivated++
		case !wanted && active:
			updates = append(updates, store.BulkUpdate{ID: lookup(h, "_id"), Version: version(h), Set: bson.D{{Key: "active", Value: false}}})
			res.GroupsDeactivated++
		}
		if !wanted {
			continue
		}
		p := map[string]any{}
		for _, k := range GroupProperties[str(h, "groupType")] {
			if v := lookup(h, k); v != nil {
				p[k] = v
			}
		}
		props[c] = p
	}
	var inserts []bson.D
	for _, c := range sortedKeys(want) {
		if _, ok := props[c]; ok {
			continue
		}
		inserts = append(inserts, bson.D{
			{Key: "code", Value: c}, {Key: "warehouse", Value: def.Warehouse}, {Key: "definition", Value: def.Code},
			{Key: "groupType", Value: want[c]}, {Key: "active", Value: true},
		})
		props[c] = map[string]any{}
	}
	n, err := s.InsertVersionedMany(ctx, store.CollLocationGroup, inserts, actor)
	res.GroupsCreated = n
	if err != nil {
		return nil, res, err
	}
	if _, err := s.UpdateVersionedMany(ctx, store.CollLocationGroup, updates, actor); err != nil {
		res.GroupsActivated, res.GroupsDeactivated = 0, 0
		return nil, res, err
	}
	return props, res, nil
}

// locationDoc is the document of the location l of def, as it should be,
// without the fields of the store.
func locationDoc(def Definition, l Location, groups map[string]map[string]any, ranks map[string]map[string]int64) bson.D {
	dims := bson.A{}
	for i, name := range def.Names() {
		dims = append(dims, bson.D{{Key: "name", Value: name}, {Key: "value", Value: l.Values[i]}})
	}
	gs := bson.A{}
	copied := map[string]any{}
	for _, t := range GroupTypes {
		g, ok := l.Groups[t]
		if !ok {
			continue
		}
		gs = append(gs, bson.D{{Key: "groupType", Value: t}, {Key: "group", Value: g}})
		for k, v := range groups[g] {
			copied[k] = v
		}
	}
	d := bson.D{
		{Key: "warehouse", Value: def.Warehouse}, {Key: "code", Value: l.Code}, {Key: "displayCode", Value: l.DisplayCode},
		{Key: "checksum", Value: l.Checksum}, {Key: "definition", Value: def.Code}, {Key: "type", Value: def.Type},
	}
	if len(def.StoreInSelector) > 0 {
		sel := bson.A{}
		for _, x := range def.StoreInSelector {
			sel = append(sel, x)
		}
		d = append(d, bson.E{Key: "storeInSelector", Value: sel})
	}
	d = append(d, bson.E{Key: "dimensions", Value: dims}, bson.E{Key: "groups", Value: gs})
	for _, k := range optional {
		if v, ok := copied[k]; ok {
			d = append(d, bson.E{Key: k, Value: v})
		}
	}
	r := bson.D{}
	for _, t := range RankingTypes {
		if n, ok := ranks[t][l.Code]; ok {
			r = append(r, bson.E{Key: t, Value: n})
		}
	}
	if len(r) > 0 {
		d = append(d, bson.E{Key: "ranks", Value: r})
	}
	return append(d, bson.E{Key: "active", Value: true})
}

// diff returns the update that makes the stored location have into want,
// and whether there is anything to change.
func diff(have, want bson.D) (store.BulkUpdate, bool) {
	u := store.BulkUpdate{ID: lookup(have, "_id"), Version: version(have)}
	for _, f := range want {
		if !same(lookup(have, f.Key), f.Value) {
			u.Set = append(u.Set, f)
		}
	}
	for _, k := range optional {
		if lookup(have, k) != nil && lookup(want, k) == nil {
			u.Unset = append(u.Unset, k)
		}
	}
	return u, len(u.Set) > 0 || len(u.Unset) > 0
}

// same reports whether two values are stored the same: by their BSON.
func same(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	x, err1 := bson.Marshal(bson.D{{Key: "v", Value: a}})
	y, err2 := bson.Marshal(bson.D{{Key: "v", Value: b}})
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

func find(ctx context.Context, db *mongo.Database, coll string, filter bson.D, out any, opts ...options.Lister[options.FindOptions]) error {
	cur, err := db.Collection(coll).Find(ctx, filter, opts...)
	if err != nil {
		return fmt.Errorf("%s: %w", coll, err)
	}
	if err := cur.All(ctx, out); err != nil {
		return fmt.Errorf("%s: %w", coll, err)
	}
	return nil
}

func lookup(d bson.D, key string) any {
	for _, e := range d {
		if e.Key == key {
			return e.Value
		}
	}
	return nil
}

func str(d bson.D, key string) string {
	s, _ := lookup(d, key).(string)
	return s
}

func version(d bson.D) int64 {
	switch v := lookup(d, "version").(type) {
	case int64:
		return v
	case int32:
		return int64(v)
	}
	return 0
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func firstOf(ss []string, n int) string {
	if len(ss) <= n {
		return strings.Join(ss, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(ss[:n], ", "), len(ss)-n)
}

func reasons(errs map[string]string) string {
	var out []string
	for _, k := range sortedKeys(errs) {
		out = append(out, k+": "+errs[k])
	}
	return strings.Join(out, ", ")
}
