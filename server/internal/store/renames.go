package store

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The names of lists (menu points) are stored in many places: permissions,
// favorites, saved views, rules, workflows, comments … When a collection is
// renamed (formerNames), Dad renames the collection itself first
// (renameCollection); the upgrades of the collections that store list names
// then rename those (renameLists). Until then LoadCustom already gives the
// additions of base.collection under the new name.

// formerAreas maps menu areas to the id they had before, for the
// permissions of a whole area ("topology.*" is now "top.*").
var formerAreas = map[string]string{"top": "topology"}

// CurrentList is the current name of the list (collection, menu point) name:
// its new one if it was renamed, else name.
func CurrentList(name string) string {
	for now, before := range formerNames {
		if before == name {
			return now
		}
	}
	return name
}

// currentPermission is p with the resource's current name: a renamed list
// ("mas.location:read" is "top.location:read") or area ("topology.*:read").
func currentPermission(p string) string {
	res, right, ok := strings.Cut(p, ":")
	if !ok {
		return p
	}
	if area, all := strings.CutSuffix(res, ".*"); all {
		for now, before := range formerAreas {
			if before == area {
				return now + ".*:" + right
			}
		}
		return p
	}
	return CurrentList(res) + ":" + right
}

// currentListField is "<list>.<field>" (a selector use) with the list's
// current name.
func currentListField(s string) string {
	for now, before := range formerNames {
		if rest, ok := strings.CutPrefix(s, before+"."); ok {
			return now + "." + rest
		}
	}
	return s
}

// currentConditionRefs is the JSON of a filter tree (a rule or workflow
// condition) with the current names of the lists its counts refer to
// ("ref": "<list>:<field>").
func currentConditionRefs(s string) string {
	for now, before := range formerNames {
		s = strings.ReplaceAll(s, `"ref":"`+before+":", `"ref":"`+now+":")
	}
	return s
}

// listRename says where a collection stores list names and how to rename
// them: fields to read, and set, the fields to save (nil: nothing to rename).
type listRename struct {
	coll   string
	fields []string
	set    func(d bson.D) bson.D
	// filter, if given, finds the documents that may need it (the rest are
	// not read); else all are read.
	filter bson.D
	// plain: not versioned (no history), updated as it is.
	plain bool
}

// formerLists are the names lists had before.
func formerLists() bson.A {
	out := bson.A{}
	for _, before := range formerNames {
		out = append(out, before)
	}
	return out
}

// namedFormerly finds the documents whose field is a former list name.
func namedFormerly(field string) bson.D {
	return bson.D{e(field, bson.D{e("$in", formerLists())})}
}

// renameLists renames the list names in the documents of r.coll.
func renameLists(ctx context.Context, s *Store, r listRename) error {
	proj := bson.D{e("version", 1)}
	for _, f := range r.fields {
		proj = append(proj, e(f, 1))
	}
	filter := r.filter
	if filter == nil {
		filter = bson.D{}
	}
	var docs []bson.D
	if err := findAll(ctx, s.db, r.coll, filter, options.Find().SetProjection(proj), &docs); err != nil {
		return err
	}
	for _, d := range docs {
		set := r.set(d)
		if len(set) == 0 {
			continue
		}
		id := lookup(d, "_id")
		var err error
		if r.plain {
			_, err = s.db.Collection(r.coll).UpdateOne(ctx, bson.D{e("_id", id)}, bson.D{e("$set", set)})
		} else {
			_, err = s.UpdateVersioned(ctx, r.coll, id, versionOf(d), set, ActorDad)
		}
		if err != nil {
			return fmt.Errorf("%s %v: %w", r.coll, id, err)
		}
	}
	return nil
}

// renamingLists is up, then, when the collection was below version v, the
// renames of the list names in it (r).
func renamingLists(up UpgradeFunc, v int, r listRename) UpgradeFunc {
	return func(ctx context.Context, s *Store, from int) error {
		if up != nil {
			if err := up(ctx, s, from); err != nil {
				return err
			}
		}
		if from == 0 || from >= v {
			return nil
		}
		return renameLists(ctx, s, r)
	}
}

// renamedValue: set field to its current list name (by current), if it changes.
func renamedValue(field string, current func(string) string) func(bson.D) bson.D {
	return func(d bson.D) bson.D {
		v, ok := lookup(d, field).(string)
		if !ok || current(v) == v {
			return nil
		}
		return bson.D{e(field, current(v))}
	}
}

// renamedStrings: each string of the array field with its current name.
func renamedStrings(field string, current func(string) string) func(bson.D) bson.D {
	return func(d bson.D) bson.D {
		a, ok := lookup(d, field).(bson.A)
		if !ok {
			return nil
		}
		out, changed := make(bson.A, len(a)), false
		for i, x := range a {
			out[i] = x
			if s, ok := x.(string); ok && current(s) != s {
				out[i], changed = current(s), true
			}
		}
		if !changed {
			return nil
		}
		return bson.D{e(field, out)}
	}
}

// renamedInItems: the string sub of each object of the array field with its
// current name.
func renamedInItems(field, sub string, current func(string) string) func(bson.D) bson.D {
	return func(d bson.D) bson.D {
		a, ok := lookup(d, field).(bson.A)
		if !ok {
			return nil
		}
		out, changed := make(bson.A, len(a)), false
		for i, x := range a {
			out[i] = x
			item, ok := x.(bson.D)
			if !ok {
				continue
			}
			if s, ok := lookup(item, sub).(string); ok && current(s) != s {
				c := make(bson.D, len(item))
				for j, el := range item {
					if el.Key == sub {
						el.Value = current(s)
					}
					c[j] = el
				}
				out[i], changed = c, true
			}
		}
		if !changed {
			return nil
		}
		return bson.D{e(field, out)}
	}
}

// renamedAll: the changes of all of sets together.
func renamedAll(sets ...func(bson.D) bson.D) func(bson.D) bson.D {
	return func(d bson.D) bson.D {
		var out bson.D
		for _, set := range sets {
			out = append(out, set(d)...)
		}
		return out
	}
}
