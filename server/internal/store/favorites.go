package store

import (
	"context"
	"errors"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/auth"
)

// MaxFavorites is how many menu points a user may star; kept equal to
// maxItems of favorites in schema/collections/base.user.json (a test checks it).
const MaxFavorites = 50

var (
	// ErrUnknownMenuPoint: the menu point to star is not in auth.Menu.
	ErrUnknownMenuPoint = errors.New("unknown menu point")
	// ErrTooManyFavorites: the user has starred MaxFavorites menu points already.
	ErrTooManyFavorites = errors.New("too many favorites")
)

// SetFavorite stars the menu point id for the user (appended at the end) or,
// with favorite false, takes the star away; versioned, with history, and only
// if that changes anything. It returns the user's favorites afterwards.
//
// Only menu points of auth.Menu and individual collections can be starred (else ErrUnknownMenuPoint);
// any id can be taken away, so one that left the menu can be cleaned up.
func (s *Store) SetFavorite(ctx context.Context, userID bson.ObjectID, id string, favorite bool, actor string) ([]string, error) {
	if favorite {
		_, known := auth.ItemByID(id)
		if d, ok := s.defs[id]; !known && !(ok && IsIndividual(id) && d.HistoryOf == "") {
			return nil, ErrUnknownMenuPoint
		}
	}
	var result []string
	err := s.updateUser(ctx, userID, actor, func(u User) (bson.D, error) {
		result = u.Favorites
		has := slices.Contains(u.Favorites, id)
		switch {
		case favorite == has:
			return nil, nil
		case favorite && len(u.Favorites) >= MaxFavorites:
			return nil, ErrTooManyFavorites
		case favorite:
			result = append(slices.Clip(u.Favorites), id)
		default:
			result = slices.DeleteFunc(slices.Clone(u.Favorites), func(f string) bool { return f == id })
		}
		return bson.D{e("favorites", result)}, nil
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		result = []string{}
	}
	return result, nil
}
