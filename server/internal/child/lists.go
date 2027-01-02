package child

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/store"
	"github.com/Urbautz/YaWMS/server/internal/translog"
)

// The object lists of the web front end (<yawms-grid>, package list), in the
// interim JSON API until GraphQL exists. {id} is the list's menu point, e.g.
// base.devicetype; every request needs read on it for the session's role.
// Records of companies the user may not work for are not there (list
// scope.go): 404, not offered as targets, refused as values (filtered).
// A save needs write: to create a record, else for every field it changes,
// unless the field names a detailed right the role has (write.access …). A
// delete needs delete, an action its right, the history of a row and every
// request "as of" a past time (asOf) history.
//
//	GET  /api/list/{id}/meta                → list.Meta + {"canWrite", "canCreate", "canDelete", "canHistory", "canShareViews", "canComment"};
//	                                          "related": only the lists the role may read; "actions": only those it may run;
//	                                          fields it may not change (List.Field.Right) read-only
//	POST /api/list/{id}/query               list.Query → list.Result: {"rows", "total", "totals"} or {"groups", "total"}
//	POST /api/list/{id}/values              list.ValuesQuery → {"values": [{"value", "count"}]}
//	GET  /api/list/{id}/row/{rowId}[?asOf=] → {"row"} (asOf: RFC 3339, the row as it was then)
//	GET  /api/list/{id}/history/{rowId}     → list.HistoryResult {"entries": [...], "more"}, newest first
//	GET  /api/list/{id}/targets/{field}?q=[&limit=] → {"targets": [{"code", "name"}]}: the records the reference
//	                                          field may name, by code, 50 or limit (at most 500, a picker);
//	                                          needs only read on this list, whose field names them anyway
//	POST /api/list/{id}/save                list.SaveRequest {"id", "version", "values", "confirmed"?, "lang"?, "timeZone"?} → {"row", "secret"?} as saved;
//	                                          (secret: shown once, e.g. a new user's temporary password); plausibility
//	                                          rules: 422 {"error": "invalid", "fields", "rules"} or {"error": "warnings", "rules"}
//	POST /api/list/{id}/delete              list.DeleteRequest {"id", "version"} → 204
//	POST /api/list/{id}/action/{name}       list.ActionRequest {"id", "version", "params"?} → {"row", "secret"?}: e.g. setPassword;
//	                                          params: what the action's dialog asked for
//	GET  /api/list/{id}/action/{name}/{rowId} → {"data"}: what the action's dialog (list.Action.Dialog) shows for the row
//
// An action needs its right on its menu point (list.Action.Resource), and read
// on the list.
//
// Errors:
//
//	404 {"error": "unknownList"} | {"error": "notFound"}             no such list or row
//	403 {"error": "forbidden"}                                       the role lacks the right
//	422 {"error": "invalidFilter", "path", "field", "reason"}       list.FilterError
//	422 {"error": "invalid", "fields": {field: reason}}             list.ValidationError (reason e.g. "noReference")
//	409 {"error": "versionConflict"}                                changed by someone else: reload
//	409 {"error": "inUse", "uses": [{"title", "count"}]}            still referred to: not deleted
//	409 {"error": "locked"}                                         the record cannot be changed or deleted (list.Lock)
//	409 {"error": "lastAdmin"}                                      the delete would leave no administrator
//	                                                                (a change: 422 invalid, reason "lastAdmin")
//	503 {"error": "unavailable"}

// maxListBody bounds the body of list requests: filters can be long.
const maxListBody = 64 << 10

type metaResponse struct {
	list.Meta
	// CanWrite: may change records, maybe only some fields (the others are
	// read-only in Meta); CanCreate: may create them.
	CanWrite   bool `json:"canWrite"`
	CanCreate  bool `json:"canCreate"`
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
		h.log.ErrorContext(r.Context(), "cannot read the collection definitions", "user", st.username, "err", err)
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
	case (action == "query" || action == "values" || action == "save" || action == "delete") && arg == "",
		action == "action" && arg != "" && !strings.Contains(arg, "/"):
		method = http.MethodPost
	case (action == "row" || action == "history" || action == "targets") && arg != "" && !strings.Contains(arg, "/"),
		action == "action" && strings.Count(arg, "/") == 1 && !strings.HasPrefix(arg, "/") && !strings.HasSuffix(arg, "/"):
		method = http.MethodGet
	default:
		http.NotFound(w, r)
		return
	}
	if !allowMethods(w, r, method) {
		return
	}

	st, db, perms, scope, ok := h.roleAccess(w, r)
	if !ok {
		return
	}
	right := auth.Read // save and action: checked below
	switch action {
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
		h.log.WarnContext(r.Context(), "list request refused", "user", st.username, "role", st.selection.Role.Code, "list", l.ID, "right", right)
		writeJSONError(w, http.StatusForbidden, "forbidden")
		return false
	}
	if !allowed(right) {
		return
	}

	ctx, cancel := context.WithTimeout(list.WithRole(scope.limit(r.Context()), st.selection.Role.Code), apiTimeout)
	defer cancel()
	switch action {
	case "meta":
		meta := l.Meta()
		// Related lists the role may not read are not offered.
		meta.Related = slices.DeleteFunc(meta.Related, func(r list.Relation) bool { return !perms.Allows(r.List, auth.Read) })
		meta.Actions = slices.DeleteFunc(meta.Actions, func(a list.Action) bool { return !perms.Allows(a.Resource(l.ID), a.Right) })
		canWrite := false
		for i := range meta.Fields {
			f := &meta.Fields[i]
			// A new record is of the warehouse the session works in.
			if wh := st.selection.Warehouse.Code; f.Name == l.WarehouseField && wh != store.AllWarehouses {
				f.Default = wh
			}
			if f.ReadOnly {
				continue
			}
			if mayChange(perms, l, &f.Field) {
				canWrite = true
			} else {
				f.ReadOnly = true
			}
		}
		writeJSON(w, http.StatusOK, metaResponse{
			Meta:          meta,
			CanWrite:      !l.Derived && !l.ReadOnly && canWrite,
			CanCreate:     !l.Derived && !l.ReadOnly && !l.NoCreate && perms.Allows(l.ID, auth.Write),
			CanDelete:     !l.Derived && !l.ReadOnly && perms.Allows(l.ID, auth.Delete),
			CanHistory:    l.History && perms.Allows(l.ID, auth.History),
			CanShareViews: perms.Allows(l.ID, auth.Views),
			CanComment:    !l.Derived && !l.NoNotes && perms.Allows(l.ID, auth.Comment),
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
		if h.listError(w, r, st, l, err) {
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
		if h.listError(w, r, st, l, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"values": vals})

	case "row":
		row, err := db.ListRow(ctx, l, arg, r.URL.Query().Get("asOf"))
		if h.listError(w, r, st, l, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"row": row})

	case "history":
		res, err := db.ListHistory(ctx, l, arg)
		if h.listError(w, r, st, l, err) {
			return
		}
		if !perms.Allows(store.CollLogs, auth.Read) {
			for i := range res.Entries {
				res.Entries[i].RequestID = ""
			}
		}
		writeJSON(w, http.StatusOK, res)

	case "targets":
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit")) // absent or wrong: the default
		targets, err := db.ListTargets(ctx, l, arg, strings.TrimSpace(r.URL.Query().Get("q")), limit)
		if h.listError(w, r, st, l, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"targets": targets})

	case "delete":
		var req list.DeleteRequest
		if !decodeJSONPostMax(w, r, &req, maxListBody) {
			return
		}
		defer h.attempt(ctx, db, l, req.ID, nil)()
		err := db.ListDelete(ctx, l, req, st.actor())
		if h.listError(w, r, st, l, err) {
			return
		}
		h.log.InfoContext(r.Context(), "list row deleted", "user", st.username, "list", l.ID, "id", req.ID, "version", req.Version)
		w.WriteHeader(http.StatusNoContent)

	case "save":
		var req list.SaveRequest
		if !decodeJSONPostMax(w, r, &req, maxListBody) {
			return
		}
		defer h.attempt(ctx, db, l, req.ID, req.Values)()
		need := auth.Write // creating, or changing a field that needs it (or an unknown one)
		if req.ID != "" && !slices.ContainsFunc(slices.Collect(maps.Keys(req.Values)), func(name string) bool {
			f, ok := l.Field(name)
			return !ok || !mayChange(perms, l, f)
		}) {
			need = auth.Read
		}
		if !allowed(need) {
			return
		}
		ctx, completed := list.WithCompleted(ctx)
		row, secret, err := db.ListSave(ctx, l, req, st.actor())
		if h.listError(w, r, st, l, err) {
			return
		}
		verb := "changed"
		if req.ID == "" {
			verb = "created"
		}
		h.log.InfoContext(r.Context(), "list row "+verb, "user", st.username, "list", l.ID, "id", row["id"], "version", row["version"])
		writeJSON(w, http.StatusOK, rowReply(row, secret, completed()))

	case "action":
		name, rowID, data := strings.Cut(arg, "/")
		a, ok := l.Action(name)
		if !ok {
			writeJSONError(w, http.StatusNotFound, "notFound")
			return
		}
		if !perms.Allows(a.Resource(l.ID), a.Right) {
			h.log.WarnContext(r.Context(), "list action refused", "user", st.username, "role", st.selection.Role.Code, "list", l.ID, "action", a.Name)
			writeJSONError(w, http.StatusForbidden, "forbidden")
			return
		}
		if data {
			out, err := db.ListActionData(ctx, l, a.Name, rowID)
			if h.listError(w, r, st, l, err) {
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": out})
			return
		}
		var req list.ActionRequest
		if !decodeJSONPostMax(w, r, &req, maxListBody) {
			return
		}
		defer h.attempt(ctx, db, l, req.ID, nil)()
		ctx, completed := list.WithCompleted(ctx)
		row, secret, err := db.ListAction(ctx, l, a.Name, req, st.actor())
		if h.listError(w, r, st, l, err) {
			return
		}
		// Never the secret itself.
		h.log.InfoContext(r.Context(), "list action", "user", st.username, "list", l.ID, "action", a.Name, "id", req.ID, "version", row["version"])
		if a.Reports {
			reply := rowReply(row, "", completed())
			if secret != "" {
				reply["report"] = secret
			}
			writeJSON(w, http.StatusOK, reply)
			return
		}
		writeJSON(w, http.StatusOK, rowReply(row, secret, completed()))
	}
}

// attempt notes in the transaction log that the request is to change the
// record id of l ("": to create one with values). The function it returns,
// called at the end, adds the key of the record if the request was refused.
func (h *handler) attempt(ctx context.Context, db backend, l *list.List, id string, values map[string]json.RawMessage) func() {
	rec := translog.From(ctx)
	var key string
	_ = json.Unmarshal(values[l.Key], &key) // a create names it; else it stays ""
	rec.Attempt(l.Collection, id, key)
	return func() {
		if id == "" || !rec.Refused() {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if row, err := db.ListRow(ctx, l, id, ""); err == nil {
			key, _ := row[l.Key].(string)
			rec.Attempt(l.Collection, id, key)
		}
	}
}

// mayChange reports whether the role may change the field f of list l:
// with write, or with the field's detailed right.
func mayChange(perms auth.Permissions, l *list.List, f *list.Field) bool {
	return perms.Allows(l.ID, auth.Write) || f.Right != "" && perms.Allows(l.ID, f.Right)
}

// rowReply is the answer of a save or an action: the row, and the secret if
// there is one, and the workflow run steps it completed.
func rowReply(row list.Row, secret string, completed []list.CompletedStep) map[string]any {
	out := map[string]any{"row": row}
	if secret != "" {
		out["secret"] = secret
	}
	if len(completed) > 0 {
		out["completed"] = completed
	}
	return out
}

// listError answers err, if there is one, and reports whether it did.
func (h *handler) listError(w http.ResponseWriter, r *http.Request, st sessionState, l *list.List, err error) bool {
	var (
		fe *list.FilterError
		ve *list.ValidationError
		we *list.WarningError
		ue *list.InUseError
	)
	switch {
	case err == nil:
		return false
	case errors.As(err, &fe):
		writeJSONError(w, http.StatusUnprocessableEntity, "invalidFilter", "path", fe.Path, "field", fe.Field, "reason", fe.Reason)
	case errors.As(err, &ve):
		if len(ve.Rules) > 0 {
			writeJSONError(w, http.StatusUnprocessableEntity, "invalid", "fields", ve.Fields, "rules", ve.Rules)
		} else {
			writeJSONError(w, http.StatusUnprocessableEntity, "invalid", "fields", ve.Fields)
		}
	case errors.As(err, &we):
		writeJSONError(w, http.StatusUnprocessableEntity, "warnings", "rules", we.Rules)
	case errors.As(err, &ue):
		writeJSONError(w, http.StatusConflict, "inUse", "uses", ue.Uses)
	case errors.Is(err, list.ErrLocked):
		writeJSONError(w, http.StatusConflict, "locked")
	case errors.Is(err, list.ErrLastAdmin):
		writeJSONError(w, http.StatusConflict, "lastAdmin")
	case errors.Is(err, store.ErrVersionConflict):
		writeJSONError(w, http.StatusConflict, "versionConflict")
	case errors.Is(err, store.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "notFound")
	default:
		h.log.ErrorContext(r.Context(), "list request failed", "user", st.username, "list", l.ID, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
	}
	return true
}
