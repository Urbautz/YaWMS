package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/auth"
)

func TestSetFavorite(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := New(db, defs)
	if _, err := Bootstrap(ctx, s, BootstrapOptions{AdminPassword: "initial"}); err != nil {
		t.Fatal(err)
	}
	admin, err := FindLoginUser(ctx, db, "admin")
	if err != nil {
		t.Fatal(err)
	}
	version := func() int64 {
		t.Helper()
		u, err := FindUserByID(ctx, db, admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u.Version
	}
	set := func(id string, fav bool, want ...string) {
		t.Helper()
		got, err := s.SetFavorite(ctx, admin.ID, id, fav, "user:admin")
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("SetFavorite(%s, %v) = %q, %v; want %q", id, fav, got, err, want)
		}
		u, _ := FindUserByID(ctx, db, admin.ID)
		if !slices.Equal(u.Favorites, want) && !(len(want) == 0 && len(u.Favorites) == 0) {
			t.Fatalf("stored %q, want %q", u.Favorites, want)
		}
	}

	set("base.user", true, "base.user")
	set("base.role", true, "base.user", "base.role")
	v := version()
	set("base.user", true, "base.user", "base.role") // already starred: no new version
	if version() != v {
		t.Errorf("unchanged star wrote version %d → %d", v, version())
	}
	set("base.user", false, "base.role")
	set("base.user", false, "base.role") // not starred: nothing to do
	set("base.user", true, "base.role", "base.user")
	set("base.role", false, "base.user")
	set("base.user", false)
	set("gone.away", false) // any id can be taken away

	v = version()
	if _, err := s.SetFavorite(ctx, admin.ID, "base.nothing", true, "user:admin"); !errors.Is(err, ErrUnknownMenuPoint) || version() != v {
		t.Errorf("unknown menu point: %v, version %d → %d", err, v, version())
	}
	if last := historyOf(t, ctx, db, CollUser, admin.ID); len(last) == 0 || last[len(last)-1]["changedBy"] != "user:admin" {
		t.Errorf("no history entry by the user: %v", last)
	}

	// At most MaxFavorites; the validator would refuse more, so the store
	// checks first. auth.Menu has fewer points, so fill the list directly.
	many := make([]string, MaxFavorites)
	for i := range many {
		many[i] = fmt.Sprintf("base.p%d", i)
	}
	if _, err := s.UpdateVersioned(ctx, CollUser, admin.ID, version(), bson.D{e("favorites", many)}, ActorDad); err != nil {
		t.Fatalf("store %d favorites: %v", MaxFavorites, err)
	}
	if _, err := s.SetFavorite(ctx, admin.ID, "base.user", true, "user:admin"); !errors.Is(err, ErrTooManyFavorites) {
		t.Errorf("favorite %d: %v", MaxFavorites+1, err)
	}
	if got, err := s.SetFavorite(ctx, admin.ID, "base.p0", false, "user:admin"); err != nil || len(got) != MaxFavorites-1 {
		t.Errorf("take one away from a full list: %d, %v", len(got), err)
	}
}

// TestFavoritesSchema: MaxFavorites is the schema's maxItems, and every menu
// point id fits the schema's pattern.
func TestFavoritesSchema(t *testing.T) {
	b, err := os.ReadFile("../../schema/collections/base.user.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		JSONSchema struct {
			Properties struct {
				Favorites struct {
					MaxItems int `json:"maxItems"`
					Items    struct {
						Pattern   string `json:"pattern"`
						MaxLength int    `json:"maxLength"`
					} `json:"items"`
				} `json:"favorites"`
			} `json:"properties"`
		} `json:"jsonSchema"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	fav := f.JSONSchema.Properties.Favorites
	if fav.MaxItems != MaxFavorites {
		t.Errorf("schema maxItems %d, MaxFavorites %d", fav.MaxItems, MaxFavorites)
	}
	re := regexp.MustCompile(fav.Items.Pattern)
	for _, a := range auth.Menu {
		for _, it := range a.Items {
			if !re.MatchString(it.ID) || len(it.ID) > fav.Items.MaxLength {
				t.Errorf("menu point %q does not fit the favorites schema", it.ID)
			}
		}
	}
}
