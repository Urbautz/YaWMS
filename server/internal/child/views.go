package child

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// Saved views and filters of the object lists (store sys.view, package
// list ValidateSaved). {list} is the list's menu point; every request needs
// read on it. Personal views and filters belong to the user, who may save
// and delete them; shared ones are seen by everyone who may read the list,
// and only the views right saves, deletes or makes one the default for
// everyone. Own defaults (base.user listDefaults) need only read.
//
//	GET  /api/views/{list}          → views response (below)
//	POST /api/views/{list}/save     {"kind", "name", "shared", "state": {…}, "overwrite"}
//	                                → views response + "saved": the view as stored
//	POST /api/views/{list}/delete   {"id", "version"} → views response
//	POST /api/views/{list}/default  {"kind", "id": view id | null, "standard", "shared"}
//	                                → views response. Own default: the view id, or with
//	                                standard the standard layout (no filter), or neither:
//	                                the default for everyone. Shared: the view id or null
//
// The views response is {"views": [{"id", "kind", "name", "shared", "default",
// "version", "state"}], "defaults": {"view", "filter"}, "canShare"}, the
// views by name; defaults holds the user's own ones: a view id or
// "standard" (absent: none, the default for everyone applies).
//
// Errors:
//
//	404 {"error": "unknownList"} | {"error": "notFound"}
//	403 {"error": "forbidden"}                       no read, or a shared one without the views right
//	409 {"error": "nameTaken"}                       save without overwrite
//	409 {"error": "versionConflict"}                 delete of a changed view
//	422 {"error": "invalidName"}                     not ^[A-Za-z0-9][A-Za-z0-9_.-]{0,39}$
//	422 {"error": "invalidState", "field", "reason"} list.StateError
//	422 {"error": "invalidFilter", "path", "field", "reason"} list.FilterError
//	422 {"error": "invalid"}                         kind, or a view of another list or kind
//	422 {"error": "tooManyDefaults", "max"}

// savedView is a store.SavedView as the browser gets it.
type savedView struct {
	ID      string          `json:"id"`
	Kind    string          `json:"kind"`
	Name    string          `json:"name"`
	Shared  bool            `json:"shared"`
	Default bool            `json:"default"`
	Version int64           `json:"version"`
	State   json.RawMessage `json:"state"`
}

func savedViewOf(v store.SavedView) savedView {
	return savedView{ID: v.ID.Hex(), Kind: v.Kind, Name: v.Name, Shared: v.Shared(), Default: v.Default, Version: v.Version, State: json.RawMessage(v.State)}
}

type viewsResponse struct {
	Views    []savedView       `json:"views"`
	Defaults map[string]string `json:"defaults"`
	CanShare bool              `json:"canShare"`
	Saved    *savedView        `json:"saved,omitempty"`
}

type saveViewRequest struct {
	Kind      string          `json:"kind"`
	Name      string          `json:"name"`
	Shared    bool            `json:"shared"`
	State     json.RawMessage `json:"state"`
	Overwrite bool            `json:"overwrite"`
}

type deleteViewRequest struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

type defaultViewRequest struct {
	Kind     string  `json:"kind"`
	ID       *string `json:"id"`
	Standard bool    `json:"standard"`
	Shared   bool    `json:"shared"`
}

func (h *handler) serveViews(w http.ResponseWriter, r *http.Request, rest string) {
	id, action, _ := strings.Cut(rest, "/")
	l, ok := h.findList(w, r, id)
	if !ok {
		return
	}
	switch action {
	case "":
		if !allowMethods(w, r, http.MethodGet, http.MethodHead) {
			return
		}
	case "save", "delete", "default":
		if !allowMethods(w, r, http.MethodPost) {
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	st, db, perms, ok := h.rolePermissions(w, r)
	if !ok {
		return
	}
	if !perms.Allows(l.ID, auth.Read) {
		writeJSONError(w, http.StatusForbidden, "forbidden")
		return
	}
	canShare := perms.Allows(l.ID, auth.Views)
	// mayChange: own views always, shared ones only with the views right.
	mayChange := func(shared bool) bool {
		if !shared || canShare {
			return true
		}
		h.log.WarnContext(r.Context(), "shared view change refused", "user", st.username, "role", st.selection.Role.Code, "list", l.ID)
		writeJSONError(w, http.StatusForbidden, "forbidden")
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	var saved *savedView
	var err error
	switch action {
	case "save":
		var req saveViewRequest
		if !decodeJSONPostMax(w, r, &req, maxListBody) {
			return
		}
		if req.Kind != store.KindView && req.Kind != store.KindFilter {
			writeJSONError(w, http.StatusUnprocessableEntity, "invalid")
			return
		}
		if !store.ValidViewName(req.Name) {
			writeJSONError(w, http.StatusUnprocessableEntity, "invalidName")
			return
		}
		if !mayChange(req.Shared) {
			return
		}
		state, verr := l.ValidateSaved(req.Kind, req.State)
		if h.stateError(w, r, verr) {
			return
		}
		v := store.SavedView{List: l.ID, Kind: req.Kind, Name: req.Name, State: state}
		if !req.Shared {
			v.Owner = st.username
		}
		var sv store.SavedView
		sv, err = db.SaveView(ctx, v, req.Overwrite, st.actor())
		if errors.Is(err, store.ErrViewNameTaken) {
			writeJSONError(w, http.StatusConflict, "nameTaken")
			return
		}
		if err == nil {
			out := savedViewOf(sv)
			saved = &out
			h.log.InfoContext(r.Context(), "view saved", "user", st.username, "list", l.ID, "kind", sv.Kind, "name", sv.Name, "shared", sv.Shared(), "version", sv.Version)
		}

	case "delete":
		var req deleteViewRequest
		if !decodeJSONPost(w, r, &req) {
			return
		}
		oid, perr := bson.ObjectIDFromHex(req.ID)
		if perr != nil {
			writeJSONError(w, http.StatusNotFound, "notFound")
			return
		}
		var v store.SavedView
		v, err = db.FindView(ctx, oid)
		if err == nil && (v.List != l.ID || (!v.Shared() && v.Owner != st.username)) {
			err = store.ErrNotFound
		}
		if err == nil && !mayChange(v.Shared()) {
			return
		}
		if err == nil {
			err = db.DeleteView(ctx, oid, req.Version, st.actor())
		}
		if err == nil {
			h.log.InfoContext(r.Context(), "view deleted", "user", st.username, "list", l.ID, "kind", v.Kind, "name", v.Name, "shared", v.Shared())
		}

	case "default":
		var req defaultViewRequest
		if !decodeJSONPost(w, r, &req) {
			return
		}
		if req.Kind != store.KindView && req.Kind != store.KindFilter || (req.Shared && req.Standard) || (req.ID != nil && req.Standard) {
			writeJSONError(w, http.StatusBadRequest, "malformed")
			return
		}
		var oid *bson.ObjectID
		if req.ID != nil {
			id, perr := bson.ObjectIDFromHex(*req.ID)
			if perr != nil {
				writeJSONError(w, http.StatusNotFound, "notFound")
				return
			}
			oid = &id
		}
		if req.Shared {
			if !mayChange(true) {
				return
			}
			err = db.SetSharedDefault(ctx, l.ID, req.Kind, oid, st.actor())
		} else {
			_, err = db.SetPersonalDefault(ctx, st.userID, l.ID, req.Kind, oid, req.Standard, st.actor())
		}
		if errors.Is(err, store.ErrTooManyDefaults) {
			writeJSONError(w, http.StatusUnprocessableEntity, "tooManyDefaults", "max", store.MaxListDefaults)
			return
		}
		if err == nil {
			h.log.InfoContext(r.Context(), "view default set", "user", st.username, "list", l.ID, "kind", req.Kind, "shared", req.Shared, "standard", req.Standard)
		}
	}
	if h.viewError(w, r, st, l, err) {
		return
	}
	res, err := h.viewsOf(ctx, db, st, l, canShare)
	if h.viewError(w, r, st, l, err) {
		return
	}
	res.Saved = saved
	writeJSON(w, http.StatusOK, res)
}

// viewsOf reads the views and filters of l that the user sees, and the
// user's own defaults of l (only those that name one of them).
func (h *handler) viewsOf(ctx context.Context, db backend, st sessionState, l *list.List, canShare bool) (viewsResponse, error) {
	vs, err := db.ListViews(ctx, l.ID, st.username)
	if err != nil {
		return viewsResponse{}, err
	}
	u, err := db.User(ctx, st.userID)
	if err != nil {
		return viewsResponse{}, err
	}
	res := viewsResponse{Views: make([]savedView, 0, len(vs)), Defaults: map[string]string{}, CanShare: canShare}
	for _, v := range vs {
		res.Views = append(res.Views, savedViewOf(v))
	}
	for _, d := range u.ListDefaults {
		switch {
		case d.List != l.ID:
		case d.View == nil:
			res.Defaults[d.Kind] = "standard"
		case slices.ContainsFunc(vs, func(v store.SavedView) bool { return v.ID == *d.View && v.Kind == d.Kind }):
			res.Defaults[d.Kind] = d.View.Hex()
		}
	}
	return res, nil
}

// stateError answers an invalid saved state, if err is one, and reports whether it did.
func (h *handler) stateError(w http.ResponseWriter, r *http.Request, err error) bool {
	var (
		se *list.StateError
		fe *list.FilterError
	)
	switch {
	case err == nil:
		return false
	case errors.As(err, &se):
		writeJSONError(w, http.StatusUnprocessableEntity, "invalidState", "field", se.Field, "reason", se.Reason)
	case errors.As(err, &fe):
		writeJSONError(w, http.StatusUnprocessableEntity, "invalidFilter", "path", fe.Path, "field", fe.Field, "reason", fe.Reason)
	default:
		writeJSONError(w, http.StatusUnprocessableEntity, "invalidState", "field", "", "reason", list.ReasonMalformed)
	}
	return true
}

// viewError answers err, if there is one, and reports whether it did.
func (h *handler) viewError(w http.ResponseWriter, r *http.Request, st sessionState, l *list.List, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "notFound")
	case errors.Is(err, store.ErrVersionConflict):
		writeJSONError(w, http.StatusConflict, "versionConflict")
	case errors.Is(err, store.ErrInvalidView):
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid")
	default:
		h.log.ErrorContext(r.Context(), "views request failed", "user", st.username, "list", l.ID, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
	}
	return true
}
