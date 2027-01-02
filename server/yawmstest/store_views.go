package yawmstest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/store"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func init() {
	register("store.savedViews", tbAction(storeSavedViews))
	register("store.commandHistory", tbAction(storeCommandHistory))
	register("store.upgradeCommandHistory", tbAction(storeUpgradeCommandHistory))
}

// Moved from internal/store/views_test.go.

func storeSavedViews(t *TB) {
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
	const list = "base.device"
	save := func(v store.SavedView, overwrite bool) store.SavedView {
		t.Helper()
		got, err := s.SaveView(ctx, v, overwrite, "user:admin")
		if err != nil {
			t.Fatalf("SaveView(%+v, %v): %v", v, overwrite, err)
		}
		return got
	}
	names := func(username string) []string {
		t.Helper()
		vs, err := s.ListViews(ctx, list, username)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, v := range vs {
			out = append(out, fmt.Sprintf("%s:%s:%s:%v", v.Kind, v.Name, v.Owner, v.Default))
		}
		return out
	}

	mine := save(store.SavedView{List: list, Kind: store.KindView, Name: "Compact", Owner: "admin", State: `{"columns":["code"]}`}, false)
	if mine.Version != 1 || mine.Key != "compact" {
		t.Errorf("new view: %+v", mine)
	}
	// The same name, ignoring case: refused, unless overwritten.
	if _, err := s.SaveView(ctx, store.SavedView{List: list, Kind: store.KindView, Name: "COMPACT", Owner: "admin", State: `{}`}, false, "user:admin"); !errors.Is(err, store.ErrViewNameTaken) {
		t.Errorf("same name: %v", err)
	}
	over := save(store.SavedView{List: list, Kind: store.KindView, Name: "compact", Owner: "admin", State: `{"columns":["name"]}`}, true)
	if over.ID != mine.ID || over.Version != 2 || over.Name != "compact" || over.State != `{"columns":["name"]}` {
		t.Errorf("overwritten: %+v", over)
	}
	// The same name as a filter, by another user, and shared: all separate.
	save(store.SavedView{List: list, Kind: store.KindFilter, Name: "compact", Owner: "admin", State: `{"search":"x"}`}, false)
	save(store.SavedView{List: list, Kind: store.KindView, Name: "compact", Owner: "berta", State: `{}`}, false)
	shared := save(store.SavedView{List: list, Kind: store.KindView, Name: "Wide", State: `{}`}, false)
	shared2 := save(store.SavedView{List: list, Kind: store.KindView, Name: "compact", State: `{}`}, false)
	if want := []string{"filter:compact:admin:false", "view:compact::false", "view:compact:admin:false", "view:Wide::false"}; !slices.Equal(names("admin"), want) {
		t.Errorf("admin sees %q, want %q", names("admin"), want)
	}

	for _, v := range []store.SavedView{
		{List: list, Kind: "layout", Name: "x", State: `{}`},
		{List: list, Kind: store.KindView, Name: "with space", State: `{}`},
		{List: list, Kind: store.KindView, Name: "x", State: ``},
		{List: list, Kind: store.KindView, Name: "x", State: `"` + strings.Repeat("x", store.MaxViewState) + `"`},
	} {
		if _, err := s.SaveView(ctx, v, false, "user:admin"); !errors.Is(err, store.ErrInvalidView) {
			t.Errorf("SaveView(%q, %q): %v", v.Kind, v.Name, err)
		}
	}

	// Default for everyone: one per list and kind.
	if err := s.SetSharedDefault(ctx, list, store.KindView, &shared.ID, "user:admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSharedDefault(ctx, list, store.KindView, &shared2.ID, "user:admin"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"view:compact::true", "view:Wide::false"}; !slices.Equal(names("nobody"), want) {
		t.Errorf("shared after moving the default: %q, want %q", names("nobody"), want)
	}
	if err := s.SetSharedDefault(ctx, list, store.KindView, &mine.ID, "user:admin"); !errors.Is(err, store.ErrInvalidView) {
		t.Errorf("personal view as default for everyone: %v", err)
	}
	if err := s.SetSharedDefault(ctx, list, store.KindView, nil, "user:admin"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"view:compact::false", "view:Wide::false"}; !slices.Equal(names("nobody"), want) {
		t.Errorf("shared after clearing the default: %q, want %q", names("nobody"), want)
	}

	// Own defaults.
	defaults := func(id *bson.ObjectID, standard bool) []store.ListDefault {
		t.Helper()
		got, err := s.SetPersonalDefault(ctx, admin.ID, list, store.KindView, id, standard, "user:admin")
		if err != nil {
			t.Fatal(err)
		}
		u, _ := store.FindUserByID(ctx, db, admin.ID)
		if len(u.ListDefaults) != len(got) {
			t.Fatalf("stored %+v, returned %+v", u.ListDefaults, got)
		}
		return got
	}
	if d := defaults(&mine.ID, false); len(d) != 1 || d[0].View == nil || *d[0].View != mine.ID {
		t.Errorf("own default: %+v", d)
	}
	if d := defaults(nil, true); len(d) != 1 || d[0].View != nil {
		t.Errorf("standard as own default: %+v", d)
	}
	if d := defaults(nil, false); len(d) != 0 {
		t.Errorf("own default taken away: %+v", d)
	}
	berta := slices.IndexFunc(must(s.ListViews(ctx, list, "berta")), func(v store.SavedView) bool { return v.Owner == "berta" })
	bertas := must(s.ListViews(ctx, list, "berta"))[berta]
	if _, err := s.SetPersonalDefault(ctx, admin.ID, list, store.KindView, &bertas.ID, false, "user:admin"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("someone else's view as own default: %v", err)
	}
	if _, err := s.SetPersonalDefault(ctx, admin.ID, "base.devicetype", store.KindView, &mine.ID, false, "user:admin"); !errors.Is(err, store.ErrInvalidView) {
		t.Errorf("view of another list as default: %v", err)
	}

	if err := s.DeleteView(ctx, mine.ID, 1, "user:admin"); !errors.Is(err, store.ErrVersionConflict) {
		t.Errorf("delete an old version: %v", err)
	}
	if err := s.DeleteView(ctx, mine.ID, over.Version, "user:admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FindView(ctx, mine.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("deleted view found: %v", err)
	}
	if h := historyOf(t, ctx, db, store.CollView, mine.ID); len(h) != 3 {
		t.Errorf("history of the deleted view: %d entries, want create, update, delete", len(h))
	}
}

func sameCommand(a, b store.Command) bool { return a.Same(b) }

func storeCommandHistory(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	user := bson.NewObjectID()
	cmds := func(es []store.CommandEntry, err error) []store.Command {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var out []store.Command
		for _, e := range es {
			out = append(out, e.Command)
		}
		return out
	}
	dev := store.Command{Fn: "base.device"}
	open := store.Command{Fn: "base.device", Filter: "open"}
	if got := cmds(s.CommandHistory(ctx, user)); len(got) != 0 {
		t.Errorf("new user: %v", got)
	}
	cmds(s.AddCommand(ctx, user, dev))
	cmds(s.AddCommand(ctx, user, store.Command{Fn: " base.device ", Filter: " open"}))
	if got, want := cmds(s.AddCommand(ctx, user, dev)), []store.Command{dev, open}; !slices.EqualFunc(got, want, sameCommand) {
		t.Errorf("again: %v, want %v", got, want)
	}
	// Values are data: $-strings are not field paths.
	odd := store.Command{Fn: "base.device", Search: "$entries"}
	if got := cmds(s.AddCommand(ctx, user, odd)); !got[0].Same(odd) || len(got) != 3 {
		t.Errorf("$ search: %v", got)
	}
	if got, want := cmds(s.RemoveCommand(ctx, user, odd)), []store.Command{dev, open}; !slices.EqualFunc(got, want, sameCommand) {
		t.Errorf("removed: %v, want %v", got, want)
	}
	// Removing base.device takes only that one, not every command of base.device.
	if got, want := cmds(s.RemoveCommand(ctx, user, dev)), []store.Command{open}; !slices.EqualFunc(got, want, sameCommand) {
		t.Errorf("removed: %v, want %v", got, want)
	}
	// A command that runs a function of the list: its values and objects
	// are parts of it; the same one again moves to the top, and the order of
	// the objects counts.
	run := store.Command{Fn: "mas.itemhut", Exec: "set", Set: []store.CommandSet{{Field: "maxQty", Value: "12"}, {Field: "outer.length", Value: "600mm"}, {Field: "pattern", Value: ""}},
		Objects: [][]string{{"SKU-1", "BOX"}, {"SKU-2", "$entries"}}}
	other := store.Command{Fn: "mas.itemhut", Exec: "set", Set: run.Set, Objects: [][]string{{"SKU-2", "$entries"}, {"SKU-1", "BOX"}}}
	cmds(s.AddCommand(ctx, user, run))
	cmds(s.AddCommand(ctx, user, store.Command{Fn: "mas.itemhut", Exec: " recalculate ", Objects: [][]string{{" SKU-1 ", "BOX"}}}))
	cmds(s.AddCommand(ctx, user, other))
	got := cmds(s.AddCommand(ctx, user, run))
	want := []store.Command{run, other, {Fn: "mas.itemhut", Exec: "recalculate", Objects: [][]string{{"SKU-1", "BOX"}}}, open}
	if !slices.EqualFunc(got, want, sameCommand) {
		t.Errorf("functions run: %+v, want %+v", got, want)
	}
	if got := cmds(s.RemoveCommand(ctx, user, other)); len(got) != 3 || !got[0].Same(run) {
		t.Errorf("removed a function run: %+v", got)
	}
	cmds(s.RemoveCommand(ctx, user, run))
	cmds(s.RemoveCommand(ctx, user, want[2]))
	if got := cmds(s.RemoveCommand(ctx, bson.NewObjectID(), dev)); len(got) != 0 {
		t.Errorf("remove from no history: %v", got)
	}
	for i := range store.MaxCommandHistory + 5 {
		cmds(s.AddCommand(ctx, user, store.Command{Fn: "base.device", Search: fmt.Sprintf("s%d", i)}))
	}
	if got := cmds(s.CommandHistory(ctx, user)); len(got) != store.MaxCommandHistory || got[0].Search != fmt.Sprintf("s%d", store.MaxCommandHistory+4) {
		t.Errorf("full history: %d entries, first %v", len(got), got[0])
	}
	for _, bad := range []store.Command{{}, {Fn: "   "}, {Fn: "Base.Device"}, {Fn: "device"}, {Fn: "base.device", View: "a b"},
		{Fn: "base.device", Filter: "-x"}, {Fn: "base.device", Search: "a\nb"}, {Fn: "base.device", Search: strings.Repeat("x", store.MaxCommandSearch+1)},
		// Functions to run: objects needed, no search, values only for set, within the limits.
		{Fn: "base.user", Exec: "setPassword"}, {Fn: "base.user", Exec: "setPassword", Search: "x", Objects: [][]string{{"ANNA"}}},
		{Fn: "base.user", Objects: [][]string{{"ANNA"}}}, {Fn: "base.user", Exec: "set password", Objects: [][]string{{"ANNA"}}},
		{Fn: "base.user", Exec: "setPassword", Objects: [][]string{{}}}, {Fn: "base.user", Exec: "setPassword", Objects: [][]string{{" "}}},
		{Fn: "base.user", Exec: "setPassword", Objects: [][]string{{"A\tB"}}},
		{Fn: "base.user", Exec: "setPassword", Objects: [][]string{{strings.Repeat("x", store.MaxCommandKey+1)}}},
		{Fn: "base.user", Exec: "setPassword", Objects: [][]string{{"A", "B", "C", "D", "E"}}},
		{Fn: "base.user", Exec: "setPassword", Objects: make([][]string, store.MaxCommandObjects+1)},
		{Fn: "base.user", Exec: "set", Objects: [][]string{{"ANNA"}}},
		{Fn: "base.user", Exec: "setPassword", Set: []store.CommandSet{{Field: "name", Value: "x"}}, Objects: [][]string{{"ANNA"}}},
		{Fn: "base.user", Exec: "set", Set: []store.CommandSet{{Field: "a b", Value: "x"}}, Objects: [][]string{{"ANNA"}}},
		{Fn: "base.user", Exec: "set", Set: []store.CommandSet{{Field: "name", Value: "a\nb"}}, Objects: [][]string{{"ANNA"}}},
		{Fn: "base.user", Exec: "set", Set: make([]store.CommandSet, store.MaxCommandSet+1), Objects: [][]string{{"ANNA"}}}} {
		if _, err := s.AddCommand(ctx, user, bad); !errors.Is(err, store.ErrInvalidCommand) {
			t.Errorf("AddCommand(%+v): %v", bad, err)
		}
	}
}

// TestUpgradeCommandHistory: v1 texts become commands in parts; invalid and
// repeated ones are dropped; running it again changes nothing.
func storeUpgradeCommandHistory(t *TB) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := store.New(db, defs)
	user := bson.NewObjectID()
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	// As v1 wrote it; bypassing the v2 validator, which refuses it.
	if err := db.RunCommand(ctx, bson.D{e("collMod", store.CollCommandHistory), e("validationLevel", "off")}).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Collection(store.CollCommandHistory).InsertOne(ctx, bson.D{e("_id", user), e("updatedAt", at), e("entries", bson.A{
		bson.D{e("text", "base.device -f open scanner"), e("at", at)},
		bson.D{e("text", "base.device scanner -f open"), e("at", at)},
		bson.D{e("text", "not a function"), e("at", at)},
		bson.D{e("text", "base.devicetype"), e("at", at)},
	})}); err != nil {
		t.Fatal(err)
	}
	if err := db.RunCommand(ctx, bson.D{e("collMod", store.CollCommandHistory), e("validationLevel", "strict")}).Err(); err != nil {
		t.Fatal(err)
	}
	want := []store.Command{{Fn: "base.device", Search: "scanner", Filter: "open"}, {Fn: "base.devicetype"}}
	for range 2 {
		if err := upgradeCommandHistory(ctx, s, 1); err != nil {
			t.Fatal(err)
		}
		es, err := s.CommandHistory(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		var got []store.Command
		for _, e := range es {
			got = append(got, e.Command)
			if !e.At.Equal(at) {
				t.Errorf("at %v, want %v", e.At, at)
			}
		}
		if !slices.EqualFunc(got, want, sameCommand) {
			t.Errorf("upgraded: %+v, want %+v", got, want)
		}
	}
	// Valid now: a further command is accepted.
	if _, err := s.AddCommand(ctx, user, store.Command{Fn: "base.device"}); err != nil {
		t.Fatal(err)
	}
}
