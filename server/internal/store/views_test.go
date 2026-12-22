package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSavedViews(t *testing.T) {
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
	const list = "base.device"
	save := func(v SavedView, overwrite bool) SavedView {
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

	mine := save(SavedView{List: list, Kind: KindView, Name: "Compact", Owner: "admin", State: `{"columns":["code"]}`}, false)
	if mine.Version != 1 || mine.Key != "compact" {
		t.Errorf("new view: %+v", mine)
	}
	// The same name, ignoring case: refused, unless overwritten.
	if _, err := s.SaveView(ctx, SavedView{List: list, Kind: KindView, Name: "COMPACT", Owner: "admin", State: `{}`}, false, "user:admin"); !errors.Is(err, ErrViewNameTaken) {
		t.Errorf("same name: %v", err)
	}
	over := save(SavedView{List: list, Kind: KindView, Name: "compact", Owner: "admin", State: `{"columns":["name"]}`}, true)
	if over.ID != mine.ID || over.Version != 2 || over.Name != "compact" || over.State != `{"columns":["name"]}` {
		t.Errorf("overwritten: %+v", over)
	}
	// The same name as a filter, by another user, and shared: all separate.
	save(SavedView{List: list, Kind: KindFilter, Name: "compact", Owner: "admin", State: `{"search":"x"}`}, false)
	save(SavedView{List: list, Kind: KindView, Name: "compact", Owner: "berta", State: `{}`}, false)
	shared := save(SavedView{List: list, Kind: KindView, Name: "Wide", State: `{}`}, false)
	shared2 := save(SavedView{List: list, Kind: KindView, Name: "compact", State: `{}`}, false)
	if want := []string{"filter:compact:admin:false", "view:compact::false", "view:compact:admin:false", "view:Wide::false"}; !slices.Equal(names("admin"), want) {
		t.Errorf("admin sees %q, want %q", names("admin"), want)
	}

	for _, v := range []SavedView{
		{List: list, Kind: "layout", Name: "x", State: `{}`},
		{List: list, Kind: KindView, Name: "with space", State: `{}`},
		{List: list, Kind: KindView, Name: "x", State: ``},
		{List: list, Kind: KindView, Name: "x", State: `"` + strings.Repeat("x", MaxViewState) + `"`},
	} {
		if _, err := s.SaveView(ctx, v, false, "user:admin"); !errors.Is(err, ErrInvalidView) {
			t.Errorf("SaveView(%q, %q): %v", v.Kind, v.Name, err)
		}
	}

	// Default for everyone: one per list and kind.
	if err := s.SetSharedDefault(ctx, list, KindView, &shared.ID, "user:admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSharedDefault(ctx, list, KindView, &shared2.ID, "user:admin"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"view:compact::true", "view:Wide::false"}; !slices.Equal(names("nobody"), want) {
		t.Errorf("shared after moving the default: %q, want %q", names("nobody"), want)
	}
	if err := s.SetSharedDefault(ctx, list, KindView, &mine.ID, "user:admin"); !errors.Is(err, ErrInvalidView) {
		t.Errorf("personal view as default for everyone: %v", err)
	}
	if err := s.SetSharedDefault(ctx, list, KindView, nil, "user:admin"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"view:compact::false", "view:Wide::false"}; !slices.Equal(names("nobody"), want) {
		t.Errorf("shared after clearing the default: %q, want %q", names("nobody"), want)
	}

	// Own defaults.
	defaults := func(id *bson.ObjectID, standard bool) []ListDefault {
		t.Helper()
		got, err := s.SetPersonalDefault(ctx, admin.ID, list, KindView, id, standard, "user:admin")
		if err != nil {
			t.Fatal(err)
		}
		u, _ := FindUserByID(ctx, db, admin.ID)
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
	berta := slices.IndexFunc(must(s.ListViews(ctx, list, "berta")), func(v SavedView) bool { return v.Owner == "berta" })
	bertas := must(s.ListViews(ctx, list, "berta"))[berta]
	if _, err := s.SetPersonalDefault(ctx, admin.ID, list, KindView, &bertas.ID, false, "user:admin"); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone else's view as own default: %v", err)
	}
	if _, err := s.SetPersonalDefault(ctx, admin.ID, "base.devicetype", KindView, &mine.ID, false, "user:admin"); !errors.Is(err, ErrInvalidView) {
		t.Errorf("view of another list as default: %v", err)
	}

	if err := s.DeleteView(ctx, mine.ID, 1, "user:admin"); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("delete an old version: %v", err)
	}
	if err := s.DeleteView(ctx, mine.ID, over.Version, "user:admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FindView(ctx, mine.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted view found: %v", err)
	}
	if h := historyOf(t, ctx, db, CollView, mine.ID); len(h) != 3 {
		t.Errorf("history of the deleted view: %d entries, want create, update, delete", len(h))
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// TestSavedViewSchema: the Go limits are the schemas'.
func TestSavedViewSchema(t *testing.T) {
	read := func(name string, v any) {
		t.Helper()
		b, err := os.ReadFile("../../schema/collections/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	var view struct {
		JSONSchema struct {
			Properties struct {
				Name  struct{ Pattern string } `json:"name"`
				State struct{ MaxLength int }  `json:"state"`
				Kind  struct{ Enum []string }  `json:"kind"`
			} `json:"properties"`
		} `json:"jsonSchema"`
	}
	read("base.view.json", &view)
	if p := view.JSONSchema.Properties; p.Name.Pattern != viewNamePattern.String() || p.State.MaxLength != MaxViewState ||
		!slices.Equal(p.Kind.Enum, []string{KindView, KindFilter}) {
		t.Errorf("base.view schema %+v does not match the Go limits", p)
	}
	var user struct {
		JSONSchema struct {
			Properties struct {
				ListDefaults struct{ MaxItems int } `json:"listDefaults"`
			} `json:"properties"`
		} `json:"jsonSchema"`
	}
	read("base.user.json", &user)
	if n := user.JSONSchema.Properties.ListDefaults.MaxItems; n != MaxListDefaults {
		t.Errorf("listDefaults maxItems %d, MaxListDefaults %d", n, MaxListDefaults)
	}
	var hist struct {
		JSONSchema struct {
			Properties struct {
				Entries struct {
					MaxItems int
					Items    struct {
						Properties struct {
							Fn struct {
								Pattern   string
								MaxLength int
							} `json:"fn"`
							Search struct{ MaxLength int }  `json:"search"`
							View   struct{ Pattern string } `json:"view"`
							Filter struct{ Pattern string } `json:"filter"`
						} `json:"properties"`
					} `json:"items"`
				} `json:"entries"`
			} `json:"properties"`
		} `json:"jsonSchema"`
	}
	read("sys.commandhistory.json", &hist)
	en := hist.JSONSchema.Properties.Entries
	if p := en.Items.Properties; en.MaxItems != MaxCommandHistory || p.Search.MaxLength != MaxCommandSearch ||
		p.Fn.Pattern != commandFnPattern.String() || p.Fn.MaxLength != maxCommandFn ||
		p.View.Pattern != viewNamePattern.String() || p.Filter.Pattern != viewNamePattern.String() {
		t.Errorf("sys.commandhistory schema %+v does not match the Go limits", en)
	}
}

func TestCommandHistory(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := New(db, defs)
	user := bson.NewObjectID()
	cmds := func(es []CommandEntry, err error) []Command {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var out []Command
		for _, e := range es {
			out = append(out, e.Command)
		}
		return out
	}
	dev := Command{Fn: "base.device"}
	open := Command{Fn: "base.device", Filter: "open"}
	if got := cmds(s.CommandHistory(ctx, user)); len(got) != 0 {
		t.Errorf("new user: %v", got)
	}
	cmds(s.AddCommand(ctx, user, dev))
	cmds(s.AddCommand(ctx, user, Command{Fn: " base.device ", Filter: " open"}))
	if got, want := cmds(s.AddCommand(ctx, user, dev)), []Command{dev, open}; !slices.Equal(got, want) {
		t.Errorf("again: %v, want %v", got, want)
	}
	// Values are data: $-strings are not field paths.
	odd := Command{Fn: "base.device", Search: "$entries"}
	if got := cmds(s.AddCommand(ctx, user, odd)); got[0] != odd || len(got) != 3 {
		t.Errorf("$ search: %v", got)
	}
	if got, want := cmds(s.RemoveCommand(ctx, user, odd)), []Command{dev, open}; !slices.Equal(got, want) {
		t.Errorf("removed: %v, want %v", got, want)
	}
	// Removing base.device takes only that one, not every command of base.device.
	if got, want := cmds(s.RemoveCommand(ctx, user, dev)), []Command{open}; !slices.Equal(got, want) {
		t.Errorf("removed: %v, want %v", got, want)
	}
	if got := cmds(s.RemoveCommand(ctx, bson.NewObjectID(), dev)); len(got) != 0 {
		t.Errorf("remove from no history: %v", got)
	}
	for i := range MaxCommandHistory + 5 {
		cmds(s.AddCommand(ctx, user, Command{Fn: "base.device", Search: fmt.Sprintf("s%d", i)}))
	}
	if got := cmds(s.CommandHistory(ctx, user)); len(got) != MaxCommandHistory || got[0].Search != fmt.Sprintf("s%d", MaxCommandHistory+4) {
		t.Errorf("full history: %d entries, first %v", len(got), got[0])
	}
	for _, bad := range []Command{{}, {Fn: "   "}, {Fn: "Base.Device"}, {Fn: "device"}, {Fn: "base.device", View: "a b"},
		{Fn: "base.device", Filter: "-x"}, {Fn: "base.device", Search: "a\nb"}, {Fn: "base.device", Search: strings.Repeat("x", MaxCommandSearch+1)}} {
		if _, err := s.AddCommand(ctx, user, bad); !errors.Is(err, ErrInvalidCommand) {
			t.Errorf("AddCommand(%+v): %v", bad, err)
		}
	}
}

func TestParseCommandText(t *testing.T) {
	for text, want := range map[string]Command{
		"base.device":                            {Fn: "base.device"},
		"  base.device   fork  lift ":            {Fn: "base.device", Search: "fork lift"},
		"base.device -v compact scanner -f open": {Fn: "base.device", Search: "scanner", View: "compact", Filter: "open"},
		"base.device -f open -v compact":         {Fn: "base.device", View: "compact", Filter: "open"},
		"base.device -f a -f b":                  {Fn: "base.device", Filter: "b"},
		"base.device scanner -v":                 {Fn: "base.device", Search: "scanner -v"},
		"":                                       {},
	} {
		if got := ParseCommandText(text); got != want {
			t.Errorf("ParseCommandText(%q) = %+v, want %+v", text, got, want)
		}
	}
}

// TestUpgradeCommandHistory: v1 texts become commands in parts; invalid and
// repeated ones are dropped; running it again changes nothing.
func TestUpgradeCommandHistory(t *testing.T) {
	ctx, db := testDB(t)
	defs := loadDefs(t)
	ensure(t, ctx, db, defs)
	s := New(db, defs)
	user := bson.NewObjectID()
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	// As v1 wrote it; bypassing the v2 validator, which refuses it.
	if err := db.RunCommand(ctx, bson.D{e("collMod", CollCommandHistory), e("validationLevel", "off")}).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Collection(CollCommandHistory).InsertOne(ctx, bson.D{e("_id", user), e("updatedAt", at), e("entries", bson.A{
		bson.D{e("text", "base.device -f open scanner"), e("at", at)},
		bson.D{e("text", "base.device scanner -f open"), e("at", at)},
		bson.D{e("text", "not a function"), e("at", at)},
		bson.D{e("text", "base.devicetype"), e("at", at)},
	})}); err != nil {
		t.Fatal(err)
	}
	if err := db.RunCommand(ctx, bson.D{e("collMod", CollCommandHistory), e("validationLevel", "strict")}).Err(); err != nil {
		t.Fatal(err)
	}
	want := []Command{{Fn: "base.device", Search: "scanner", Filter: "open"}, {Fn: "base.devicetype"}}
	for range 2 {
		if err := upgradeCommandHistory(ctx, s, 1); err != nil {
			t.Fatal(err)
		}
		es, err := s.CommandHistory(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		var got []Command
		for _, e := range es {
			got = append(got, e.Command)
			if !e.At.Equal(at) {
				t.Errorf("at %v, want %v", e.At, at)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("upgraded: %+v, want %+v", got, want)
		}
	}
	// Valid now: a further command is accepted.
	if _, err := s.AddCommand(ctx, user, Command{Fn: "base.device"}); err != nil {
		t.Fatal(err)
	}
}
