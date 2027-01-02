package child

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The fake's saved views (fakeBackend.views) and command history.

func (f *fakeBackend) ListViews(_ context.Context, list, username string) ([]store.SavedView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	var out []store.SavedView
	for _, v := range f.views {
		if v.List == list && (v.Shared() || v.Owner == username) {
			out = append(out, v)
		}
	}
	return out, nil
}

func (f *fakeBackend) FindView(_ context.Context, id bson.ObjectID) (store.SavedView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.views {
		if v.ID == id {
			return v, nil
		}
	}
	return store.SavedView{}, store.ErrNotFound
}

func (f *fakeBackend) SaveView(_ context.Context, v store.SavedView, overwrite bool, actor string) (store.SavedView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v.Key = strings.ToLower(v.Name)
	for i, old := range f.views {
		if old.List == v.List && old.Kind == v.Kind && old.Owner == v.Owner && old.Key == v.Key {
			if !overwrite {
				return store.SavedView{}, store.ErrViewNameTaken
			}
			v.ID, v.Version, v.Default = old.ID, old.Version+1, old.Default
			f.views[i], f.actor = v, actor
			return v, nil
		}
	}
	v.ID, v.Version = bson.NewObjectID(), 1
	f.views, f.actor = append(f.views, v), actor
	return v, nil
}

func (f *fakeBackend) DeleteView(_ context.Context, id bson.ObjectID, version int64, actor string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := slices.IndexFunc(f.views, func(v store.SavedView) bool { return v.ID == id })
	switch {
	case i < 0:
		return store.ErrNotFound
	case f.views[i].Version != version:
		return store.ErrVersionConflict
	}
	f.views, f.actor = slices.Delete(f.views, i, i+1), actor
	return nil
}

func (f *fakeBackend) SetSharedDefault(_ context.Context, list, kind string, id *bson.ObjectID, actor string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, v := range f.views {
		if v.List == list && v.Kind == kind && v.Shared() {
			f.views[i].Default = id != nil && v.ID == *id
		}
	}
	f.actor = actor
	return nil
}

func (f *fakeBackend) SetPersonalDefault(_ context.Context, userID bson.ObjectID, list, kind string, id *bson.ObjectID, standard bool, actor string) ([]store.ListDefault, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.user.ListDefaults = slices.DeleteFunc(slices.Clone(f.user.ListDefaults), func(d store.ListDefault) bool { return d.List == list && d.Kind == kind })
	if id != nil || standard {
		f.user.ListDefaults = append(f.user.ListDefaults, store.ListDefault{List: list, Kind: kind, View: id})
	}
	f.actor = actor
	return f.user.ListDefaults, nil
}

func (f *fakeBackend) Languages(context.Context) ([]store.Language, error) {
	return []store.Language{{Code: "en", Name: "English"}, {Code: "de", Name: "German"}}, nil
}

func (f *fakeBackend) CommandHistory(context.Context, bson.ObjectID) ([]store.CommandEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.history), f.fail
}

func (f *fakeBackend) AddCommand(_ context.Context, _ bson.ObjectID, c store.Command) ([]store.CommandEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := store.NormalizeCommand(c)
	if err != nil {
		return nil, err
	}
	rest := slices.DeleteFunc(slices.Clone(f.history), func(e store.CommandEntry) bool { return e.Command.Same(c) })
	f.history = append([]store.CommandEntry{{Command: c}}, rest...)
	return slices.Clone(f.history), nil
}

func (f *fakeBackend) RemoveCommand(_ context.Context, _ bson.ObjectID, c store.Command) ([]store.CommandEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := store.NormalizeCommand(c)
	if err != nil {
		return nil, err
	}
	f.history = slices.DeleteFunc(slices.Clone(f.history), func(e store.CommandEntry) bool { return e.Command.Same(c) })
	return slices.Clone(f.history), nil
}

// TestViewsAPI: personal views need read; shared ones and the default for
// everyone the views right.
func TestViewsAPI(t *testing.T) {
	f := newFake()
	f.user.Roles = []string{"PICK", "ADMIN"}
	f.roles = map[string][]string{
		"PICK":  {"base.devicetype:read"},
		"ADMIN": {"*"},
	}
	useBackend(t, f, nil)
	c := startChild(t)
	c.bindUser(f)
	const base = "/api/views/base.devicetype"

	c.expect("GET", base, "", http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"new-pw-1"}`, http.StatusNoContent)
	c.expect("GET", base, "", http.StatusConflict, `"selectionRequired"`)
	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"PICK","device":"FL-1"}`, http.StatusNoContent)

	c.expect("GET", base, "", http.StatusOK, `{"views":[],"defaults":{},"canShare":false}`)
	c.expect("GET", "/api/list/base.devicetype/meta", "", http.StatusOK, `"canShareViews":false`)
	c.expect("GET", "/api/views/base.device", "", http.StatusForbidden, `"forbidden"`)
	c.expect("GET", "/api/views/base.nothing", "", http.StatusNotFound, `"unknownList"`)
	c.expect("GET", base+"/bogus", "", http.StatusNotFound)
	c.expect("GET", base+"/save", "", http.StatusMethodNotAllowed)

	// Own views and filters.
	c.expect("POST", base+"/save", `{"kind":"view","name":"Compact","state":{"columns":["code","name"],"widths":{"gone":5}}}`,
		http.StatusOK, `"saved":{"id":"`, `"name":"Compact","shared":false,"default":false,"version":1,"state":{"columns":["code","name"]}}`)
	if f.actor != "user:anna" || f.views[0].Owner != "anna" {
		t.Errorf("saved by %q for %q", f.actor, f.views[0].Owner)
	}
	c.expect("POST", base+"/save", `{"kind":"view","name":"compact","state":{}}`, http.StatusConflict, `"nameTaken"`)
	c.expect("POST", base+"/save", `{"kind":"view","name":"compact","state":{},"overwrite":true}`, http.StatusOK, `"version":2`)
	c.expect("POST", base+"/save", `{"kind":"view","name":"with space","state":{}}`, http.StatusUnprocessableEntity, `"invalidName"`)
	c.expect("POST", base+"/save", `{"kind":"layout","name":"x","state":{}}`, http.StatusUnprocessableEntity, `"invalid"`)
	c.expect("POST", base+"/save", `{"kind":"view","name":"x","state":{"columns":["nope"]}}`, http.StatusUnprocessableEntity,
		`"invalidState"`, `"field":"columns"`, `"reason":"invalidColumn"`)
	c.expect("POST", base+"/save", `{"kind":"filter","name":"x","state":{"filter":{"op":"and","items":[{"field":"nope","op":"eq","value":1}]}}}`,
		http.StatusUnprocessableEntity, `"invalidFilter"`, `"reason":"unknownField"`)
	c.expect("POST", base+"/save", `{"kind":"filter","name":"open","state":{"search":"fork"}}`, http.StatusOK, `"kind":"filter","name":"open"`)
	// Coloring rules are part of a view.
	c.expect("POST", base+"/save", `{"kind":"view","name":"heavy","state":{"colors":[{"filter":{"op":"and","items":[{"field":"maxWeightKg","op":"gt","value":1000}]},"color":"orange","bold":true,"columns":["maxWeightKg","gone"]}]}}`,
		http.StatusOK, `"state":{"colors":[{"filter":{"op":"and","items":[{"op":"gt","field":"maxWeightKg","value":1000}]},"color":"orange","bold":true,"columns":["maxWeightKg"]}]}`)
	c.expect("POST", base+"/save", `{"kind":"view","name":"x","state":{"colors":[{"filter":{"op":"and","items":[]},"color":"pink"}]}}`,
		http.StatusUnprocessableEntity, `"invalidState"`, `"field":"colors"`)
	c.expect("POST", base+"/save", `{"kind":"view","name":"x","state":{"colors":[{"filter":{"op":"and","items":[{"op":"count","ref":"base.device:type","cmp":"gt","value":0}]},"color":"red"}]}}`,
		http.StatusUnprocessableEntity, `"invalidFilter"`, `"reason":"ruleOnly"`)
	// No sharing without the views right.
	c.expect("POST", base+"/save", `{"kind":"view","name":"team","shared":true,"state":{}}`, http.StatusForbidden, `"forbidden"`)

	view := f.views[0].ID.Hex()
	c.expect("POST", base+"/default", `{"kind":"view","id":"`+view+`"}`, http.StatusOK, `"defaults":{"view":"`+view+`"}`)
	c.expect("POST", base+"/default", `{"kind":"filter","standard":true}`, http.StatusOK, `"filter":"standard"`)
	c.expect("POST", base+"/default", `{"kind":"filter"}`, http.StatusOK, `"defaults":{"view":"`+view+`"}`)
	c.expect("POST", base+"/default", `{"kind":"view","id":"`+view+`","shared":true}`, http.StatusForbidden, `"forbidden"`)
	c.expect("POST", base+"/default", `{"kind":"view","id":"`+view+`","standard":true}`, http.StatusBadRequest, `"malformed"`)

	// Someone else's view: not seen, not deleted.
	f.mu.Lock()
	other := store.SavedView{ID: bson.NewObjectID(), List: "base.devicetype", Kind: "view", Name: "hers", Key: "hers", Owner: "berta", State: "{}", Version: 1}
	f.views = append(f.views, other)
	f.mu.Unlock()
	if body := c.expect("GET", base, "", http.StatusOK); strings.Contains(body, "hers") {
		t.Errorf("someone else's view listed: %s", body)
	}
	c.expect("POST", base+"/delete", `{"id":"`+other.ID.Hex()+`","version":1}`, http.StatusNotFound, `"notFound"`)
	c.expect("POST", base+"/delete", `{"id":"`+view+`","version":1}`, http.StatusConflict, `"versionConflict"`)
	c.expect("POST", base+"/delete", `{"id":"`+view+`","version":2}`, http.StatusOK, `"defaults":{}`)

	// With the views right: shared ones and the default for everyone.
	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"ADMIN"}`, http.StatusNoContent)
	c.expect("GET", "/api/list/base.devicetype/meta", "", http.StatusOK, `"canShareViews":true`)
	c.expect("POST", base+"/save", `{"kind":"view","name":"team","shared":true,"state":{"sort":[{"field":"name"}]}}`,
		http.StatusOK, `"canShare":true`, `"name":"team","shared":true`)
	team := f.views[len(f.views)-1].ID.Hex()
	c.expect("POST", base+"/default", `{"kind":"view","id":"`+team+`","shared":true}`, http.StatusOK, `"name":"team","shared":true,"default":true`)
	c.expect("POST", base+"/default", `{"kind":"view","id":null,"shared":true}`, http.StatusOK, `"name":"team","shared":true,"default":false`)
	c.expect("POST", base+"/delete", `{"id":"`+team+`","version":1}`, http.StatusOK)
}

// TestCommandHistoryAPI: the history is read and changed through
// /api/commandhistory and embedded in the home page.
func TestCommandHistoryAPI(t *testing.T) {
	f := newFake()
	useBackend(t, f, nil)
	c := startChild(t)
	c.bindUser(f)

	c.expect("GET", "/api/commandhistory", "", http.StatusConflict, `"passwordChangeRequired"`)
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"new-pw-1"}`, http.StatusNoContent)
	c.expect("GET", "/api/commandhistory", "", http.StatusOK, `{"entries":[]}`)
	c.expect("POST", "/api/commandhistory", `{}`, http.StatusBadRequest, `"malformed"`)
	c.expect("POST", "/api/commandhistory", `{"add":{"fn":"base.device"},"remove":{"fn":"base.device"}}`, http.StatusBadRequest, `"malformed"`)
	c.expect("POST", "/api/commandhistory", `{"add":"base.device -f open"}`, http.StatusBadRequest, `"malformed"`) // in parts, not as text
	c.expect("POST", "/api/commandhistory", `{"add":{"fn":"  "}}`, http.StatusUnprocessableEntity, `"invalidCommand"`)
	c.expect("POST", "/api/commandhistory", `{"add":{"fn":"base.device","view":"no spaces"}}`, http.StatusUnprocessableEntity, `"invalidCommand"`)
	c.expect("POST", "/api/commandhistory", `{"add":{"fn":"base.device","filter":"open"}}`, http.StatusOK, `{"entries":[{"fn":"base.device","filter":"open"}]}`)
	c.expect("POST", "/api/commandhistory", `{"add":{"fn":"base.devicetype","search":" fork "}}`, http.StatusOK,
		`{"entries":[{"fn":"base.devicetype","search":"fork"},{"fn":"base.device","filter":"open"}]}`)
	c.expect("POST", "/api/commandhistory", `{"add":{"fn":"base.device","filter":"open"}}`, http.StatusOK,
		`{"entries":[{"fn":"base.device","filter":"open"},{"fn":"base.devicetype","search":"fork"}]}`)
	c.expect("POST", "/api/commandhistory", `{"remove":{"fn":"base.devicetype","search":"fork"}}`, http.StatusOK, `{"entries":[{"fn":"base.device","filter":"open"}]}`)
	// A function run: its values and objects come back as parts.
	run := `{"fn":"mas.itemhut","exec":"set","set":[{"field":"maxQty","value":"12"}],"objects":[["SKU-1","BOX"]]}`
	c.expect("POST", "/api/commandhistory", `{"add":`+run+`}`, http.StatusOK, `{"entries":[`+run+`,{"fn":"base.device","filter":"open"}]}`)
	c.expect("POST", "/api/commandhistory", `{"add":{"fn":"mas.itemhut","exec":"recalculate"}}`, http.StatusUnprocessableEntity, `"invalidCommand"`)
	c.expect("POST", "/api/commandhistory", `{"remove":`+run+`}`, http.StatusOK, `{"entries":[{"fn":"base.device","filter":"open"}]}`)

	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"ADMIN"}`, http.StatusNoContent)
	c.expect("GET", "/", "", http.StatusOK, `<script type="application/json" id="commandhistory">[{"fn":"base.device","filter":"open"}]</script>`)

	f.mu.Lock()
	f.user.Active = false
	f.mu.Unlock()
	c.expect("POST", "/api/commandhistory", `{"add":{"fn":"base.device"}}`, http.StatusForbidden, `"userInactive"`)
}
