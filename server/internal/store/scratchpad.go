package store

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// MaxScratchpad is how many objects a user's scratchpad holds; kept equal to
// maxItems of scratchpad in schema/collections/base.user.json (a test checks it).
const MaxScratchpad = 100

// ScratchpadEntry is one object the user put aside (base.user scratchpad):
// a record of a list, with its code and name as they were then and the
// user's remark. The entry stays when the object is deleted.
type ScratchpadEntry struct {
	List   string    `bson:"list"` // menu point id of the list, e.g. base.device
	ID     string    `bson:"id"`   // the record id in that list
	Code   string    `bson:"code"`
	Name   string    `bson:"name,omitempty"`
	Remark string    `bson:"remark,omitempty"`
	At     time.Time `bson:"at"`
}

// ErrScratchpadFull: the scratchpad holds MaxScratchpad objects already.
var ErrScratchpadFull = errors.New("the scratchpad is full")

// ScratchpadError names the field of an entry that is not allowed.
type ScratchpadError struct {
	Field string
}

func (e *ScratchpadError) Error() string { return "invalid scratchpad entry: " + e.Field }

// Kept equal to the patterns of the schema (a test checks it).
var (
	scratchpadListPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(\.[a-zA-Z][a-zA-Z0-9_-]*)+$`)
	scratchpadIDPattern   = regexp.MustCompile(`^[A-Za-z0-9_.:~-]{1,200}$`)
)

// check returns a *ScratchpadError for the first field that is not allowed.
func (e ScratchpadEntry) check() error {
	switch {
	case len(e.List) > 64 || !scratchpadListPattern.MatchString(e.List):
		return &ScratchpadError{Field: "list"}
	case !scratchpadIDPattern.MatchString(e.ID):
		return &ScratchpadError{Field: "id"}
	case !utf8.ValidString(e.Code) || utf8.RuneCountInString(e.Code) > 200:
		return &ScratchpadError{Field: "code"}
	case !utf8.ValidString(e.Name) || utf8.RuneCountInString(e.Name) > 200:
		return &ScratchpadError{Field: "name"}
	case !utf8.ValidString(e.Remark) || utf8.RuneCountInString(e.Remark) > 500:
		return &ScratchpadError{Field: "remark"}
	}
	return nil
}

// AddToScratchpad puts add first on the user's scratchpad (versioned, with
// history). An object already on it moves to the top with the new code and
// name; it keeps its remark unless add has one. It returns the scratchpad
// afterwards; a *ScratchpadError if add is not allowed, ErrScratchpadFull if
// the object is new and the scratchpad full.
func (s *Store) AddToScratchpad(ctx context.Context, userID bson.ObjectID, add ScratchpadEntry, actor string) ([]ScratchpadEntry, error) {
	if err := add.check(); err != nil {
		return nil, err
	}
	add.At = nowMillis()
	var result []ScratchpadEntry
	err := s.updateUser(ctx, userID, actor, func(u User) (bson.D, error) {
		i := slices.IndexFunc(u.Scratchpad, func(x ScratchpadEntry) bool { return x.List == add.List && x.ID == add.ID })
		entry := add
		if i >= 0 && entry.Remark == "" {
			entry.Remark = u.Scratchpad[i].Remark
		}
		if i < 0 && len(u.Scratchpad) >= MaxScratchpad {
			return nil, ErrScratchpadFull
		}
		rest := slices.Clone(u.Scratchpad)
		if i >= 0 {
			rest = slices.Delete(rest, i, i+1)
		}
		result = append([]ScratchpadEntry{entry}, rest...)
		return bson.D{e("scratchpad", result)}, nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// RemoveFromScratchpad takes the object (list, id) off the user's
// scratchpad, if it is on it, and returns the scratchpad afterwards.
func (s *Store) RemoveFromScratchpad(ctx context.Context, userID bson.ObjectID, list, id, actor string) ([]ScratchpadEntry, error) {
	var result []ScratchpadEntry
	err := s.updateUser(ctx, userID, actor, func(u User) (bson.D, error) {
		result = u.Scratchpad
		i := slices.IndexFunc(u.Scratchpad, func(x ScratchpadEntry) bool { return x.List == list && x.ID == id })
		if i < 0 {
			return nil, nil
		}
		result = slices.Delete(slices.Clone(u.Scratchpad), i, i+1)
		return bson.D{e("scratchpad", result)}, nil
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		result = []ScratchpadEntry{}
	}
	return result, nil
}
