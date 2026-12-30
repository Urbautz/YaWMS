package child

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// The scratchpad: objects the user put aside (the record panel's Share
// menu), listed on the new tab page. It belongs to the user, not to the
// role, so reading it and taking an object off need no selection; putting an
// object on it needs read on the object's list. An entry stays when its
// object is deleted: the browser then shows the object's history.

// scratchpadEntry is a store.ScratchpadEntry as the browser gets it, with
// the title and icon of its list (also for lists the role may not read).
type scratchpadEntry struct {
	List      string    `json:"list"`
	ListTitle string    `json:"listTitle"`
	ListIcon  string    `json:"listIcon"`
	ID        string    `json:"id"`
	Code      string    `json:"code"`
	Name      string    `json:"name,omitempty"`
	Remark    string    `json:"remark,omitempty"`
	At        time.Time `json:"at"`
}

// scratchpadEntries returns es for the browser; areas are the menu areas
// beside auth.Menu.
func scratchpadEntries(es []store.ScratchpadEntry, areas []auth.Area) []scratchpadEntry {
	out := make([]scratchpadEntry, 0, len(es))
	for _, e := range es {
		title, icon := e.List, "description"
		if it, ok := auth.ItemByID(e.List, areas...); ok {
			title, icon = it.Title, it.Icon
		}
		out = append(out, scratchpadEntry{
			List: e.List, ListTitle: title, ListIcon: icon, ID: e.ID,
			Code: e.Code, Name: e.Name, Remark: e.Remark, At: e.At,
		})
	}
	return out
}

type scratchpadRequest struct {
	Op     string `json:"op"` // add, remove
	List   string `json:"list"`
	ID     string `json:"id"`
	Code   string `json:"code"`
	Name   string `json:"name"`
	Remark string `json:"remark"`
}

type scratchpadResponse struct {
	Entries []scratchpadEntry `json:"entries"`
}

// scratchpad answers (GET) or changes (POST) the user's scratchpad.
func (h *handler) scratchpad(w http.ResponseWriter, r *http.Request) {
	if !allowMethods(w, r, http.MethodGet, http.MethodHead, http.MethodPost) {
		return
	}
	var req scratchpadRequest
	if r.Method == http.MethodPost {
		if !decodeJSONPost(w, r, &req) {
			return
		}
		if (req.Op != "add" && req.Op != "remove") || req.List == "" || req.ID == "" {
			writeJSONError(w, http.StatusBadRequest, "malformed")
			return
		}
	}
	cat, ok := h.catalog(w, r)
	if !ok {
		return
	}
	st, db := h.snapshot()
	if req.Op == "add" {
		// Only objects of a list the role may read.
		var perms auth.Permissions
		if st, db, perms, ok = h.rolePermissions(w, r); !ok {
			return
		}
		if _, known := cat.Get(req.List); !known {
			writeJSONError(w, http.StatusUnprocessableEntity, "invalidEntry", "field", "list")
			return
		}
		if !perms.Allows(req.List, auth.Read) {
			writeJSONError(w, http.StatusForbidden, "forbidden")
			return
		}
	} else if st.mustChangePassword {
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
	entries := u.Scratchpad
	switch {
	case err != nil:
	case req.Op == "add":
		entries, err = db.AddToScratchpad(ctx, st.userID, store.ScratchpadEntry{
			List: req.List, ID: req.ID, Code: req.Code, Name: req.Name, Remark: req.Remark,
		}, st.actor())
		var invalid *store.ScratchpadError
		switch {
		case errors.As(err, &invalid):
			writeJSONError(w, http.StatusUnprocessableEntity, "invalidEntry", "field", invalid.Field)
			return
		case errors.Is(err, store.ErrScratchpadFull):
			writeJSONError(w, http.StatusUnprocessableEntity, "scratchpadFull", "max", store.MaxScratchpad)
			return
		}
	case req.Op == "remove":
		entries, err = db.RemoveFromScratchpad(ctx, st.userID, req.List, req.ID, st.actor())
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "cannot read or change the scratchpad", "user", st.username, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	if req.Op != "" {
		h.log.InfoContext(r.Context(), "scratchpad changed", "user", st.username, "op", req.Op, "list", req.List, "id", req.ID)
	}
	writeJSON(w, http.StatusOK, scratchpadResponse{Entries: scratchpadEntries(entries, cat.Menu())})
}
