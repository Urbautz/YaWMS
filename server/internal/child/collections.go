package child

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The API of the menu point "Collections" (base.collection): the individual
// collections, and the properties and status values that admins add to the
// collections of YaWMS (package store, custom.go). Interim, like the rest of
// the JSON API (session.go).
//
//	GET  /api/collections               → {"collections": [collectionInfo], "canWrite", "canRights"}
//	POST /api/collections/save          store.CustomCollection → {"custom"} as saved; without "id": a new one
//	POST /api/collections/import        store.CustomCollection, as exported → {"custom", "created"}: replaces the
//	                                    definition of the same collection, whatever its version, or creates it
//	GET  /api/collections/{coll}/rights → {"rights": [store.RoleRights]}, only for individual collections
//	POST /api/collections/{coll}/rights {"rights": [store.RoleRights]} → the same; "version" as read
//
// Reading needs read, saving write on base.collection; changing rights also
// write.permissions on base.role. Nothing can be deleted: an individual
// collection can be disabled ("active": false).
//
// Errors, beside those of the list API:
//
//	422 {"error": "invalidDefinition", "issues": [store.Issue]}
//	500 {"error": "notApplied"}   saved, but the database refused the change; saving again tries again

const (
	collectionsItem   = "base.collection"
	maxDefinitionBody = 512 << 10
	// applyTimeout bounds a save: it can build an index or fill a history.
	applyTimeout = 3 * time.Minute
)

// collectionInfo is a collection as the screen shows it.
type collectionInfo struct {
	Collection string `json:"collection"`
	Title      string `json:"title"`
	Icon       string `json:"icon"`
	// System: a collection of YaWMS, which can only be added to.
	System bool `json:"system"`
	Active bool `json:"active"`
	// Fields are those of YaWMS, which cannot be changed.
	Fields []systemField `json:"fields"`
	// Custom is what was added; nil: nothing yet.
	Custom *store.CustomCollection `json:"custom"`
}

type systemField struct {
	Name        string              `json:"name"`
	Title       string              `json:"title"`
	Type        list.FieldType      `json:"type"`
	Options     []store.StatusValue `json:"options,omitempty"`
	Initial     []string            `json:"initial,omitempty"`
	Transitions map[string][]string `json:"transitions,omitempty"`
}

type collectionsResponse struct {
	Collections []collectionInfo `json:"collections"`
	CanWrite    bool             `json:"canWrite"`
	CanRights   bool             `json:"canRights"`
}

func canChangeRights(perms auth.Permissions) bool {
	return perms.Allows(collectionsItem, auth.Write) && perms.Allows("base.role", "write.permissions")
}

func (h *handler) collections(w http.ResponseWriter, r *http.Request) {
	if !allowMethods(w, r, http.MethodGet) {
		return
	}
	st, _, perms, ok := h.rolePermissions(w, r)
	if !ok || !h.allowCollections(w, r, st, perms.Allows(collectionsItem, auth.Read), auth.Read) {
		return
	}
	cat, ok := h.catalog(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, collectionsResponse{
		Collections: collectionInfos(cat), CanWrite: perms.Allows(collectionsItem, auth.Write), CanRights: canChangeRights(perms),
	})
}

// collectionInfos lists the individual collections, then those of YaWMS.
func collectionInfos(cat *list.Catalog) []collectionInfo {
	out := []collectionInfo{}
	custom := cat.Custom()
	for i := range custom {
		if c := &custom[i]; store.IsIndividual(c.Collection) {
			out = append(out, collectionInfo{Collection: c.Collection, Title: c.Title, Icon: c.Icon, Active: c.Active, Fields: []systemField{}, Custom: c})
		}
	}
	slices.SortStableFunc(out, func(a, b collectionInfo) int {
		return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
	})
	for _, l := range cat.System() {
		item, _ := auth.ItemByID(l.ID)
		info := collectionInfo{Collection: l.ID, Title: l.Title, Icon: item.Icon, System: true, Active: true}
		own := map[string]bool{}
		if j := slices.IndexFunc(custom, func(c store.CustomCollection) bool { return c.Collection == l.ID }); j >= 0 {
			info.Custom = &custom[j]
			for _, p := range custom[j].Properties {
				own[store.FieldName(l.ID, p.Name)] = true
			}
		}
		for _, f := range l.Fields {
			if own[f.Name] || f.ReadOnly {
				continue
			}
			sf := systemField{Name: f.Name, Title: f.Title, Type: f.Type}
			if f.IsStatus() { // the rules of YaWMS only; own ones are in custom
				for _, o := range f.Options {
					if o.System {
						sf.Options = append(sf.Options, o)
					}
				}
				sf.Initial, sf.Transitions = f.Initial, systemTransitions(f)
			}
			info.Fields = append(info.Fields, sf)
		}
		out = append(out, info)
	}
	return out
}

func systemTransitions(f list.Field) map[string][]string {
	system := map[string]bool{}
	for _, o := range f.Options {
		system[o.Value] = o.System
	}
	out := map[string][]string{}
	for from, tos := range f.Transitions {
		for _, to := range tos {
			if system[from] && system[to] {
				out[from] = append(out[from], to)
			}
		}
	}
	return out
}

func (h *handler) allowCollections(w http.ResponseWriter, r *http.Request, st sessionState, ok bool, right string) bool {
	if !ok {
		h.log.WarnContext(r.Context(), "collections request refused", "user", st.username, "role", st.selection.Role.Code, "right", right)
		writeJSONError(w, http.StatusForbidden, "forbidden")
	}
	return ok
}

func (h *handler) serveCollection(w http.ResponseWriter, r *http.Request, rest string) {
	if rest == "save" || rest == "import" {
		h.saveCollection(w, r, rest == "import")
		return
	}
	coll, action, _ := strings.Cut(rest, "/")
	if action != "rights" || !store.IsIndividual(coll) {
		http.NotFound(w, r)
		return
	}
	h.collectionRights(w, r, coll)
}

// saveCollection saves a definition; imported: one from a file
// (store.PrepareImport), checked just the same.
func (h *handler) saveCollection(w http.ResponseWriter, r *http.Request, imported bool) {
	st, db, perms, ok := h.rolePermissions(w, r)
	if !ok || !h.allowCollections(w, r, st, perms.Allows(collectionsItem, auth.Write), auth.Write) {
		return
	}
	var req store.CustomCollection
	if !decodeJSONPostMax(w, r, &req, maxDefinitionBody) {
		return
	}
	created := req.ID.IsZero()
	if imported {
		cat, ok := h.catalog(w, r)
		if !ok {
			return
		}
		req, created = store.PrepareImport(req, cat.Custom())
	}
	ctx, cancel := context.WithTimeout(r.Context(), applyTimeout)
	defer cancel()
	saved, err := db.SaveDefinition(ctx, req, st.actor(), h.log)
	var invalid *store.DefinitionError
	switch {
	case errors.As(err, &invalid):
		writeJSONError(w, http.StatusUnprocessableEntity, "invalidDefinition", "issues", invalid.Issues)
	case errors.Is(err, store.ErrVersionConflict):
		writeJSONError(w, http.StatusConflict, "versionConflict")
	case errors.Is(err, store.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "notFound")
	case errors.Is(err, store.ErrNotApplied):
		h.log.ErrorContext(r.Context(), "collection definition not applied", "user", st.username, "collection", saved.Collection, "err", err)
		writeJSONError(w, http.StatusInternalServerError, "notApplied")
	case err != nil:
		h.log.ErrorContext(r.Context(), "cannot save the collection definition", "user", st.username, "collection", req.Collection, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
	default:
		h.log.InfoContext(r.Context(), "collection definition saved", "user", st.username, "collection", saved.Collection, "version", saved.Version,
			"active", saved.Active, "imported", imported)
		writeJSON(w, http.StatusOK, map[string]any{"custom": saved, "created": created})
	}
}

type rightsBody struct {
	Rights []store.RoleRights `json:"rights"`
}

func (h *handler) collectionRights(w http.ResponseWriter, r *http.Request, coll string) {
	if !allowMethods(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	st, db, perms, ok := h.rolePermissions(w, r)
	if !ok {
		return
	}
	var req rightsBody
	if r.Method == http.MethodPost {
		if !h.allowCollections(w, r, st, canChangeRights(perms), "write.permissions") || !decodeJSONPostMax(w, r, &req, maxListBody) {
			return
		}
	} else if !h.allowCollections(w, r, st, perms.Allows(collectionsItem, auth.Read), auth.Read) {
		return
	}
	cat, ok := h.catalog(w, r)
	if !ok {
		return
	}
	if !slices.ContainsFunc(cat.Custom(), func(c store.CustomCollection) bool { return c.Collection == coll }) {
		writeJSONError(w, http.StatusNotFound, "notFound")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	var err error
	if r.Method == http.MethodPost {
		err = db.SetCollectionRights(ctx, coll, req.Rights, st.actor())
	}
	var res rightsBody
	if err == nil {
		res.Rights, err = db.CollectionRights(ctx, coll)
	}
	switch {
	case errors.Is(err, store.ErrVersionConflict):
		writeJSONError(w, http.StatusConflict, "versionConflict")
	case errors.Is(err, store.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "notFound")
	case errors.Is(err, store.ErrInvalidRight):
		writeJSONError(w, http.StatusBadRequest, "malformed")
	case errors.Is(err, store.ErrLockedRole):
		writeJSONError(w, http.StatusConflict, "locked")
	case err != nil:
		h.log.ErrorContext(r.Context(), "cannot read or change the rights", "user", st.username, "collection", coll, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
	default:
		if r.Method == http.MethodPost {
			h.log.InfoContext(r.Context(), "collection rights changed", "user", st.username, "collection", coll)
		}
		writeJSON(w, http.StatusOK, res)
	}
}
