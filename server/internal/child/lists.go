package child

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The object lists of the web front end (<yawms-grid>, package list), in the
// interim JSON API until GraphQL exists. {id} is the list's menu point, e.g.
// base.devicetype; every request needs read on it for the session's role,
// a save needs write.
//
//	GET  /api/list/{id}/meta         → list.Meta + {"canWrite"}: fields, operators, default sort, limits
//	POST /api/list/{id}/query        list.Query → list.Result: {"rows", "total", "totals"} or {"groups", "total"}
//	POST /api/list/{id}/values       list.ValuesQuery → {"values": [{"value", "count"}]}
//	GET  /api/list/{id}/row/{rowId}  → {"row"}
//	POST /api/list/{id}/save         list.SaveRequest {"id", "version", "values"} → {"row"} as saved
//
// Errors:
//
//	404 {"error": "unknownList"} | {"error": "notFound"}             no such list or row
//	403 {"error": "forbidden"}                                       the role lacks the right
//	422 {"error": "invalidFilter", "path", "field", "reason"}       list.FilterError
//	422 {"error": "invalid", "fields": {field: reason}}             list.ValidationError
//	409 {"error": "versionConflict"}                                changed by someone else: reload
//	503 {"error": "unavailable"}

// maxListBody bounds the body of list requests: filters can be long.
const maxListBody = 64 << 10

type metaResponse struct {
	list.Meta
	CanWrite bool `json:"canWrite"`
}

func (h *handler) serveList(w http.ResponseWriter, r *http.Request, rest string) {
	id, action, _ := strings.Cut(rest, "/")
	action, arg, _ := strings.Cut(action, "/")
	l, ok := list.Get(id)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "unknownList")
		return
	}

	var method string
	switch {
	case action == "meta" && arg == "":
		method = http.MethodGet
	case (action == "query" || action == "values" || action == "save") && arg == "":
		method = http.MethodPost
	case action == "row" && arg != "" && !strings.Contains(arg, "/"):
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
	if action == "save" {
		right = auth.Write
	}
	if !perms.Allows(l.ID, right) {
		h.log.Warn("list request refused", "user", st.username, "role", st.selection.Role.Code, "list", l.ID, "right", right)
		writeJSONError(w, http.StatusForbidden, "forbidden")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	switch action {
	case "meta":
		writeJSON(w, http.StatusOK, metaResponse{Meta: l.Meta(), CanWrite: perms.Allows(l.ID, auth.Write)})

	case "query":
		var q list.Query
		if !decodeJSONPostMax(w, r, &q, maxListBody) {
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
		vals, err := db.ListValues(ctx, l, q)
		if h.listError(w, st, l, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"values": vals})

	case "row":
		row, err := db.ListRow(ctx, l, arg)
		if h.listError(w, st, l, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"row": row})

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
	)
	switch {
	case err == nil:
		return false
	case errors.As(err, &fe):
		writeJSONError(w, http.StatusUnprocessableEntity, "invalidFilter", "path", fe.Path, "field", fe.Field, "reason", fe.Reason)
	case errors.As(err, &ve):
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid", "fields", ve.Fields)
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
