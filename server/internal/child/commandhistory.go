package child

import (
	"context"
	"errors"
	"net/http"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The command bar history (store sys.commandhistory): the commands the user
// ran, newest first, each once. It belongs to the user, not to the role, so
// no selection is needed. A command is kept in its parts, the command bar
// writes the text from them:
//
//	command = {"fn": "base.device", "search"?: "scanner", "view"?: "compact", "filter"?: "open"}
//	        | {"fn": "mas.itemhut", "view"?, "filter"?, "exec": "set",
//	           "set"?: [{"field": "maxQty", "value": "12"}], "objects": [["SKU-1", "BOX"], …]}
//
//	GET  /api/commandhistory  → {"entries": [command, …]}
//	POST /api/commandhistory  {"add": command} | {"remove": command} → {"entries"}
//	                          422 {"error": "invalidCommand"}: fn not a menu point id, view or
//	                          filter not a saved name, search too long or with control characters;
//	                          exec without objects or with a search, set with another exec, or
//	                          beyond the limits (store.MaxCommandObjects …)

type commandHistoryRequest struct {
	Add    *store.Command `json:"add"`
	Remove *store.Command `json:"remove"`
}

type commandHistoryResponse struct {
	Entries []store.Command `json:"entries"`
}

// commandsOf is the history as the page gets it: the commands, without when they ran.
func commandsOf(es []store.CommandEntry) []store.Command {
	out := make([]store.Command, 0, len(es))
	for _, e := range es {
		out = append(out, e.Command)
	}
	return out
}

func (h *handler) commandHistory(w http.ResponseWriter, r *http.Request) {
	if !allowMethods(w, r, http.MethodGet, http.MethodHead, http.MethodPost) {
		return
	}
	var req commandHistoryRequest
	if r.Method == http.MethodPost {
		if !decodeJSONPost(w, r, &req) {
			return
		}
		if (req.Add == nil) == (req.Remove == nil) {
			writeJSONError(w, http.StatusBadRequest, "malformed")
			return
		}
	}
	st, db := h.snapshot()
	if st.mustChangePassword {
		writeJSONError(w, http.StatusConflict, "passwordChangeRequired")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	u, err := db.User(ctx, st.userID)
	if err == nil && !u.Active {
		writeJSONError(w, http.StatusForbidden, "userInactive")
		return
	}
	var entries []store.CommandEntry
	switch {
	case err != nil:
	case req.Add != nil:
		entries, err = db.AddCommand(ctx, st.userID, *req.Add)
		if errors.Is(err, store.ErrInvalidCommand) {
			writeJSONError(w, http.StatusUnprocessableEntity, "invalidCommand")
			return
		}
	case req.Remove != nil:
		entries, err = db.RemoveCommand(ctx, st.userID, *req.Remove)
		if errors.Is(err, store.ErrInvalidCommand) {
			writeJSONError(w, http.StatusUnprocessableEntity, "invalidCommand")
			return
		}
	default:
		entries, err = db.CommandHistory(ctx, st.userID)
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "cannot read or change the command history", "user", st.username, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	writeJSON(w, http.StatusOK, commandHistoryResponse{Entries: commandsOf(entries)})
}
