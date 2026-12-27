package yawmstest

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func init() {
	register("store.setFavorite", tbAction(storeSetFavorite))
	register("store.savePreferences", tbAction(storeSavePreferences))
	register("store.scratchpad", tbAction(storeScratchpad))
}

// Moved from internal/store/favorites_test.go.

func storeSetFavorite(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	if _, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "initial"}); err != nil {
		t.Fatal(err)
	}
	admin, err := store.FindLoginUser(ctx, db, "admin")
	if err != nil {
		t.Fatal(err)
	}
	version := func() int64 {
		t.Helper()
		u, err := store.FindUserByID(ctx, db, admin.ID)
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
		u, _ := store.FindUserByID(ctx, db, admin.ID)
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
	if _, err := s.SetFavorite(ctx, admin.ID, "base.nothing", true, "user:admin"); !errors.Is(err, store.ErrUnknownMenuPoint) || version() != v {
		t.Errorf("unknown menu point: %v, version %d → %d", err, v, version())
	}
	if last := historyOf(t, ctx, db, store.CollUser, admin.ID); len(last) == 0 || last[len(last)-1]["changedBy"] != "user:admin" {
		t.Errorf("no history entry by the user: %v", last)
	}

	// At most MaxFavorites; the validator would refuse more, so the store
	// checks first. auth.Menu has fewer points, so fill the list directly.
	many := make([]string, store.MaxFavorites)
	for i := range many {
		many[i] = fmt.Sprintf("base.p%d", i)
	}
	if _, err := s.UpdateVersioned(ctx, store.CollUser, admin.ID, version(), bson.D{e("favorites", many)}, store.ActorDad); err != nil {
		t.Fatalf("store %d favorites: %v", store.MaxFavorites, err)
	}
	if _, err := s.SetFavorite(ctx, admin.ID, "base.user", true, "user:admin"); !errors.Is(err, store.ErrTooManyFavorites) {
		t.Errorf("favorite %d: %v", store.MaxFavorites+1, err)
	}
	if got, err := s.SetFavorite(ctx, admin.ID, "base.p0", false, "user:admin"); err != nil || len(got) != store.MaxFavorites-1 {
		t.Errorf("take one away from a full list: %d, %v", len(got), err)
	}
}

// TestSavePreferences (MongoDB): the validator accepts every choice, a save
// is versioned, saving the same again writes nothing, and a refused value
// changes nothing.
func storeSavePreferences(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	if _, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "initial"}); err != nil {
		t.Fatal(err)
	}
	admin, err := store.FindLoginUser(ctx, db, "admin")
	if err != nil {
		t.Fatal(err)
	}
	version := func() int64 {
		t.Helper()
		u, err := store.FindUserByID(ctx, db, admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u.Version
	}

	// Every choice of every field once, so the validator sees them all.
	p := validPreferences()
	preferenceChoices := store.PreferenceChoices()
	for i, d := range preferenceChoices["dateFormat"] {
		p.DateFormat, p.WeightUnit = d, preferenceChoices["weightUnit"][i%4]
		p.LengthUnit = preferenceChoices["lengthUnit"][i%5]
		p.VolumeUnit = preferenceChoices["volumeUnit"][i%5]
		p.CurrencyNegative = preferenceChoices["currencyNegative"][i%3]
		p.ThousandsSeparator = []string{"", " ", "'", "."}[i%4]
		p.TimeFormat, p.CurrencyPosition = preferenceChoices["timeFormat"][i%2], preferenceChoices["currencyPosition"][i%2]
		p.CurrencyDecimals, p.ShowSeconds = preferenceChoices["currencyDecimals"][i%2], i%2 == 0
		p.TimeZone = []string{"", "UTC", "America/New_York"}[i%3]
		p.OpenInSubTab = i%2 == 1
		if err := s.SavePreferences(ctx, admin.ID, p, "user:admin"); err != nil {
			t.Fatalf("save %+v: %v", p, err)
		}
	}
	p.DecimalSeparator, p.ThousandsSeparator, p.OpenInSubTab = ".", ",", true
	if err := s.SavePreferences(ctx, admin.ID, p, "user:admin"); err != nil {
		t.Fatalf("save %+v: %v", p, err)
	}
	v := version()
	if err := s.SavePreferences(ctx, admin.ID, p, "user:admin"); err != nil || version() != v {
		t.Errorf("unchanged save: %v, version %d → %d", err, v, version())
	}
	bad := p
	bad.ThousandsSeparator = "."
	var pe *store.PreferencesError
	if err := s.SavePreferences(ctx, admin.ID, bad, "user:admin"); !errors.As(err, &pe) || version() != v {
		t.Errorf("refused save: %v, version %d → %d", err, v, version())
	}
	u, err := store.FindUserByID(ctx, db, admin.ID)
	if err != nil || u.Preferences == nil || *u.Preferences != p {
		t.Errorf("stored %+v, want %+v (%v)", u.Preferences, p, err)
	}
	if last := historyOf(t, ctx, db, store.CollUser, admin.ID); len(last) == 0 || last[len(last)-1]["changedBy"] != "user:admin" {
		t.Errorf("no history entry by the user: %v", last)
	}
}

func storeScratchpad(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	if _, err := store.Bootstrap(ctx, s, store.BootstrapOptions{AdminPassword: "initial"}); err != nil {
		t.Fatal(err)
	}
	admin, err := store.FindLoginUser(ctx, db, "admin")
	if err != nil {
		t.Fatal(err)
	}
	const dev = "665f1c2e9b1d4a0012345678"
	keys := func(es []store.ScratchpadEntry) []string {
		var out []string
		for _, e := range es {
			out = append(out, fmt.Sprintf("%s/%s/%s/%s", e.List, e.ID, e.Code, e.Remark))
		}
		return out
	}
	stored := func() []store.ScratchpadEntry {
		t.Helper()
		u, err := store.FindUserByID(ctx, db, admin.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u.Scratchpad
	}
	add := func(e store.ScratchpadEntry, want ...string) {
		t.Helper()
		got, err := s.AddToScratchpad(ctx, admin.ID, e, "user:admin")
		if err != nil || !slices.Equal(keys(got), want) || !slices.Equal(keys(stored()), want) {
			t.Fatalf("add %+v = %q, %v; stored %q; want %q", e, keys(got), err, keys(stored()), want)
		}
	}

	add(store.ScratchpadEntry{List: "base.device", ID: dev, Code: "FL-1", Name: "Forklift 1"}, "base.device/"+dev+"/FL-1/")
	add(store.ScratchpadEntry{List: "base.role", ID: "a1", Code: "PICK", Remark: "check rights"},
		"base.role/a1/PICK/check rights", "base.device/"+dev+"/FL-1/")
	// Again: to the top, with the new code, keeping its remark.
	add(store.ScratchpadEntry{List: "base.device", ID: dev, Code: "FL-1b"},
		"base.device/"+dev+"/FL-1b/", "base.role/a1/PICK/check rights")
	add(store.ScratchpadEntry{List: "base.role", ID: "a1", Code: "PICK"},
		"base.role/a1/PICK/check rights", "base.device/"+dev+"/FL-1b/")
	// A new remark replaces the old one.
	add(store.ScratchpadEntry{List: "base.role", ID: "a1", Code: "PICK", Remark: "done"},
		"base.role/a1/PICK/done", "base.device/"+dev+"/FL-1b/")
	if e := stored()[1]; e.Name != "" || e.At.IsZero() {
		t.Errorf("name of the second add not replaced, or no time: %+v", e)
	}

	for field, e := range map[string]store.ScratchpadEntry{
		"list":   {List: "Base.device", ID: dev, Code: "x"},
		"id":     {List: "base.device", ID: "a/b", Code: "x"},
		"code":   {List: "base.device", ID: dev, Code: strings.Repeat("x", 201)},
		"remark": {List: "base.device", ID: dev, Code: "x", Remark: strings.Repeat("ü", 501)},
	} {
		var se *store.ScratchpadError
		if _, err := s.AddToScratchpad(ctx, admin.ID, e, "user:admin"); !errors.As(err, &se) || se.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}

	got, err := s.RemoveFromScratchpad(ctx, admin.ID, "base.role", "a1", "user:admin")
	if err != nil || !slices.Equal(keys(got), []string{"base.device/" + dev + "/FL-1b/"}) {
		t.Fatalf("remove = %q, %v", keys(got), err)
	}
	if got, err := s.RemoveFromScratchpad(ctx, admin.ID, "base.role", "a1", "user:admin"); err != nil || len(got) != 1 {
		t.Fatalf("remove again = %q, %v", keys(got), err)
	}
	if got, err := s.RemoveFromScratchpad(ctx, admin.ID, "base.device", dev, "user:admin"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("remove the last = %#v, %v", got, err)
	}

	// Full: a new object is refused, one already on it still moves up.
	for i := range store.MaxScratchpad {
		if _, err := s.AddToScratchpad(ctx, admin.ID, store.ScratchpadEntry{List: "base.device", ID: fmt.Sprint(i), Code: "x"}, "user:admin"); err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	if _, err := s.AddToScratchpad(ctx, admin.ID, store.ScratchpadEntry{List: "base.device", ID: "new", Code: "x"}, "user:admin"); !errors.Is(err, store.ErrScratchpadFull) {
		t.Errorf("add to a full scratchpad: %v", err)
	}
	if got, err := s.AddToScratchpad(ctx, admin.ID, store.ScratchpadEntry{List: "base.device", ID: "0", Code: "x"}, "user:admin"); err != nil || got[0].ID != "0" || len(got) != store.MaxScratchpad {
		t.Errorf("move up in a full scratchpad: %v", err)
	}
}
