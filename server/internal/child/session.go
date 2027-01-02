package child

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/list"
	"github.com/Urbautz/YaWMS/server/internal/proc"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// A logged-in session (docs/PROCESS_MODEL.md §5). Its pages:
//
//	GET /          password.html while the password must be changed,
//	               else select.html until warehouse, role and company are chosen,
//	               else home.html: the app, with the main menu
//	GET /select    select.html, to choose again
//	GET /password  password.html, to change the password voluntarily
//
// and a small JSON API for them. It is interim: it moves to GraphQL once
// that exists (docs/TECH_STACK.md §4). Mum has already checked that changes
// come from our own origin.
//
//	POST /api/password           {"currentPassword", "newPassword"} → 204
//	                             422 {"error": "wrongPassword"} | {"error": "tooShort"|"tooLong"|"unchanged", "minLength"}
//	                             429 {"error": "tooManyAttempts"}: after maxWrongPasswords wrong current passwords
//	GET  /api/session/options    → {"warehouses", "companies", "roles", "devices",
//	                             "selected": {"warehouse", "role", "device", "company"}}; company "*": any of
//	                             the user's companies (also offered when "companies" is empty)
//	POST /api/session/selection  {"warehouse", "role", "device", "company"} → 204; company "" counts as "*"
//	                             422 {"error": "invalidSelection", "field", "reason", "by"}; reason "inUse": another
//	                             user (by) works with the device. A device in "devices" has "inUseBy" then.
//	GET  /api/menu               → {"role", "areas": [{"id", "title", "icon", "planned",
//	                             "items": [{"id", "title", "icon", "description", "rights": [{"name", "title"}]}]}]}
//	                             the main menu as the session's role sees it (auth.MenuFor)
//	GET  /api/preferences        → {"preferences": {…} | null}: the user's settings (store.Preferences);
//	                             null until first saved
//	POST /api/preferences        {…store.Preferences} → 204
//	                             422 {"error": "invalidPreferences", "field"}
//	GET  /api/languages          → {"languages": [{"code", "name"}]}: the active languages (base.language), by
//	                             name, for the content language of the preferences
//	GET  /api/favorites          → {"favorites": [menu point id, …]}: the menu points the user starred
//	POST /api/favorites          {"id", "favorite": true|false} → 200 {"favorites": […]}: stars the menu
//	                             point (at the end) or takes the star away
//	                             422 {"error": "unknownMenuPoint"} | {"error": "tooManyFavorites", "max"}
//	GET  /api/scratchpad         → {"entries": [{"list", "listTitle", "listIcon", "id", "code", "name", "remark", "at"}]}:
//	                             the objects the user put aside, newest first (scratchpad.go)
//	POST /api/scratchpad         {"op": "add", "list", "id", "code", "name", "remark"} → 200 {"entries"}: puts the
//	                             object first (needs read on its list); {"op": "remove", "list", "id"} → 200 {"entries"}
//	                             422 {"error": "invalidEntry", "field"} | {"error": "scratchpadFull", "max"}
//	GET  /api/commandhistory     → {"entries": [command, …]}: the command bar history, newest first
//	POST /api/commandhistory     {"add": command} | {"remove": command} → 200 {"entries"} (commandhistory.go)
//
//	/api/list/…                  the object lists (lists.go)
//	/api/views/…                 their saved views and filters (views.go)
//	/api/collections…            individual collections and properties (collections.go)
//	/api/notes/…                 comments and documents on their records (notes.go)
//
// Until the password is changed, the selection, menu, preferences, favorites, scratchpad,
// command history, list, views and notes API answer 409 {"error": "passwordChangeRequired"}; the menu, the lists,
// the views and the notes also need a selection (409 {"error": "selectionRequired"}).

const (
	apiTimeout        = 10 * time.Second
	maxAPIBody        = 4 << 10
	maxWrongPasswords = 5 // per session; then only a new login helps
)

// sessionState is the logged-in session as the Child knows it. It is loaded
// from sys.session at bind and kept in step with what the Child writes.
type sessionState struct {
	sessionID          string
	userID             bson.ObjectID
	username           string
	displayName        string
	mustChangePassword bool
	selection          *store.Selection
	wrongPasswords     int
}

func loadSessionState(ctx context.Context, db backend, m proc.Message) (*sessionState, error) {
	s, err := db.Session(ctx, m.PrincipalID)
	if err != nil {
		return nil, fmt.Errorf("load session %s: %w", m.PrincipalID, err)
	}
	if s.UserID.Hex() != m.UserID {
		return nil, fmt.Errorf("session %s belongs to another user", m.PrincipalID)
	}
	st := &sessionState{
		sessionID: s.SessionID, userID: s.UserID, username: s.Username, displayName: s.DisplayName,
		mustChangePassword: s.MustChangePassword,
	}
	if s.Warehouse != nil && s.Role != nil {
		st.selection = &store.Selection{Warehouse: *s.Warehouse, Role: *s.Role, Device: s.Device, Company: store.CodeName{Code: store.AnyCompany}}
		if s.Company != nil {
			st.selection.Company = *s.Company
		}
	}
	return st, nil
}

// snapshot returns a copy of the session state and the backend.
func (h *handler) snapshot() (sessionState, backend) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return *h.state, h.db
}

func (st sessionState) actor() string { return "user:" + st.username }

func (h *handler) serveSession(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/":
		h.page(w, r, "")
	case "/select":
		h.page(w, r, "select.html")
	case "/password":
		h.page(w, r, "password.html")
	case "/api/password":
		h.changePassword(w, r)
	case "/api/session/options":
		h.options(w, r)
	case "/api/session/selection":
		h.saveSelection(w, r)
	case "/api/menu":
		h.menu(w, r)
	case "/api/preferences":
		h.preferences(w, r)
	case "/api/languages":
		h.languages(w, r)
	case "/api/favorites":
		h.favorites(w, r)
	case "/api/scratchpad":
		h.scratchpad(w, r)
	case "/api/collections":
		h.collections(w, r)
	case "/api/commandhistory":
		h.commandHistory(w, r)
	default:
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/list/"); ok {
			h.serveList(w, r, rest)
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/collections/"); ok {
			h.serveCollection(w, r, rest)
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/views/"); ok {
			h.serveViews(w, r, rest)
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/notes/"); ok {
			h.serveNotes(w, r, rest)
			return
		}
		http.NotFound(w, r)
	}
}

// pageData fills the page templates (web/public/*.html).
type pageData struct {
	// Instance (the MongoDB database) and Version (of the build) are shown
	// in the message bar of the app pages.
	Instance    string
	Version     string
	Username    string
	DisplayName string
	MinLength   int  // password.html
	Required    bool // password.html: the change is required (mustChangePassword), not voluntary
	Warehouse   *store.CodeName
	Role        *store.CodeName
	Device      *store.CodeName
	Company     *store.CodeName // code store.AnyCompany: any
	// Preferences (home.html) are the user's settings; nil: not saved yet,
	// or not readable (the page then uses the browser's conventions).
	Preferences *store.Preferences
	// Favorites (home.html) are the menu points the user starred; nil: none,
	// or not readable.
	Favorites []string
	// Scratchpad (home.html) are the objects the user put aside; nil: none,
	// or not readable.
	Scratchpad []scratchpadEntry
	// CommandHistory (home.html) are the commands the user ran in the
	// command bar, newest first; nil: none, or not readable.
	CommandHistory []store.Command
}

// Name is how the user is greeted: the display name, else the username.
func (d pageData) Name() string {
	if d.DisplayName != "" {
		return d.DisplayName
	}
	return d.Username
}

// page serves the page of the session's current step, or want ("" for
// home.html) once the required steps are done.
func (h *handler) page(w http.ResponseWriter, r *http.Request, want string) {
	if !allowMethods(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	st, db := h.snapshot()
	data := pageData{Instance: h.cfg.MongoDatabase, Version: h.version,
		Username: st.username, DisplayName: st.displayName, Required: st.mustChangePassword}
	name := "home.html"
	switch {
	case st.mustChangePassword || want == "password.html":
		name = "password.html"
		ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
		defer cancel()
		min, err := db.PasswordMinLength(ctx)
		if err != nil {
			h.log.ErrorContext(r.Context(), "cannot read the password policy", "err", err)
			http.Error(w, "The service is temporarily unavailable. Please try again.", http.StatusServiceUnavailable)
			return
		}
		data.MinLength = min
	case want == "select.html" || st.selection == nil:
		name = "select.html"
	}
	if sel := st.selection; sel != nil {
		data.Warehouse, data.Role, data.Device, data.Company = &sel.Warehouse, &sel.Role, sel.Device, &sel.Company
	}
	if name == "home.html" {
		ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
		defer cancel()
		if u, err := db.User(ctx, st.userID); err != nil {
			h.log.WarnContext(r.Context(), "cannot read the preferences; the page uses the browser's", "user", st.username, "err", err)
		} else {
			data.Preferences, data.Favorites = u.Preferences, u.Favorites
			var areas []auth.Area
			if cat, err := db.Catalog(ctx); err != nil {
				h.log.WarnContext(r.Context(), "cannot read the collection definitions", "user", st.username, "err", err)
			} else {
				areas = cat.Menu()
			}
			data.Scratchpad = scratchpadEntries(u.Scratchpad, areas)
		}
		if hist, err := db.CommandHistory(ctx, st.userID); err != nil {
			h.log.WarnContext(r.Context(), "cannot read the command history; the page starts without it", "user", st.username, "err", err)
		} else {
			data.CommandHistory = commandsOf(hist)
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := pages.ExecuteTemplate(w, name, data); err != nil {
		h.log.ErrorContext(r.Context(), "page", "page", name, "err", err)
	}
}

type passwordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

func (h *handler) changePassword(w http.ResponseWriter, r *http.Request) {
	var req passwordRequest
	if !decodeJSONPost(w, r, &req) {
		return
	}
	st, db := h.snapshot()
	if st.wrongPasswords >= maxWrongPasswords {
		writeJSONError(w, http.StatusTooManyRequests, "tooManyAttempts")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	err := db.ChangePassword(ctx, st.userID, req.CurrentPassword, req.NewPassword, st.actor())
	var policy *store.PasswordPolicyError
	switch {
	case errors.Is(err, store.ErrWrongPassword):
		h.mu.Lock()
		h.state.wrongPasswords++
		h.mu.Unlock()
		h.log.WarnContext(r.Context(), "password change refused: wrong current password", "user", st.username)
		writeJSONError(w, http.StatusUnprocessableEntity, "wrongPassword")
		return
	case errors.As(err, &policy):
		writeJSONError(w, http.StatusUnprocessableEntity, policy.Reason, "minLength", policy.MinLength)
		return
	case err != nil:
		h.log.ErrorContext(r.Context(), "cannot change the password", "user", st.username, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}

	// The password is changed. If the session cannot record it, the next
	// Child of this session asks again, which is harmless.
	if err := db.SetPasswordChanged(ctx, st.sessionID); err != nil {
		h.log.WarnContext(r.Context(), "password changed, but the session could not record it", "err", err)
	}
	h.mu.Lock()
	h.state.mustChangePassword, h.state.wrongPasswords = false, 0
	h.mu.Unlock()
	h.log.InfoContext(r.Context(), "password changed", "user", st.username)
	w.WriteHeader(http.StatusNoContent)
}

// selectionCodes is a choice of warehouse, role, device and company, by
// code; company store.AnyCompany: any.
type selectionCodes struct {
	Warehouse string `json:"warehouse"`
	Role      string `json:"role"`
	Device    string `json:"device"`
	Company   string `json:"company"`
}

type optionsResponse struct {
	store.SelectionOptions
	// Selected is the session's choice, else the user's last one.
	Selected selectionCodes `json:"selected"`
}

func (h *handler) options(w http.ResponseWriter, r *http.Request) {
	if !allowMethods(w, r, http.MethodGet) {
		return
	}
	st, opts, ok := h.loadOptions(w, r)
	if !ok {
		return
	}
	res := optionsResponse{SelectionOptions: opts.options}
	switch {
	case st.selection != nil:
		res.Selected = selectionCodes{Warehouse: st.selection.Warehouse.Code, Role: st.selection.Role.Code, Company: st.selection.Company.Code}
		if st.selection.Device != nil {
			res.Selected.Device = st.selection.Device.Code
		}
	case opts.user.LastSelection != nil:
		l := opts.user.LastSelection
		res.Selected = selectionCodes{Warehouse: l.Warehouse, Role: l.Role, Device: l.Device, Company: cmp.Or(l.Company, store.AnyCompany)}
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *handler) saveSelection(w http.ResponseWriter, r *http.Request) {
	var req selectionCodes
	if !decodeJSONPost(w, r, &req) {
		return
	}
	st, opts, ok := h.loadOptions(w, r)
	if !ok {
		return
	}
	sel, err := opts.options.Resolve(req.Warehouse, req.Role, req.Device)
	if err == nil {
		sel.Company, err = opts.options.Company(req.Company)
	}
	var invalid *store.SelectionError
	if errors.As(err, &invalid) {
		writeSelectionError(w, invalid)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	_, db := h.snapshot()
	err = db.SaveSelection(ctx, st.sessionID, st.userID, sel, st.actor())
	if errors.As(err, &invalid) { // someone else took the device meanwhile
		writeSelectionError(w, invalid)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "cannot save the selection", "user", st.username, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	h.mu.Lock()
	h.state.selection = &sel
	h.mu.Unlock()
	device := ""
	if sel.Device != nil {
		device = sel.Device.Code
	}
	h.log.InfoContext(r.Context(), "selection", "user", st.username, "warehouse", sel.Warehouse.Code, "role", sel.Role.Code, "device", device, "company", sel.Company.Code)
	w.WriteHeader(http.StatusNoContent)
}

func writeSelectionError(w http.ResponseWriter, e *store.SelectionError) {
	writeJSONError(w, http.StatusUnprocessableEntity, "invalidSelection", "field", e.Field, "reason", e.Reason, "by", e.By)
}

type menuResponse struct {
	Role  string          `json:"role"`
	Areas []auth.UserArea `json:"areas"`
}

// menu answers the main menu with the rights of the session's role: the
// role chosen for this session, not all roles of the user. A role that is no
// longer assigned to the user, or no longer exists, grants nothing.
func (h *handler) menu(w http.ResponseWriter, r *http.Request) {
	if !allowMethods(w, r, http.MethodGet) {
		return
	}
	st, _, perms, ok := h.rolePermissions(w, r)
	if !ok {
		return
	}
	cat, ok := h.catalog(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, menuResponse{Role: st.selection.Role.Code, Areas: auth.MenuFor(perms, cat.Menu()...)})
}

// languages answers the active languages: the content languages a user can
// choose in the settings, whatever the role may read.
func (h *handler) languages(w http.ResponseWriter, r *http.Request) {
	if !allowMethods(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	st, db := h.snapshot()
	if st.mustChangePassword {
		writeJSONError(w, http.StatusConflict, "passwordChangeRequired")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	langs, err := db.Languages(ctx)
	if err != nil {
		h.log.ErrorContext(r.Context(), "cannot read the languages", "user", st.username, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"languages": langs})
}

type preferencesResponse struct {
	Preferences *store.Preferences `json:"preferences"`
}

// preferences answers (GET) or saves (POST) the user's settings. They belong
// to the user, not to the role, so no selection is needed.
func (h *handler) preferences(w http.ResponseWriter, r *http.Request) {
	if !allowMethods(w, r, http.MethodGet, http.MethodHead, http.MethodPost) {
		return
	}
	var req store.Preferences
	if r.Method == http.MethodPost && !decodeJSONPost(w, r, &req) {
		return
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
	if err == nil && r.Method == http.MethodPost {
		err = db.SavePreferences(ctx, st.userID, req, st.actor())
		var invalid *store.PreferencesError
		if errors.As(err, &invalid) {
			writeJSONError(w, http.StatusUnprocessableEntity, "invalidPreferences", "field", invalid.Field)
			return
		}
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "cannot read or save the preferences", "user", st.username, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	if r.Method == http.MethodPost {
		h.log.InfoContext(r.Context(), "preferences saved", "user", st.username)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, preferencesResponse{Preferences: u.Preferences})
}

type favoriteRequest struct {
	ID       string `json:"id"`
	Favorite *bool  `json:"favorite"`
}

type favoritesResponse struct {
	Favorites []string `json:"favorites"`
}

// favorites answers (GET) or changes (POST) the menu points the user
// starred. They belong to the user, not to the role, so no selection is
// needed; the menu shows only those the role may read.
func (h *handler) favorites(w http.ResponseWriter, r *http.Request) {
	if !allowMethods(w, r, http.MethodGet, http.MethodHead, http.MethodPost) {
		return
	}
	var req favoriteRequest
	if r.Method == http.MethodPost {
		if !decodeJSONPost(w, r, &req) {
			return
		}
		if req.ID == "" || len(req.ID) > 64 || req.Favorite == nil {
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
	favs := u.Favorites
	if err == nil && r.Method == http.MethodPost {
		favs, err = db.SetFavorite(ctx, st.userID, req.ID, *req.Favorite, st.actor())
		switch {
		case errors.Is(err, store.ErrUnknownMenuPoint):
			writeJSONError(w, http.StatusUnprocessableEntity, "unknownMenuPoint")
			return
		case errors.Is(err, store.ErrTooManyFavorites):
			writeJSONError(w, http.StatusUnprocessableEntity, "tooManyFavorites", "max", store.MaxFavorites)
			return
		}
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "cannot read or save the favorites", "user", st.username, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	if favs == nil {
		favs = []string{}
	}
	writeJSON(w, http.StatusOK, favoritesResponse{Favorites: favs})
}

// rolePermissions returns the permissions of the session's role, for the
// requests that need a finished login (password changed, selection made).
// It answers the request itself and returns false if that is not possible.
func (h *handler) rolePermissions(w http.ResponseWriter, r *http.Request) (sessionState, backend, auth.Permissions, bool) {
	st, db, perms, _, ok := h.roleAccess(w, r)
	return st, db, perms, ok
}

// recordScope is what records a request may see: of the companies the user
// may work for (base.user companies) and of the warehouses the session works
// in (the chosen one, or the user's with "All").
type recordScope struct {
	companies, warehouses []string
}

// limit returns ctx limited to the records of the scope (list.WithCompanies,
// list.WithWarehouses).
func (s recordScope) limit(ctx context.Context) context.Context {
	return list.WithWarehouses(list.WithCompanies(ctx, s.companies), s.warehouses)
}

// roleAccess is rolePermissions, also with the records the request may see
// (base.user companies and warehouses, read anew for every request).
func (h *handler) roleAccess(w http.ResponseWriter, r *http.Request) (sessionState, backend, auth.Permissions, recordScope, bool) {
	st, db := h.snapshot()
	switch {
	case st.mustChangePassword:
		writeJSONError(w, http.StatusConflict, "passwordChangeRequired")
		return st, db, auth.Permissions{}, recordScope{}, false
	case st.selection == nil:
		writeJSONError(w, http.StatusConflict, "selectionRequired")
		return st, db, auth.Permissions{}, recordScope{}, false
	}
	role := st.selection.Role.Code
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	u, err := db.User(ctx, st.userID)
	if err == nil && !u.Active {
		writeJSONError(w, http.StatusForbidden, "userInactive")
		return st, db, auth.Permissions{}, recordScope{}, false
	}
	var perms []string
	if err == nil && slices.Contains(u.Roles, role) {
		perms, err = db.RolePermissions(ctx, role)
		if errors.Is(err, store.ErrNotFound) {
			perms, err = nil, nil
		}
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "cannot read the permissions", "user", st.username, "role", role, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
		return st, db, auth.Permissions{}, recordScope{}, false
	}
	scope := recordScope{companies: append([]string{}, u.Companies...), warehouses: st.selection.Warehouses(u.Warehouses)}
	return st, db, auth.NewPermissions(perms), scope, true
}

type userOptions struct {
	user    store.User
	options store.SelectionOptions
}

// loadOptions reads the user and the choices. It answers the request itself
// and returns false if that is not possible.
func (h *handler) loadOptions(w http.ResponseWriter, r *http.Request) (sessionState, userOptions, bool) {
	st, db := h.snapshot()
	if st.mustChangePassword {
		writeJSONError(w, http.StatusConflict, "passwordChangeRequired")
		return st, userOptions{}, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), apiTimeout)
	defer cancel()
	u, err := db.User(ctx, st.userID)
	if err == nil && !u.Active {
		writeJSONError(w, http.StatusForbidden, "userInactive")
		return st, userOptions{}, false
	}
	var opts store.SelectionOptions
	if err == nil {
		opts, err = db.Options(ctx, u, st.sessionID)
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "cannot read the selection options", "user", st.username, "err", err)
		writeJSONError(w, http.StatusServiceUnavailable, "unavailable")
		return st, userOptions{}, false
	}
	return st, userOptions{user: u, options: opts}, true
}

// decodeJSONPost reads a POST with a JSON body into v. It answers the request
// itself and returns false if the request is not one.
func decodeJSONPost(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeJSONPostMax(w, r, v, maxAPIBody)
}

// decodeJSONPostMax is decodeJSONPost with a body limit of max bytes.
func decodeJSONPostMax(w http.ResponseWriter, r *http.Request, v any, max int64) bool {
	if !allowMethods(w, r, http.MethodPost) {
		return false
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeJSONError(w, http.StatusUnsupportedMediaType, "jsonRequired")
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, max)).Decode(v); err != nil {
		writeJSONError(w, http.StatusBadRequest, "malformed")
		return false
	}
	return true
}
