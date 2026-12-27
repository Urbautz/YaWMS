package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Reading, saving and applying the definitions of base.collection (custom.go).

// EffectiveDefinitions returns the definitions of the schema files with the
// additions in the database.
func EffectiveDefinitions(ctx context.Context, db *mongo.Database, files []Collection) ([]Collection, error) {
	docs, err := LoadCustom(ctx, db)
	if err != nil {
		return nil, err
	}
	return Customize(files, docs), nil
}

// EnsureEffectiveSchema brings the database in line with the schema files and
// base.collection (EnsureSchema), and returns the definitions.
func EnsureEffectiveSchema(ctx context.Context, db *mongo.Database, files []Collection, appliedBy string, log *slog.Logger) ([]Collection, error) {
	defs, err := EffectiveDefinitions(ctx, db, files)
	if err != nil {
		return nil, err
	}
	return defs, ensureCustomized(ctx, db, defs, appliedBy, log)
}

// ensureCustomized is EnsureSchema for definitions with additions: it also
// cleans up after what an admin removed or switched off.
func ensureCustomized(ctx context.Context, db *mongo.Database, defs []Collection, appliedBy string, log *slog.Logger) error {
	for _, d := range defs {
		if !IsIndividual(d.Name) || d.HistoryOf != "" || d.History {
			continue
		}
		// Without history the record of the history collection goes, so that
		// switching it on again starts with the records as they are then
		// (resumeHistory).
		if _, err := db.Collection(CollSchema).DeleteOne(ctx, bson.D{e("_id", HistoryOf(d.Name))}); err != nil {
			return fmt.Errorf("%s: %w", d.Name, err)
		}
	}
	if err := EnsureSchema(ctx, db, defs, appliedBy, log); err != nil {
		return err
	}
	for _, d := range defs {
		if d.Custom && d.HistoryOf == "" {
			if err := dropStaleIndexes(ctx, db, d); err != nil {
				return fmt.Errorf("%s: %w", d.Name, err)
			}
		}
	}
	return nil
}

// dropStaleIndexes removes the indexes of own properties that d no longer
// has: the property is gone, or its index was switched off or replaced.
func dropStaleIndexes(ctx context.Context, db *mongo.Database, d Collection) error {
	keep := map[string]bool{}
	for _, ix := range d.Indexes {
		if ix.Options != nil {
			var o options.IndexOptions
			for _, set := range ix.Options.Opts {
				_ = set(&o)
			}
			if o.Name != nil {
				keep[*o.Name] = true
			}
		}
	}
	specs, err := db.Collection(d.Name).Indexes().ListSpecifications(ctx)
	if err != nil {
		return fmt.Errorf("indexes: %w", err)
	}
	for _, ix := range specs {
		ours := strings.HasPrefix(ix.Name, refIndexPrefix) || strings.HasPrefix(ix.Name, indexPrefix) || strings.HasPrefix(ix.Name, uniqueIndexPrefix)
		if ours && !keep[ix.Name] {
			if err := db.Collection(d.Name).Indexes().DropOne(ctx, ix.Name); err != nil {
				return fmt.Errorf("drop index %s: %w", ix.Name, err)
			}
		}
	}
	return nil
}

// resumeHistory is the upgrade for the history of an individual collection.
// It runs when the history is switched on, for the first time or again: every
// record gets a baseline entry, and records deleted while it was off a delete
// entry, so that they do not show up in the state as of later times.
func resumeHistory(main string) UpgradeFunc {
	backfill := backfillHistory(main, nil)
	return func(ctx context.Context, s *Store, from int) error {
		if from > 0 {
			return nil
		}
		if err := backfill(ctx, s, from); err != nil {
			return err
		}
		hist := s.db.Collection(HistoryOf(main))
		cur, err := hist.Aggregate(ctx, bson.A{
			bson.D{e("$sort", bson.D{e("docId", 1), e("version", -1)})},
			bson.D{e("$group", bson.D{e("_id", "$docId"), e("last", bson.D{e("$first", "$$ROOT")})})},
			bson.D{e("$match", bson.D{e("last.op", bson.D{e("$ne", "delete")})})},
			bson.D{e("$lookup", bson.D{e("from", main), e("localField", "_id"), e("foreignField", "_id"), e("as", "now"),
				e("pipeline", bson.A{bson.D{e("$project", bson.D{e("_id", 1)})}})})},
			bson.D{e("$match", bson.D{e("now", bson.D{e("$size", 0)})})},
		})
		if err != nil {
			return err
		}
		var gone []struct {
			Last bson.D `bson:"last"`
		}
		if err := cur.All(ctx, &gone); err != nil {
			return err
		}
		for _, g := range gone {
			data, _ := lookup(g.Last, "data").(bson.D)
			entry := historyEntry(lookup(g.Last, "docId"), versionOf(g.Last)+1, "delete", nowMillis(), ActorDad, data, nil, nil)
			if _, err := hist.InsertOne(ctx, entry); err != nil {
				return fmt.Errorf("deleted record %v: %w", lookup(g.Last, "docId"), err)
			}
		}
		return nil
	}
}

// Live gives access to a Store whose definitions follow base.collection: a
// change that any process saves shows with the next call of Current.
type Live struct {
	db    *mongo.Database
	files []Collection

	mu    sync.Mutex
	stamp string
	cur   *Definitions
}

// Definitions are the definitions at one moment.
type Definitions struct {
	Store *Store
	All   []Collection
	// Custom are the documents of base.collection they were made with.
	Custom []CustomCollection
}

// NewLive returns a Live for the definitions of the schema files.
func NewLive(db *mongo.Database, files []Collection) *Live { return &Live{db: db, files: files} }

// Files returns the definitions of the schema files.
func (l *Live) Files() []Collection { return l.files }

// Current returns the definitions as they are now; the same pointer as long
// as nothing changed.
func (l *Live) Current(ctx context.Context) (*Definitions, error) {
	var ids []struct {
		ID      bson.ObjectID `bson:"_id"`
		Version int64         `bson:"version"`
	}
	if err := findAll(ctx, l.db, CollCustom, bson.D{},
		options.Find().SetSort(bson.D{e("_id", 1)}).SetProjection(bson.D{e("version", 1)}), &ids); err != nil {
		return nil, err
	}
	stamp := fmt.Sprint(ids)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cur != nil && l.stamp == stamp {
		return l.cur, nil
	}
	docs, err := LoadCustom(ctx, l.db)
	if err != nil {
		return nil, err
	}
	defs := Customize(l.files, docs)
	l.stamp, l.cur = stamp, &Definitions{Store: New(l.db, defs), All: defs, Custom: docs}
	return l.cur, nil
}

// ErrNotApplied: the definition is saved, but the database could not be
// brought in line with it. The next save of the collection, or Dad's next
// start, tries again.
var ErrNotApplied = errors.New("definition saved, but not applied to the database")

// SaveCustom creates (no ID) or changes a definition and applies it to the
// database: validator, indexes, history collection. more checks the new
// definitions further (package list: references and their filters).
//
// Errors: *DefinitionError, ErrVersionConflict, ErrNotFound, ErrNotApplied.
func (l *Live) SaveCustom(ctx context.Context, in CustomCollection, more func(Definitions) []Issue, actor, appliedBy string, log *slog.Logger) (CustomCollection, error) {
	docs, err := LoadCustom(ctx, l.db)
	if err != nil {
		return in, err
	}
	in.normalize()

	at := slices.IndexFunc(docs, func(d CustomCollection) bool { return strings.EqualFold(d.Collection, in.Collection) })
	var old *CustomCollection
	if in.ID.IsZero() {
		if at >= 0 && IsIndividual(in.Collection) {
			return in, &DefinitionError{Issues: []Issue{{Path: "collection", Reason: IssueDuplicate}}}
		}
		if at >= 0 {
			return in, ErrVersionConflict // someone else added to it first
		}
	} else {
		i := slices.IndexFunc(docs, func(d CustomCollection) bool { return d.ID == in.ID })
		if i < 0 {
			return in, ErrNotFound
		}
		if docs[i].Version != in.Version {
			return in, ErrVersionConflict
		}
		before := docs[i]
		old, at = &before, i
	}
	var base *Collection
	if i := slices.IndexFunc(l.files, func(d Collection) bool { return d.Name == in.Collection }); i >= 0 {
		base = &l.files[i]
	}
	if issues := in.check(base, old); len(issues) > 0 {
		return in, &DefinitionError{Issues: issues}
	}

	was := Customize(l.files, docs)
	if at >= 0 {
		docs[at] = in
	} else {
		docs = append(docs, in)
	}
	defs := Customize(l.files, docs)
	if more != nil {
		if issues := more(Definitions{Store: New(l.db, defs), All: defs, Custom: docs}); len(issues) > 0 {
			return in, &DefinitionError{Issues: issues}
		}
	}
	if old != nil {
		issues, err := in.checkRecords(ctx, l.db, *old, was, defs)
		if err != nil {
			return in, err
		}
		if len(issues) > 0 {
			return in, &DefinitionError{Issues: issues}
		}
	}

	s := New(l.db, l.files)
	fields, err := in.fields()
	if err != nil {
		return in, err
	}
	if old == nil {
		id, err := s.InsertVersioned(ctx, CollCustom, fields, actor)
		if mongo.IsDuplicateKeyError(err) {
			return in, ErrVersionConflict
		}
		if err != nil {
			return in, err
		}
		in.ID, in.Version = id.(bson.ObjectID), 1
	} else if in.Version, err = s.UpdateVersioned(ctx, CollCustom, in.ID, in.Version, fields, actor); err != nil {
		return in, err
	}

	// The caller going away must not leave it half applied.
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	affected := slices.DeleteFunc(slices.Clone(defs), func(d Collection) bool {
		return d.Name != in.Collection && d.HistoryOf != in.Collection
	})
	if err := ensureCustomized(actx, l.db, affected, appliedBy, log); err != nil {
		return in, fmt.Errorf("%w: %s: %w", ErrNotApplied, in.Collection, err)
	}
	return in, nil
}

// PrepareImport readies a definition from a file (as the screen exports it)
// for SaveCustom: it replaces the one of the same collection in docs, as it
// is now, or it creates one; created tells which. A new individual
// collection gets its name in lower case.
func PrepareImport(c CustomCollection, docs []CustomCollection) (CustomCollection, bool) {
	c.Collection = strings.TrimSpace(c.Collection)
	i := slices.IndexFunc(docs, func(d CustomCollection) bool { return strings.EqualFold(d.Collection, c.Collection) })
	if i < 0 {
		c.ID, c.Version = bson.ObjectID{}, 0
		if IsIndividual(c.Collection) {
			c.Collection = strings.ToLower(c.Collection)
		}
		return c, true
	}
	c.ID, c.Version, c.Collection = docs[i].ID, docs[i].Version, docs[i].Collection
	return c, false
}

// Document returns the document of base.collection as SaveCustom stores c
// (normalized), without checking or applying it: e.g. for a test of a
// definition that was saved but not applied.
func (c CustomCollection) Document() (bson.D, error) {
	c.normalize()
	return c.fields()
}

// fields returns the document as the store writes it.
func (c CustomCollection) fields() (bson.D, error) {
	raw, err := bson.Marshal(c)
	if err != nil {
		return nil, err
	}
	var d bson.D
	if err := bson.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(d, func(x bson.E) bool { return x.Key == "_id" || x.Key == "version" }), nil
}

// checkRecords returns what the change from old would break: records that use
// a removed property, or that do not fit narrower settings. was and now are
// the definitions before and after.
func (c CustomCollection) checkRecords(ctx context.Context, db *mongo.Database, old CustomCollection, was, now []Collection) ([]Issue, error) {
	coll := db.Collection(c.Collection)
	var out []Issue
	count := func(path, reason string, filter bson.D) error {
		n, err := coll.CountDocuments(ctx, filter)
		if err != nil {
			return fmt.Errorf("check the records of %s: %w", c.Collection, err)
		}
		if n > 0 {
			out = append(out, Issue{Path: path, Reason: reason, Count: n})
		}
		return nil
	}
	uses := func(field string) bson.D { return bson.D{e(field, bson.D{e("$exists", true)})} }
	propertySchemas := func(defs []Collection) bson.D {
		i := slices.IndexFunc(defs, func(d Collection) bool { return d.Name == c.Collection })
		if i < 0 {
			return nil
		}
		props, _ := lookup(defs[i].Schema, "properties").(bson.D)
		return props
	}
	before, after := propertySchemas(was), propertySchemas(now)
	// violated checks the records against the new schema of field, if it changed.
	violated := func(path, field string) error {
		a, _ := lookup(before, field).(bson.D)
		b, _ := lookup(after, field).(bson.D)
		if a == nil || b == nil || equalBSON(a, b) {
			return nil
		}
		return count(path, IssueViolated, bson.D{e("$nor", bson.A{bson.D{e("$jsonSchema", bson.D{e("properties", bson.D{e(field, b)})})}})})
	}

	for i := range old.Properties {
		p := &old.Properties[i]
		if c.property(p.Name) == nil {
			if err := count("removed."+p.Name, IssueInUse, uses(FieldName(c.Collection, p.Name))); err != nil {
				return nil, err
			}
		}
	}
	for i, p := range c.Properties {
		q := old.property(p.Name)
		if q == nil {
			continue
		}
		path, field := fmt.Sprintf("properties.%d", i), FieldName(c.Collection, p.Name)
		if p.Type == PropRows {
			// A removed column says so; the rest of the shape is checked below.
			n := len(out)
			if err := c.checkColumnRecords(path, field, p, *q, count); err != nil {
				return nil, err
			}
			if len(out) > n {
				continue
			}
		}
		if err := violated(path, field); err != nil {
			return nil, err
		}
		if p.Decimals != nil && (q.Decimals == nil || *q.Decimals > *p.Decimals) {
			if err := count(path+".decimals", IssueViolated, bson.D{
				e(field, bson.D{e("$type", "number")}),
				e("$expr", bson.D{e("$ne", bson.A{"$" + field, bson.D{e("$trunc", bson.A{"$" + field, *p.Decimals})}})}),
			}); err != nil {
				return nil, err
			}
		}
		if p.Type == PropDate && (p.Min != q.Min || p.Max != q.Max) {
			var or bson.A
			if p.Min != "" {
				or = append(or, bson.D{e(field, bson.D{e("$lt", p.Min)})})
			}
			if p.Max != "" {
				or = append(or, bson.D{e(field, bson.D{e("$gt", p.Max)})})
			}
			if len(or) > 0 {
				if err := count(path, IssueViolated, bson.D{e("$or", or)}); err != nil {
					return nil, err
				}
			}
		}
		// A unique index cannot be built while records share a value.
		if p.Unique && !q.Unique {
			n, err := sharedValues(ctx, coll, field)
			if err != nil {
				return nil, fmt.Errorf("check the records of %s: %w", c.Collection, err)
			}
			if n > 0 {
				out = append(out, Issue{Path: path + ".unique", Reason: IssueNotUnique, Count: n})
			}
		}
		// Another unit or currency would give the values another meaning.
		if p.Unit != q.Unit {
			if err := count(path+".unit", IssueInUse, uses(field)); err != nil {
				return nil, err
			}
		}
		if p.Currency != q.Currency {
			if err := count(path+".currency", IssueInUse, uses(field)); err != nil {
				return nil, err
			}
		}
	}
	for _, x := range old.Statuses {
		if err := violated("statuses."+x.Field, x.Field); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// checkColumnRecords reports, with count, the records that the changed
// columns of the table p (stored as field, before: q) would break: values in
// a removed column (path "<path>.columns.removed.<name>"), more decimals than
// a column now allows, days outside its new limits, and amounts of a column
// whose currency changed. The other limits are part of the schema of p.
func (c CustomCollection) checkColumnRecords(path, field string, p, q Property, count func(path, reason string, filter bson.D) error) error {
	in := func(col string, cond bson.D) bson.D {
		return bson.D{e(field, bson.D{e("$elemMatch", bson.D{e(col, cond)})})}
	}
	for _, old := range q.Columns {
		if !slices.ContainsFunc(p.Columns, func(x Property) bool { return x.Name == old.Name }) {
			if err := count(path+".columns.removed."+old.Name, IssueInUse, in(old.Name, bson.D{e("$exists", true)})); err != nil {
				return err
			}
		}
	}
	for j, col := range p.Columns {
		k := slices.IndexFunc(q.Columns, func(x Property) bool { return x.Name == col.Name })
		if k < 0 {
			continue
		}
		old, at := q.Columns[k], fmt.Sprintf("%s.columns.%d", path, j)
		if col.Decimals != nil && (old.Decimals == nil || *old.Decimals > *col.Decimals) {
			value := "$$r." + col.Name
			if err := count(at+".decimals", IssueViolated, bson.D{
				e(field, bson.D{e("$type", "array")}),
				e("$expr", bson.D{e("$anyElementTrue", bson.A{bson.D{e("$map", bson.D{
					e("input", "$"+field), e("as", "r"),
					e("in", bson.D{e("$and", bson.A{
						bson.D{e("$isNumber", value)},
						bson.D{e("$ne", bson.A{value, bson.D{e("$trunc", bson.A{value, *col.Decimals})}})},
					})}),
				})}})}),
			}); err != nil {
				return err
			}
		}
		if col.Type == PropDate && (col.Min != old.Min || col.Max != old.Max) {
			var or bson.A
			if col.Min != "" {
				or = append(or, in(col.Name, bson.D{e("$lt", col.Min)}))
			}
			if col.Max != "" {
				or = append(or, in(col.Name, bson.D{e("$gt", col.Max)}))
			}
			if len(or) > 0 {
				if err := count(at, IssueViolated, bson.D{e("$or", or)}); err != nil {
					return err
				}
			}
		}
		if col.Currency != old.Currency {
			if err := count(at+".currency", IssueInUse, in(col.Name, bson.D{e("$exists", true)})); err != nil {
				return err
			}
		}
	}
	return nil
}

// sharedValues counts the records whose value of field another record has too.
func sharedValues(ctx context.Context, coll *mongo.Collection, field string) (int64, error) {
	cur, err := coll.Aggregate(ctx, mongo.Pipeline{
		{e("$match", bson.D{e(field, bson.D{e("$exists", true)})})},
		{e("$group", bson.D{e("_id", "$"+field), e("n", bson.D{e("$sum", 1)})})},
		{e("$match", bson.D{e("n", bson.D{e("$gt", 1)})})},
		{e("$group", bson.D{e("_id", nil), e("n", bson.D{e("$sum", "$n")})})},
	})
	if err != nil {
		return 0, err
	}
	var res []struct {
		N int64 `bson:"n"`
	}
	if err := cur.All(ctx, &res); err != nil || len(res) == 0 {
		return 0, err
	}
	return res[0].N, nil
}

func equalBSON(a, b bson.D) bool {
	x, err1 := bson.Marshal(a)
	y, err2 := bson.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}
