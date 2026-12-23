package child

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The object lists of the web front end (<yawms-grid>, package list), in the
// interim JSON API until GraphQL exists. {id} is the list's menu point, e.g.
// base.devicetype; every request needs read on it for the session's role.
// A save needs write, a delete delete, the history of a row and every
// request "as of" a past time (asOf) history.
//
//	GET  /api/list/{id}/meta                → list.Meta + {"canWrite", "canDelete", "canHistory", "canShareViews", "canComment"};
//	                                          "related": only the lists the role may read
//	POST /api/list/{id}/query               list.Query → list.Result: {"rows", "total", "totals"} or {"groups", "total"}
//	POST /api/list/{id}/values              list.ValuesQuery → {"values": [{"value", "count"}]}
//	GET  /api/list/{id}/row/{rowId}[?asOf=] → {"row"} (asOf: RFC 3339, the row as it was then)
//	GET  /api/list/{id}/history/{rowId}     → list.HistoryResult {"entries": [...], "more"}, newest first
//	GET  /api/list/{id}/targets/{field}?q=  → {"targets": [{"code", "name"}]}: the records the reference field may
//	                                          name; needs only read on this list, whose field names them anyway
//	POST /api/list/{id}/save                list.SaveRequest {"id", "version", "values"} → {"row"} as saved
//	POST /api/list/{id}/delete              list.DeleteRequest {"id", "version"} → 204
//
// Errors:
//
//	404 {"error": "unknownList"} | {"error": "notFound"}             no such list or row
//	403 {"error": "forbidden"}                                       the role lacks the right
//	422 {"error": "invalidFilter", "path", "field", "reason"}       list.FilterError
//	422 {"error": "invalid", "fields": {field: reason}}             list.ValidationError (reason e.g. "noReference")
//	409 {"error": "versionConflict"}                                changed by someone else: reload
//	409 {"error": "inUse", "uses": [{"title", "count"}]}            still referred to: not deleted
//	503 {"error": "unavailable"}

// maxListBody bounds the body of list requests: filters can be long.
const maxListBody = 64 << 10

type metaResponse struct {
	list.Meta
	CanWrite   bool `json:"canWrite"`
	CanDelete  bool `json:"canDelete"`
	CanHistory bool `json:"canHistory"`
	// CanShareViews: may share saved views and filters and set the defaults
	// for everyone (views.go).
	CanShareViews bool `json:"canShareViews"`
	// CanComment: may add comments and documents to records (notes.go).
	CanComment bool `json:"canComment"`
}

// findList returns the list id, or answers the request: 404 "unknownList".
func (h *handler) findList(w http.ResponseWriter, r *http.Request, id string) (*list.List, bool) {
	cat, ok := h.catalog(w, r)
	if !ok {
		return nil, false
	}
	l, ok := cat.Get(id)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "unknownList")
	}
	return l, ok
}

// catalog returns the lists as they are defined now, or answers the request.
func (h *handler) catalog(w http.ResponseWriter, r *http.Request) (*list.Catalog, bool) {
	st, db := h.snapshot()
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	cat, err := db.Catalog(ctx)
	if err != nil {
		h.log.Error("cannot read the collection definitions", "user", st.username, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
		return nil, false
	}
	return cat, true
}

func (h *handler) serveList(w http.ResponseWriter, r *http.Request, rest string) {
	id, action, _ := strings.Cut(rest, "/")
	action, arg, _ := strings.Cut(action, "/")
	l, ok := h.findList(w, r, id)
	if !ok {
		return
	}

	var method string
	switch {
	case action == "meta" && arg == "":
		method = http.MethodGet
	case (action == "query" || action == "values" || action == "save" || action == "delete") && arg == "":
		method = http.MethodPost
	case (action == "row" || action == "history" || action == "targets") && arg != "" && !strings.Contains(arg, "/"):
		method = http.MethodGet
	default:
		http.NotFound(w, r)
		return
	}
	if !allowMethods(w, r, method) {
		return
	}

	st, db, perms, ok := h.rolePermissions(w, r)
	if !ok {
		return
	}
	right := auth.Read
	switch action {
	case "save":
		right = auth.Write
	case "delete":
		right = auth.Delete
	case "history":
		right = auth.History
	case "row":
		if r.URL.Query().Get("asOf") != "" {
			right = auth.History
		}
	}
	// allowed checks a right; a refusal is answered and logged.
	allowed := func(right string) bool {
		if perms.Allows(l.ID, right) {
			return true
		}
		h.log.Warn("list request refused", "user", st.username, "role", st.selection.Role.Code, "list", l.ID, "right", right)
		writeJSONError(w, http.StatusForbidden, "forbidden")
		return false
	}
	if !allowed(right) {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	switch action {
	case "meta":
		meta := l.Meta()
		// Related lists the role may not read are not offered.
		meta.Related = slices.DeleteFunc(meta.Related, func(r list.Relation) bool { return !perms.Allows(r.List, auth.Read) })
		writeJSON(w, http.StatusOK, metaResponse{
			Meta:          meta,
			CanWrite:      !l.Derived && perms.Allows(l.ID, auth.Write),
			CanDelete:     !l.Derived && perms.Allows(l.ID, auth.Delete),
			CanHistory:    l.History && perms.Allows(l.ID, auth.History),
			CanShareViews: perms.Allows(l.ID, auth.Views),
			CanComment:    !l.Derived && perms.Allows(l.ID, auth.Comment),
		})

	case "query":
		var q list.Query
		if !decodeJSONPostMax(w, r, &q, maxListBody) {
			return
		}
		if q.AsOf != "" && !allowed(auth.History) {
			return
		}
		res, err := db.ListQuery(ctx, l, q)
		if h.listError(w, st, l, err) {
			return
		}
		writeJSON(w, http.StatusOK, res)

	case "values":
		var q list.ValuesQuery
		if !decodeJSONPostMax(w, r, &q, maxListBody) {
			return
		}
		if q.AsOf != "" && !allowed(auth.History) {
			return
		}
		vals, err := db.ListValues(ctx, l, q)
		if h.listError(w, st, l, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"values": vals})

	case "row":
		row, err := db.ListRow(ctx, l, arg, r.URL.Query().Get("asOf"))
		if h.listError(w, st, l, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"row": row})

	case "history":
		res, err := db.ListHistory(ctx, l, arg)
		if h.listError(w, st, l, err) {
			return
		}
		writeJSON(w, http.StatusOK, res)

	case "targets":
		targets, err := db.ListTargets(ctx, l, arg, strings.TrimSpace(r.URL.Query().Get("q")))
		if h.listError(w, st, l, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"targets": targets})

	case "delete":
		var req list.DeleteRequest
		if !decodeJSONPostMax(w, r, &req, maxListBody) {
			return
		}
		err := db.ListDelete(ctx, l, req, st.actor())
		if h.listError(w, st, l, err) {
			return
		}
		h.log.Info("list row deleted", "user", st.username, "list", l.ID, "id", req.ID, "version", req.Version)
		w.WriteHeader(http.StatusNoContent)

	case "save":
		var req list.SaveRequest
		if !decodeJSONPostMax(w, r, &req, maxListBody) {
			return
		}
		row, err := db.ListSave(ctx, l, req, st.actor())
		if h.listError(w, st, l, err) {
			return
		}
		verb := "changed"
		if req.ID == "" {
			verb = "created"
		}
		h.log.Info("list row "+verb, "user", st.username, "list", l.ID, "id", row["id"], "version", row["version"])
		writeJSON(w, http.StatusOK, map[string]any{"row": row})
	}
}

// listError answers err, if there is one, and reports whether it did.
func (h *handler) listError(w http.ResponseWriter, st sessionState, l *list.List, err error) bool {
	var (
		fe *list.FilterError
		ve *list.ValidationError
		ue *list.InUseError
	)
	switch {
	case err == nil:
		return false
	case errors.As(err, &fe):
		writeJSONError(w, http.StatusUnprocessableEntity, "invalidFilter", "path", fe.Path, "field", fe.Field, "reason", fe.Reason)
	case errors.As(err, &ve):
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid", "fields", ve.Fields)
	case errors.As(err, &ue):
		writeJSONError(w, http.StatusConflict, "inUse", "uses", ue.Uses)
	case errors.Is(err, store.ErrVersionConflict):
		writeJSONError(w, http.StatusConflict, "versionConflict")
	case errors.Is(err, store.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "notFound")
	default:
		h.log.Error("list request failed", "user", st.username, "list", l.ID, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
	}
	return true
}
