package child

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The fake backend keeps definitions in memory; the store's checks and
// their application to MongoDB are tested in packages store and list.

func (f *fakeBackend) SaveDefinition(_ context.Context, c store.CustomCollection, actor string, _ *slog.Logger) (store.CustomCollection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c.Title == "" {
		return c, &store.DefinitionError{Issues: []store.Issue{{Path: "title", Reason: store.IssueRequired}}}
	}
	i := slices.IndexFunc(f.custom, func(x store.CustomCollection) bool { return x.Collection == c.Collection })
	switch {
	case i < 0:
		c.ID, c.Version = bson.NewObjectID(), 1
		f.custom = append(f.custom, c)
	case f.custom[i].Version != c.Version:
		return c, store.ErrVersionConflict
	default:
		c.Version++
		f.custom[i] = c
	}
	f.actor = actor
	return c, f.fail
}

func (f *fakeBackend) CollectionRights(_ context.Context, coll string) ([]store.RoleRights, error) {
	return []store.RoleRights{{Role: "ADMIN", Name: "Administrator", Version: 1, Rights: []string{}, Inherited: []string{"read"}}}, f.fail
}

func (f *fakeBackend) SetCollectionRights(_ context.Context, coll string, changes []store.RoleRights, actor string) error {
	for _, c := range changes {
		if c.Version != 1 {
			return store.ErrVersionConflict
		}
	}
	return f.fail
}

func (f *fakeBackend) ListTargets(_ context.Context, l *list.List, field, search string, _ int) ([]list.Target, error) {
	if fd, ok := l.Field(field); !ok || fd.RefersTo == "" {
		return nil, &list.FilterError{Path: []int{}, Field: field, Reason: list.ReasonUnknownField}
	}
	return []list.Target{{Code: "WEB", Name: search}}, nil
}

func TestCollectionsAPI(t *testing.T) {
	f := newFake()
	f.user.Roles = []string{"ADMIN"}
	f.roles = map[string][]string{"ADMIN": {"*"}}
	useBackend(t, f, nil)
	c := startChild(t)
	c.bindUser(f)
	c.expect("POST", "/api/password", `{"currentPassword":"initial-pw","newPassword":"new-pw-1"}`, http.StatusNoContent)
	c.expect("POST", "/api/session/selection", `{"warehouse":"WH1","role":"ADMIN"}`, http.StatusNoContent)
	call := c.expect
	setPerms := func(p ...string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.roles["ADMIN"] = p
	}

	got := call(http.MethodGet, "/api/collections", "", http.StatusOK, `"collection":"base.device"`, `"canWrite":true`, `"canRights":true`, `"custom":null`, `"parked":["in_use"`)
	if strings.Contains(got, "ind.") {
		t.Errorf("individual collections in %s", got)
	}
	if m := call(http.MethodGet, "/api/menu", "", http.StatusOK); strings.Contains(m, `"id":"ind"`) {
		t.Error("the menu has an empty area Individual")
	}
	call(http.MethodPost, "/api/collections/save", `{"collection":"ind.pallet"}`, http.StatusUnprocessableEntity, `"invalidDefinition"`, `"path":"title"`)
	call(http.MethodPost, "/api/collections/save",
		`{"collection":"ind.pallet","title":"Pallets","icon":"pallet","active":true,"history":false,"properties":[{"name":"kind","title":"Kind","type":"reference","refersTo":"base.devicetype","active":true}]}`,
		http.StatusOK, `"version":1`)
	call(http.MethodGet, "/api/menu", "", http.StatusOK, `{"id":"ind","title":"Individual"`, `"id":"ind.pallet","title":"Pallets","icon":"pallet"`)
	call(http.MethodGet, "/api/list/ind.pallet/meta", "", http.StatusOK, `"canHistory":false`, `"history":false`, `"refersTo":"base.devicetype"`)
	call(http.MethodGet, "/api/list/ind.pallet/targets/kind?q=w", "", http.StatusOK, `{"targets":[{"code":"WEB","name":"w"}]}`)
	call(http.MethodGet, "/api/list/ind.pallet/targets/name", "", http.StatusUnprocessableEntity)
	// The list of the collections is read-only, even for who may change definitions.
	call(http.MethodGet, "/api/list/base.collection/meta", "", http.StatusOK, `"id":"base.collection"`, `"canWrite":false`, `"canDelete":false`, `"canHistory":false`, `"canComment":false`, `"canShareViews":true`)
	call(http.MethodGet, "/api/notes/base.collection/6b2b8617d8569263dde5a1c5/count", "", http.StatusNotFound, "unknownList")
	call(http.MethodGet, "/api/collections/ind.pallet/rights", "", http.StatusOK, `"role":"ADMIN"`)
	call(http.MethodGet, "/api/collections/ind.other/rights", "", http.StatusNotFound)
	call(http.MethodGet, "/api/collections/base.device/rights", "", http.StatusNotFound)
	call(http.MethodPost, "/api/collections/ind.pallet/rights", `{"rights":[{"role":"ADMIN","version":2,"rights":["read"]}]}`, http.StatusConflict)

	// Disabled: gone from the menu and the list API, not from the screen.
	call(http.MethodPost, "/api/collections/save", `{"collection":"ind.pallet","title":"Pallets","icon":"pallet","active":false,"version":1}`, http.StatusOK)
	if m := call(http.MethodGet, "/api/menu", "", http.StatusOK); strings.Contains(m, "ind.pallet") {
		t.Error("a disabled collection is in the menu")
	}
	call(http.MethodGet, "/api/list/ind.pallet/meta", "", http.StatusNotFound, "unknownList")
	call(http.MethodGet, "/api/collections", "", http.StatusOK, `"collection":"ind.pallet"`, `"active":false`)
	call(http.MethodPost, "/api/collections/save", `{"collection":"ind.pallet","title":"P","version":1}`, http.StatusConflict, "versionConflict")

	// An import replaces the definition as it is now, or creates one in lower case.
	call(http.MethodPost, "/api/collections/import", `{"collection":"ind.Pallet","title":"Imported","icon":"pallet","active":true,"version":1}`,
		http.StatusOK, `"collection":"ind.pallet"`, `"title":"Imported"`, `"version":3`, `"created":false`)
	call(http.MethodPost, "/api/collections/import", `{"id":"6b2b8617d8569263dde5a1c5","collection":"ind.Crates","title":"Crates","icon":"x","active":true,"version":7}`,
		http.StatusOK, `"collection":"ind.crates"`, `"version":1`, `"created":true`)
	call(http.MethodPost, "/api/collections/import", `{"collection":"ind.crates"}`, http.StatusUnprocessableEntity, `"path":"title"`)

	// Rights: read may look, but not save; without a right nothing.
	setPerms("base.collection:read")
	call(http.MethodGet, "/api/collections", "", http.StatusOK, `"canWrite":false`, `"canRights":false`)
	call(http.MethodPost, "/api/collections/save", `{"collection":"ind.x","title":"X"}`, http.StatusForbidden)
	call(http.MethodPost, "/api/collections/import", `{"collection":"ind.x","title":"X"}`, http.StatusForbidden)
	setPerms("base.collection:write")
	call(http.MethodPost, "/api/collections/ind.pallet/rights", `{"rights":[]}`, http.StatusForbidden)
	setPerms("base.device:write")
	call(http.MethodGet, "/api/collections", "", http.StatusForbidden)
}
