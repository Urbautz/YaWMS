package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Saved views and filters of the object lists (base.view): a view is a
// list's layout (columns, widths, sort, grouping, aggregates …), a filter
// its filter and quick search. Personal ones belong to their owner; shared
// ones have no owner and are seen by every user who may read the list. One
// shared view and one shared filter per list can be the default for
// everyone; each user can choose their own default instead (base.user
// listDefaults). The state itself is JSON that the list checks
// (list.ValidateSaved); the store keeps it as it is.

// The kinds of saved views.
const (
	KindView   = "view"
	KindFilter = "filter"
)

// MaxListDefaults is how many own defaults a user may have; kept equal to
// maxItems of listDefaults in schema/collections/base.user.json (a test checks it).
const MaxListDefaults = 200

// MaxViewState is the longest state, in bytes; the schema's maxLength (in
// characters) is the same, so a valid state always fits.
const MaxViewState = 16000

// viewNamePattern is the schema's pattern of name (a test checks it).
var viewNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,39}$`)

// ValidViewName reports whether name can name a saved view or filter.
func ValidViewName(name string) bool { return viewNamePattern.MatchString(name) }

var (
	// ErrViewNameTaken: a view of the same list, kind and owner has the name already.
	ErrViewNameTaken = errors.New("a saved view with this name exists")
	// ErrInvalidView: kind, name or state are not allowed.
	ErrInvalidView = errors.New("invalid saved view")
	// ErrTooManyDefaults: the user has MaxListDefaults defaults already.
	ErrTooManyDefaults = errors.New("too many list defaults")
)

// SavedView is a base.view document.
type SavedView struct {
	ID        bson.ObjectID `bson:"_id"`
	List      string        `bson:"list"`
	Kind      string        `bson:"kind"`
	Name      string        `bson:"name"`
	Key       string        `bson:"key"`
	Owner     string        `bson:"owner,omitempty"` // "": shared
	State     string        `bson:"state"`
	Default   bool          `bson:"default,omitempty"`
	UpdatedAt time.Time     `bson:"updatedAt"`
	Version   int64         `bson:"version"`
}

// Shared reports whether the view is shared with all users.
func (v SavedView) Shared() bool { return v.Owner == "" }

// ListDefault is an entry of base.user listDefaults: the saved view or
// filter the list opens with for the user. View nil: the standard layout,
// or no filter.
type ListDefault struct {
	List string         `bson:"list"`
	Kind string         `bson:"kind"`
	View *bson.ObjectID `bson:"view,omitempty"`
}

func validKind(kind string) bool { return kind == KindView || kind == KindFilter }

// ownerFilter selects the views of owner ("": the shared ones).
func ownerFilter(owner string) bson.E {
	if owner == "" {
		return e("owner", bson.D{e("$exists", false)})
	}
	return e("owner", owner)
}

// ListViews returns the views and filters of list that username sees: the
// own ones and the shared ones, by name.
func (s *Store) ListViews(ctx context.Context, list, username string) ([]SavedView, error) {
	var out []SavedView
	filter := bson.D{e("list", list), e("$or", bson.A{
		bson.D{e("owner", username)},
		bson.D{e("owner", bson.D{e("$exists", false)})},
	})}
	if err := findAll(ctx, s.db, CollView, filter, options.Find().SetSort(bson.D{e("key", 1), e("kind", 1), e("owner", 1)}), &out); err != nil {
		return nil, err
	}
	return nonNil(out), nil
}

// FindView reads a saved view, or returns ErrNotFound.
func (s *Store) FindView(ctx context.Context, id bson.ObjectID) (SavedView, error) {
	var v SavedView
	err := s.db.Collection(CollView).FindOne(ctx, bson.D{e("_id", id)}).Decode(&v)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return v, ErrNotFound
	}
	if err != nil {
		return v, fmt.Errorf("read view %s: %w", id.Hex(), err)
	}
	return v, nil
}

// SaveView stores v (List, Kind, Name, Owner, State) versioned, with
// history: as a new view, or over the one of the same list, kind and owner
// with the same name (ignoring case) if overwrite is set; otherwise that is
// ErrViewNameTaken. Overwriting takes the new spelling of the name and keeps
// the default flag. It returns the view as stored.
func (s *Store) SaveView(ctx context.Context, v SavedView, overwrite bool, actor string) (SavedView, error) {
	if !validKind(v.Kind) || !ValidViewName(v.Name) || len(v.State) < 2 || len(v.State) > MaxViewState {
		return SavedView{}, ErrInvalidView
	}
	v.Key = strings.ToLower(v.Name)
	c := s.db.Collection(CollView)
	for attempt := 0; ; attempt++ {
		var old SavedView
		err := c.FindOne(ctx, bson.D{e("list", v.List), e("kind", v.Kind), ownerFilter(v.Owner), e("key", v.Key)}).Decode(&old)
		switch {
		case errors.Is(err, mongo.ErrNoDocuments):
			doc := bson.D{e("list", v.List), e("kind", v.Kind), e("name", v.Name), e("key", v.Key)}
			if v.Owner != "" {
				doc = append(doc, e("owner", v.Owner))
			}
			doc = append(doc, e("state", v.State))
			id, err := s.InsertVersioned(ctx, CollView, doc, actor)
			if mongo.IsDuplicateKeyError(err) {
				if !overwrite || attempt == 2 {
					return SavedView{}, ErrViewNameTaken
				}
				continue // saved by someone else meanwhile: overwrite that
			}
			if err != nil {
				return SavedView{}, err
			}
			return s.FindView(ctx, id.(bson.ObjectID))
		case err != nil:
			return SavedView{}, fmt.Errorf("read view: %w", err)
		case !overwrite:
			return SavedView{}, ErrViewNameTaken
		}
		if old.Name == v.Name && old.State == v.State {
			return old, nil
		}
		_, err = s.UpdateVersioned(ctx, CollView, old.ID, old.Version, bson.D{e("name", v.Name), e("state", v.State)}, actor)
		if errors.Is(err, ErrVersionConflict) && attempt < 2 {
			continue
		}
		if err != nil {
			return SavedView{}, err
		}
		return s.FindView(ctx, old.ID)
	}
}

// DeleteView removes a saved view (versioned: the history keeps its last
// state). Own defaults that name it are left; they then fall back to the
// default for everyone.
func (s *Store) DeleteView(ctx context.Context, id bson.ObjectID, version int64, actor string) error {
	return s.DeleteVersioned(ctx, CollView, id, version, actor)
}

// SetSharedDefault makes the shared view id the default for everyone of
// list and kind (nil id: none), and takes the flag off the others.
func (s *Store) SetSharedDefault(ctx context.Context, list, kind string, id *bson.ObjectID, actor string) error {
	if !validKind(kind) {
		return ErrInvalidView
	}
	if id != nil {
		v, err := s.FindView(ctx, *id)
		if err != nil {
			return err
		}
		if !v.Shared() || v.List != list || v.Kind != kind {
			return ErrInvalidView
		}
	}
	var current []SavedView
	if err := findAll(ctx, s.db, CollView, bson.D{e("list", list), e("kind", kind), ownerFilter(""), e("default", true)}, options.Find(), &current); err != nil {
		return err
	}
	for _, v := range current {
		if id != nil && v.ID == *id {
			continue
		}
		if _, err := s.UpdateVersionedUnset(ctx, CollView, v.ID, v.Version, nil, []string{"default"}, actor); err != nil {
			return err
		}
	}
	if id == nil || slices.ContainsFunc(current, func(v SavedView) bool { return v.ID == *id }) {
		return nil
	}
	for attempt := 0; ; attempt++ {
		v, err := s.FindView(ctx, *id)
		if err != nil {
			return err
		}
		_, err = s.UpdateVersioned(ctx, CollView, v.ID, v.Version, bson.D{e("default", true)}, actor)
		if !errors.Is(err, ErrVersionConflict) || attempt == 2 {
			return err
		}
	}
}

// SetPersonalDefault sets the user's own default of list and kind: the saved
// view id, or with standard the standard layout (or no filter), also over a
// default for everyone. With neither, the user's own default is taken away:
// the default for everyone applies again. It returns the user's defaults;
// ErrNotFound if id is no view the user sees, ErrInvalidView if it is of
// another list or kind.
func (s *Store) SetPersonalDefault(ctx context.Context, userID bson.ObjectID, list, kind string, id *bson.ObjectID, standard bool, actor string) ([]ListDefault, error) {
	if !validKind(kind) {
		return nil, ErrInvalidView
	}
	var view SavedView
	if id != nil {
		var err error
		if view, err = s.FindView(ctx, *id); err != nil {
			return nil, err
		}
		if view.List != list || view.Kind != kind {
			return nil, ErrInvalidView
		}
	}
	var result []ListDefault
	err := s.updateUser(ctx, userID, actor, func(u User) (bson.D, error) {
		result = u.ListDefaults
		if id != nil && !view.Shared() && view.Owner != u.Username {
			return nil, ErrNotFound // someone else's
		}
		i := slices.IndexFunc(u.ListDefaults, func(d ListDefault) bool { return d.List == list && d.Kind == kind })
		rest := slices.Clone(u.ListDefaults)
		if i >= 0 {
			rest = slices.Delete(rest, i, i+1)
		}
		switch {
		case id == nil && !standard:
			if i < 0 {
				return nil, nil
			}
			result = rest
		default:
			d := ListDefault{List: list, Kind: kind, View: id}
			if i >= 0 && sameDefault(u.ListDefaults[i], d) {
				return nil, nil
			}
			if i < 0 && len(u.ListDefaults) >= MaxListDefaults {
				return nil, ErrTooManyDefaults
			}
			result = append(rest, d)
		}
		return bson.D{e("listDefaults", nonNil(result))}, nil
	})
	if err != nil {
		return nil, err
	}
	return nonNil(result), nil
}

func sameDefault(a, b ListDefault) bool {
	if (a.View == nil) != (b.View == nil) {
		return false
	}
	return a.View == nil || *a.View == *b.View
}
